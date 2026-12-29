"""Finalizer node — persists the generated report as a new version."""

from __future__ import annotations

import re
from typing import TYPE_CHECKING, Protocol, cast
from urllib.parse import urlparse
from uuid import UUID

import structlog

from acolyte.domain.report import ChangeItem
from acolyte.domain.source_map import SourceMap
from acolyte.usecase.graph.best_sections import select_final_sections

if TYPE_CHECKING:
    from acolyte.domain.source_map import SourceEntry
    from acolyte.port.report_repository import ReportRepositoryPort
    from acolyte.usecase.graph.state import ReportGenerationState, SectionCitationDict

logger = structlog.get_logger(__name__)

_SHORT_ID_RE = re.compile(r"\[S(\d+)\]")
_SOURCES_FOOTER_HEADER = "\n\n---\nSources:\n"
_MARKDOWN_LINK_CHARS_RE = re.compile(r"([\[\]()])")


def _escape_markdown_chars(text: str) -> str:
    """Escape Markdown link metacharacters ([ ] ( )) in untrusted source fields."""
    if not text:
        return ""
    return _MARKDOWN_LINK_CHARS_RE.sub(r"\\\1", text)


def _is_safe_http_url(url: str) -> bool:
    """Return True only when url has an explicit http or https scheme."""
    if not url:
        return False
    try:
        return urlparse(url.strip()).scheme.lower() in ("http", "https")
    except ValueError:
        return False


def _extract_referenced_short_ids(body: str) -> list[str]:
    """Return short IDs ([S1], [S2], ...) in first-occurrence order."""
    seen: set[str] = set()
    ordered: list[str] = []
    for match in _SHORT_ID_RE.finditer(body):
        short_id = f"S{match.group(1)}"
        if short_id not in seen:
            seen.add(short_id)
            ordered.append(short_id)
    return ordered


def _format_source_entry(short_id: str, entry: SourceEntry) -> str:
    """Render one footer line: '- [S1] Title — Publisher (URL)'."""
    safe_title = _escape_markdown_chars(entry.title or "")
    line = f"- [{short_id}] {safe_title}"
    publisher = _escape_markdown_chars((entry.publisher or "").strip())
    raw_url = (entry.url or "").strip()
    url = _escape_markdown_chars(raw_url) if _is_safe_http_url(raw_url) else ""
    if publisher and url:
        line += f" — {publisher} ({url})"
    elif publisher:
        line += f" — {publisher}"
    elif url:
        line += f" ({url})"
    return line


def render_sources_footer(body: str, source_map: SourceMap) -> str:
    """Append a Sources footer listing only short IDs referenced in body.

    [Sn] markers in the prose are preserved verbatim. Each referenced source is
    emitted once, in first-occurrence order. Unknown short IDs are skipped in
    the footer but kept inline as-is.
    """
    referenced = _extract_referenced_short_ids(body)
    if not referenced:
        return body

    footer_lines: list[str] = []
    for short_id in referenced:
        entry = source_map.resolve(short_id)
        if entry is None:
            continue
        footer_lines.append(_format_source_entry(short_id, entry))

    if not footer_lines:
        return body

    return body + _SOURCES_FOOTER_HEADER + "\n".join(footer_lines)


_render_sources_footer = render_sources_footer


def describe_citation_sources(citations: list[SectionCitationDict], source_map: SourceMap) -> list[SectionCitationDict]:
    """Add the marker, title, link and publication time of its source to each citation."""
    described: list[SectionCitationDict] = []
    for citation in citations:
        entry = source_map.resolve(source_map.short_id_for(citation.get("source_id", "")) or "")
        if entry is None:
            described.append(citation)
            continue
        described.append(
            {
                **citation,
                "short_id": entry.short_id,
                "title": entry.title,
                "url": entry.url if _is_safe_http_url(entry.url) else "",
                "published_at": entry.published_at or "",
            }
        )
    return described


def resolve_notification_user_id(
    state: ReportGenerationState,
    report: object | None = None,
) -> str | None:
    """Resolve a validated non-empty user_id for notification publishing.

    Never falls back to placeholder identities such as \"system\"; returns
    None when no valid user_id is available so callers skip notification
    publishing safely.
    """
    brief = state.get("brief") or state.get("scope") or {}
    candidates = (
        state.get("user_id"),
        brief.get("user_id") if isinstance(brief, dict) else None,
        getattr(report, "user_id", None) if report is not None else None,
    )
    for raw in candidates:
        if raw is None:
            continue
        val = str(raw).strip()
        if not val or val.lower() == "system":
            continue
        return val
    return None


