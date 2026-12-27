"""RerunSection usecase — regenerate a single report section through the pipeline's own writer."""

from __future__ import annotations

from typing import TYPE_CHECKING, cast
from uuid import UUID

import structlog

from acolyte.domain.quality_gate import evaluate_quality_gate, visible_citation_count
from acolyte.domain.report import ChangeItem
from acolyte.domain.source_map import SourceMap
from acolyte.port.run_state import CheckpointingDisabledError
from acolyte.usecase.graph.nodes.finalizer_node import describe_citation_sources, render_sources_footer

if TYPE_CHECKING:
    from contextlib import AbstractAsyncContextManager

    from acolyte.domain.report import Report, ReportSection
    from acolyte.port.report_repository import ReportRepositoryPort
    from acolyte.port.run_state import RunStatePort
    from acolyte.usecase.graph.nodes.writer_node import WriterNode
    from acolyte.usecase.graph.state import ReportGenerationState, SectionCitationDict

logger = structlog.get_logger(__name__)

# A rerun cannot lean on the other sections to carry citations the way a whole report can.
_CITATION_REQUIRED_ROLES = frozenset({"analysis", "conclusion"})


_GATE_REASONS = {
    "empty_body": "the model produced no usable text (empty, refusal or malformed output)",
    "missing_citations": "the regenerated text has no citation marker",
}


class RerunRejectedError(RuntimeError):
    """Raised when a rerun is refused because a pipeline run owns the report.

    Deliberately not a ValueError: connect_service maps ValueError from this
    usecase to Code.NOT_FOUND, and "a generation run is in progress" is not a
    missing report. A caller that catches this type can map it to
    Code.FAILED_PRECONDITION the way delete_report's active-run guard does.
    """


class RerunStateUnavailableError(RuntimeError):
    """Raised when the claims and sources of the report's latest successful run cannot be loaded."""


class RerunQualityError(RuntimeError):
    """Raised when the regenerated section fails the content gate; nothing is persisted."""