class NotificationPublisherPort(Protocol):
    async def publish(self, *, user_id: str, report_id: str, version_no: int) -> object: ...


class FinalizerNode:
    def __init__(
        self,
        report_repo: ReportRepositoryPort,
        *,
        notification_publisher: NotificationPublisherPort | None = None,
    ) -> None:
        self._report_repo = report_repo
        self._notification_publisher = notification_publisher

    async def __call__(self, state: ReportGenerationState) -> dict:
        report_id = UUID(state["report_id"])
        sections = dict(state.get("sections", {}))
        outline = state.get("outline", [])
        brief = state.get("brief") or state.get("scope") or {}

        report = await self._report_repo.get_report(report_id)
        if report is None:
            return {"error": f"Report {report_id} not found"}

        change_reason = "LangGraph pipeline generation"
        critique = state.get("critique") or {}
        if critique.get("forced_accept"):
            revision_count = state.get("revision_count", 0)
            change_reason += f" [forced-accept-after-{revision_count}-revisions]"

        # Persist the best revision body when available, not only when latest is empty.
        sections, section_citations = select_final_sections(
            sections,
            dict(state.get("section_citations", {})),
            state.get("best_sections") or {},
            state.get("best_section_citations") or {},
        )

        # Append a Sources footer listing referenced [Sn] entries.
        source_map_data = state.get("source_map")
        if source_map_data:
            sm = SourceMap.from_dict(source_map_data)
            for key in list(sections.keys()):
                sections[key] = render_sources_footer(sections[key], sm)
            section_citations = {key: describe_citation_sources(c, sm) for key, c in section_citations.items()}

        # Bodies first, version pointer last. bump_version stamps current_version
        # plus the change_items that claim "these sections were regenerated at
        # vN+1"; the repository exposes no cross-call transaction, so publishing
        # that claim before the bodies are durable leaves a half-written report
        # with no repair path. Ordering makes a mid-loop failure retryable instead:
        # current_version still points at the last fully-written version.
        persisted_keys = await self._persist_sections(report_id, outline, sections, section_citations)

        change_items = [ChangeItem(field_name=f"section:{key}", change_kind="regenerated") for key in persisted_keys]

        new_version = await self._report_repo.bump_version(
            report_id,
            report.current_version,
            change_reason,
            change_items,
            scope_snapshot=brief,
            outline_snapshot=outline,
        )

        if self._notification_publisher is not None:
            valid_user_id = resolve_notification_user_id(state, report)
            if valid_user_id:
                await self._notification_publisher.publish(
                    user_id=valid_user_id, report_id=str(report_id), version_no=new_version
                )
            else:
                logger.warning(
                    "Skipping report notification: valid user_id is missing",
                    report_id=str(report_id),
                )

        logger.info("Finalizer completed", report_id=str(report_id), new_version=new_version)
        return {"final_version_no": new_version}

    async def _persist_sections(
        self,
        report_id: UUID,
        outline: list[dict],
        sections: dict[str, str],
        section_citations: dict[str, list[SectionCitationDict]],
    ) -> list[str]:
        """Write every outline section body, returning the keys actually persisted."""
        existing_sections = await self._report_repo.get_sections(report_id)
        existing_keys = {s.section_key for s in existing_sections}

        persisted: list[str] = []
        for i, section_def in enumerate(outline):
            key = section_def.get("key", "")
            body = sections.get(key, "")

            if key not in existing_keys:
                await self._report_repo.create_section(report_id, key, i)
                section = await self._report_repo.get_sections(report_id)
                sec = next((s for s in section if s.section_key == key), None)
                expected_v = sec.current_version if sec else 0
            else:
                sec = next((s for s in existing_sections if s.section_key == key), None)
                expected_v = sec.current_version if sec else 0

            citations = section_citations.get(key)
            try:
                await self._report_repo.bump_section_version(
                    report_id, key, expected_v, body, citations=cast(list[dict] | None, citations)
                )
            except Exception:
                # Each bump_section_version is its own transaction, so the sections
                # already written here stay written. Name them so the failed run is
                # visibly a partial write awaiting rollback, not a clean abort.
                logger.exception(
                    "Finalizer section persistence failed — report version not published",
                    report_id=str(report_id),
                    failed_section_key=key,
                    persisted_section_keys=persisted,
                )
                raise
            persisted.append(key)

        return persisted