class RerunSectionUsecase:
    """Regenerate one section from the claims and sources of the report's latest successful run."""

    def __init__(
        self,
        repo: ReportRepositoryPort,
        writer: WriterNode,
        run_state: RunStatePort,
        generation_slot: AbstractAsyncContextManager[object],
    ) -> None:
        """*generation_slot* is required and brackets only the writer call, so
        ownership and active-run rejections are answered without queueing."""
        self._repo = repo
        self._writer = writer
        self._run_state = run_state
        self._generation_slot = generation_slot

    async def execute(self, report_id: UUID, section_key: str, user_id: UUID) -> int:
        """Rerun a single section. Returns new report version number."""
        report, target = await self._load_locked_rows(report_id, section_key, user_id=user_id)

        # A pipeline run rewrites every section and bumps the report version
        # on finalize, so a rerun started underneath it contends for the same
        # optimistic locks and can only lose. Refuse before burning a
        # multi-second writer call. Same guard delete_report uses; like it,
        # this is best-effort (the run can start right after the check).
        if await self._repo.has_active_run(report_id):
            msg = f"Report {report_id} rerun rejected: a report generation run is in progress"
            raise RerunRejectedError(msg)

        state = await self._load_state(report)
        roles = {s.get("key", ""): s.get("section_role", "general") for s in state.get("outline", [])}
        if section_key not in roles:
            msg = f"Section {section_key} was not part of the latest successful run's outline"
            raise RerunStateUnavailableError(msg)

        async with self._generation_slot:
            body, citations = await self._write_section(state, section_key)

        failures = evaluate_quality_gate(
            {section_key: body},
            {section_key: visible_citation_count(body)},
            {section_key: roles[section_key]},
            citation_required_roles=_CITATION_REQUIRED_ROLES,
        )
        if failures:
            code = failures[0].code
            logger.warning(
                "Section rerun refused by the content gate",
                report_id=str(report_id),
                section_key=section_key,
                gate=code,
            )
            msg = f"Section '{section_key}' was not regenerated: {_GATE_REASONS[code]}"
            raise RerunQualityError(msg)

        if source_map_data := state.get("source_map"):
            source_map = SourceMap.from_dict(source_map_data)
            body = render_sources_footer(body, source_map)
            citations = describe_citation_sources(citations, source_map)

        # The writer call above takes tens of seconds; the report version read
        # before it is what a concurrent writer has since moved, so re-read it
        # and let the bump below contend for the number the DB holds now.
        #
        # Only the report row. `target` deliberately keeps its pre-LLM version:
        # that is the section this body was written against. Re-reading it too
        # would make the section lock always match, turning a sibling rerun of
        # the same section into last-writer-wins — our body would silently
        # replace theirs.
        report, _ = await self._load_locked_rows(report_id, section_key, user_id=user_id)

        # Report version first. The port exposes no cross-call transaction,
        # so one of the two writes can always be left dangling; a rerun
        # touches exactly one section, so the only question is which side.
        # reports.current_version is the lock every concurrent writer
        # contends for, and losing it here aborts before any body lands.
        # Body-first instead leaves a section body that no report version and
        # no change_item owns — and GetReport reads section bodies off
        # report_sections.current_version, so it renders that orphan as if it
        # were published while the caller retries on the resulting INTERNAL.
        # (FinalizerNode orders the other way for the opposite reason: it
        # writes N bodies in a loop, where a dangling version pointer would
        # claim sections a mid-loop failure never wrote.)
        new_report_v = await self._repo.bump_version(
            report_id,
            report.current_version,
            f"Section rerun: {section_key}",
            [ChangeItem(field_name=f"section:{section_key}", change_kind="regenerated")],
        )

        # The re-read above shrinks the gap between the two bumps from the
        # whole writer call to microseconds, but it cannot close it. The
        # residual failure (version stamped, body not) leaves the rendered
        # report on its previous, attributable body and is retryable.
        await self._repo.bump_section_version(
            report_id,
            section_key,
            target.current_version,
            body,
            citations=[dict(c) for c in citations],
        )

        logger.info(
            "Section rerun completed", report_id=str(report_id), section_key=section_key, new_version=new_report_v
        )
        return new_report_v

    async def _load_state(self, report: Report) -> ReportGenerationState:
        run_id = report.latest_successful_run_id
        if run_id is None:
            msg = f"Report {report.report_id} has no successful run to regenerate a section from"
            raise RerunStateUnavailableError(msg)
        try:
            state = await self._run_state.load_run_state(run_id)
        except CheckpointingDisabledError as exc:
            msg = "Checkpointing is disabled, so no run state is kept to regenerate a section from"
            raise RerunStateUnavailableError(msg) from exc
        if not state or not state.get("claim_plans") or not state.get("outline"):
            msg = f"No checkpoint of run {run_id} is available to regenerate a section from"
            raise RerunStateUnavailableError(msg)
        return cast("ReportGenerationState", state)

    async def _write_section(
        self, state: ReportGenerationState, section_key: str
    ) -> tuple[str, list[SectionCitationDict]]:
        """Run the pipeline's paragraph writer for one section and take its body and citations as written."""
        scoped: ReportGenerationState = {
            **state,
            "critique": None,
            "section_paragraphs": {**state.get("section_paragraphs", {}), section_key: []},
        }
        result = await self._writer.write_sections(scoped, only_sections={section_key})
        return result["sections"].get(section_key, ""), list(result["section_citations"].get(section_key, []))

    async def _load_locked_rows(self, report_id: UUID, section_key: str, user_id: UUID) -> tuple[Report, ReportSection]:
        """Read the two rows whose current_version guards the version bumps."""
        report = await self._repo.get_report(report_id)
        if report is None or report.user_id != user_id:
            msg = f"Report {report_id} not found"
            raise ValueError(msg)

        sections = await self._repo.get_sections(report_id)
        target = next((s for s in sections if s.section_key == section_key), None)
        if target is None:
            msg = f"Section {section_key} not found in report {report_id}"
            raise ValueError(msg)

        return report, target
