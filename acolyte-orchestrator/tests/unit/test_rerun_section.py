"""Unit tests for RerunSectionUsecase."""

from __future__ import annotations

import importlib.util
import re
from contextlib import nullcontext
from dataclasses import replace
from datetime import UTC, datetime
from typing import TYPE_CHECKING, cast
from uuid import UUID, uuid4

import pytest

from acolyte.domain.brief import ReportBrief
from acolyte.domain.report import ChangeItem, Report, ReportSection, ReportVersion, SectionVersion
from acolyte.domain.source_map import SourceMap
from acolyte.port.llm_provider import LLMResponse
from acolyte.port.run_state import CheckpointingDisabledError
from acolyte.usecase.graph.nodes.writer_node import WriterNode
from acolyte.usecase.rerun_section_uc import (
    RerunQualityError,
    RerunSectionUsecase,
    RerunStateUnavailableError,
)
from tests.conftest import TEST_USER_ID

if TYPE_CHECKING:
    from acolyte.port.report_repository import ReportRepositoryPort

EXPECTED_BUMPED_REPORT_VERSION = 2
RUN_ID = uuid4()
ANALYSIS_CLAIM_COUNT = 2


class ScriptedLLM:
    """Answers each paragraph prompt with a body that cites the sources of its own claim."""

    def __init__(self, text: str | None = None) -> None:
        self._text = text
        self.prompts: list[str] = []

    async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
        self.prompts.append(prompt)
        if self._text is not None:
            return LLMResponse(text=self._text, model="fake")
        marker = re.search(r"<claim>分析の知見(\d)", prompt)
        cite = f"[S{marker.group(1)}]" if marker and "<evidence_ids>S" in prompt else ""
        return LLMResponse(text=f"再生成された段落の本文である。{cite}", model="fake")


class FakeRunState:
    def __init__(self, states: dict[UUID, dict] | None = None, *, disabled: bool = False) -> None:
        self.states = states or {}
        self.disabled = disabled
        self.requested: list[UUID] = []

    async def load_run_state(self, run_id: UUID) -> dict | None:
        self.requested.append(run_id)
        if self.disabled:
            msg = "checkpointing is disabled"
            raise CheckpointingDisabledError(msg)
        return self.states.get(run_id)


def _claim(n: int, *, evidence: bool = True) -> dict:
    return {
        "claim_id": f"analysis-{n}",
        "claim": f"分析の知見{n}を述べる。",
        "claim_type": "factual",
        "evidence_ids": [f"uuid-{n}"] if evidence else [],
        "supporting_quotes": [f"synthetic quote number {n}"] if evidence else [],
        "quote_source_ids": [f"uuid-{n}"] if evidence else [],
        "numeric_facts": [],
        "novelty_against": [],
        "must_cite": True,
    }


def make_run_state(*, evidence: bool = True) -> dict:
    sm = SourceMap()
    sm.register("uuid-1", "Title 1", publisher="Pub 1", url="https://example.com/1", language="ja")
    sm.register("uuid-2", "Title 2", publisher="Pub 2", url="https://example.com/2", language="ja")
    claims = [_claim(1, evidence=evidence), _claim(2, evidence=evidence)]
    paragraphs = [
        {
            "claim_id": c["claim_id"],
            "claim_text": c["claim"],
            "body": f"元の段落{i}である。",
            "status": "accepted",
            "citations": [],
            "revision_feedback": "",
            "source_claim_ids": [],
        }
        for i, c in enumerate(claims, 1)
    ]
    return {
        "report_id": "r",
        "brief": {"topic": "海外の電池リサイクル政策の最新動向について教えてください"},
        "outline": [
            {"key": "summary", "title": "Executive Summary", "section_role": "executive_summary"},
            {"key": "analysis", "title": "Analysis", "section_role": "analysis"},
        ],
        "claim_plans": {"analysis": claims, "summary": []},
        "section_paragraphs": {"analysis": paragraphs},
        "sections": {"analysis": "元の段落1である。\n\n元の段落2である。", "summary": "元の要約である。"},
        "source_map": sm.to_dict(),
    }


def _usecase(repo: FakeRepo, llm: ScriptedLLM, run_state: FakeRunState) -> RerunSectionUsecase:
    return RerunSectionUsecase(
        cast("ReportRepositoryPort", repo), WriterNode(llm), run_state, generation_slot=nullcontext()
    )


class FakeRepo:
    def __init__(self) -> None:
        self.reports: dict[UUID, Report] = {}
        self.briefs: dict[UUID, ReportBrief] = {}
        self.sections: dict[UUID, list[ReportSection]] = {}
        self.section_versions: dict[tuple[UUID, str, int], SectionVersion] = {}
        self.versions: dict[UUID, list[ReportVersion]] = {}
        self.bumped_sections: list[tuple[UUID, str, int, str]] = []
        self.bumped_citations: list[list[dict] | None] = []
        self.bumped_versions: list[tuple[UUID, int, str]] = []

    async def create_report(self, title: str, report_type: str, user_id: UUID) -> Report:
        rid = uuid4()
        report = Report(
            report_id=rid,
            title=title,
            report_type=report_type,
            current_version=0,
            latest_successful_run_id=None,
            created_at=datetime.now(UTC),
            user_id=TEST_USER_ID,
        )
        self.reports[rid] = report
        return report

    async def get_report(self, report_id: UUID) -> Report | None:
        return self.reports.get(report_id)

    async def create_brief(self, report_id: UUID, brief: ReportBrief) -> None:
        self.briefs[report_id] = brief

    async def get_brief(self, report_id: UUID) -> ReportBrief | None:
        return self.briefs.get(report_id)

    async def get_sections(self, report_id: UUID) -> list[ReportSection]:
        return self.sections.get(report_id, [])

    async def get_report_version(self, report_id: UUID, version_no: int) -> ReportVersion | None:
        for v in self.versions.get(report_id, []):
            if v.version_no == version_no:
                return v
        return None

    async def bump_section_version(
        self,
        report_id: UUID,
        section_key: str,
        expected_version: int,
        body: str,
        citations: list[dict] | None = None,
    ) -> int:
        new_v = expected_version + 1
        self.bumped_sections.append((report_id, section_key, new_v, body))
        self.bumped_citations.append(citations)
        return new_v

    async def bump_version(
        self,
        report_id: UUID,
        expected_version: int,
        change_reason: str,
        change_items: list[ChangeItem],
        **kwargs: object,
    ) -> int:
        new_v = expected_version + 1
        self.bumped_versions.append((report_id, new_v, change_reason))
        report = self.reports[report_id]
        self.reports[report_id] = Report(
            report_id=report.report_id,
            title=report.title,
            report_type=report.report_type,
            current_version=new_v,
            latest_successful_run_id=report.latest_successful_run_id,
            created_at=report.created_at,
            user_id=TEST_USER_ID,
        )
        return new_v

    async def list_reports(self, cursor: str | None, limit: int, user_id: UUID) -> tuple[list[Report], str | None]:
        return list(self.reports.values()), None

    async def list_report_versions(
        self, report_id: UUID, cursor: str | None, limit: int
    ) -> tuple[list[ReportVersion], str | None]:
        return list(self.versions.get(report_id, [])), None

    async def get_change_items(self, report_id: UUID, version_no: int) -> list[ChangeItem]:
        return []

    async def create_section(self, report_id: UUID, section_key: str, display_order: int) -> ReportSection:
        sec = ReportSection(
            report_id=report_id, section_key=section_key, current_version=0, display_order=display_order
        )
        self.sections.setdefault(report_id, []).append(sec)
        return sec

    async def get_section_version(self, report_id: UUID, section_key: str, version_no: int) -> SectionVersion | None:
        return self.section_versions.get((report_id, section_key, version_no))

    async def has_active_run(self, report_id: UUID) -> bool:
        return False

    async def delete_report(self, report_id: UUID) -> None:
        self.reports.pop(report_id, None)
        self.briefs.pop(report_id, None)
        self.sections.pop(report_id, None)


def _make_repo_with_report() -> tuple[FakeRepo, UUID]:
    repo = FakeRepo()
    rid = uuid4()
    repo.reports[rid] = Report(
        report_id=rid,
        title="Test Report",
        report_type="weekly_briefing",
        current_version=1,
        latest_successful_run_id=RUN_ID,
        created_at=datetime.now(UTC),
        user_id=TEST_USER_ID,
    )
    repo.briefs[rid] = ReportBrief(topic="AI semiconductor", report_type="weekly_briefing")
    repo.sections[rid] = [
        ReportSection(report_id=rid, section_key="summary", current_version=1, display_order=0),
        ReportSection(report_id=rid, section_key="analysis", current_version=1, display_order=1),
    ]
    repo.versions[rid] = [
        ReportVersion(
            report_id=rid,
            version_no=1,
            change_seq=1,
            change_reason="gen",
            created_at=datetime.now(UTC),
            outline_snapshot=[
                {"key": "summary", "title": "Executive Summary"},
                {"key": "analysis", "title": "Analysis"},
            ],
        ),
    ]
    return repo, rid


@pytest.mark.asyncio
async def test_rerun_analysis_uses_the_paragraph_writer_and_persists_citations_and_footer() -> None:
    repo, rid = _make_repo_with_report()
    llm = ScriptedLLM()
    run_state = FakeRunState({RUN_ID: make_run_state()})

    new_v = await _usecase(repo, llm, run_state).execute(rid, "analysis", user_id=TEST_USER_ID)

    assert new_v == EXPECTED_BUMPED_REPORT_VERSION
    assert run_state.requested == [RUN_ID]
    assert len(llm.prompts) == ANALYSIS_CLAIM_COUNT
    assert all("<claim>分析の知見" in p and "<supporting_quotes>" in p for p in llm.prompts)
    body = repo.bumped_sections[0][3]
    assert body.startswith("再生成された段落の本文である。[S1]\n\n再生成された段落の本文である。[S2]")
    assert "- [S1] Title 1 — Pub 1 (https://example.com/1)" in body
    assert "- [S2] Title 2 — Pub 2 (https://example.com/2)" in body
    citations = repo.bumped_citations[0]
    assert citations is not None
    assert [(c["source_id"], c["short_id"], c["title"], c["url"]) for c in citations] == [
        ("uuid-1", "S1", "Title 1", "https://example.com/1"),
        ("uuid-2", "S2", "Title 2", "https://example.com/2"),
    ]


@pytest.mark.asyncio
async def test_rerun_from_a_run_that_recorded_no_links_still_names_the_articles() -> None:
    repo, rid = _make_repo_with_report()
    state = make_run_state()
    for entry in state["source_map"]["entries"].values():
        del entry["url"], entry["published_at"]

    await _usecase(repo, ScriptedLLM(), FakeRunState({RUN_ID: state})).execute(rid, "analysis", user_id=TEST_USER_ID)

    citations = repo.bumped_citations[0]
    assert citations is not None
    assert [(c["source_id"], c["short_id"], c["url"], c["published_at"]) for c in citations] == [
        ("uuid-1", "S1", "", ""),
        ("uuid-2", "S2", "", ""),
    ]


@pytest.mark.asyncio
async def test_rerun_summary_is_written_from_the_accepted_claims_of_the_run() -> None:
    repo, rid = _make_repo_with_report()
    llm = ScriptedLLM()
    run_state = FakeRunState({RUN_ID: make_run_state()})

    await _usecase(repo, llm, run_state).execute(rid, "summary", user_id=TEST_USER_ID)

    assert len(llm.prompts) == 1
    assert "分析の知見1を述べる。" in llm.prompts[0]
    assert repo.bumped_sections[0][1] == "summary"
    assert repo.bumped_citations[0]


@pytest.mark.asyncio
async def test_rerun_bumps_report_version_with_a_change_item_for_the_section() -> None:
    repo, rid = _make_repo_with_report()

    await _usecase(repo, ScriptedLLM(), FakeRunState({RUN_ID: make_run_state()})).execute(
        rid, "analysis", user_id=TEST_USER_ID
    )

    assert len(repo.bumped_versions) == 1
    assert "analysis" in repo.bumped_versions[0][2]


@pytest.mark.asyncio
async def test_rerun_without_a_successful_run_fails_and_persists_nothing() -> None:
    repo, rid = _make_repo_with_report()
    report = repo.reports[rid]
    repo.reports[rid] = replace(report, latest_successful_run_id=None)
    llm = ScriptedLLM()

    with pytest.raises(RerunStateUnavailableError, match="successful run"):
        await _usecase(repo, llm, FakeRunState()).execute(rid, "analysis", user_id=TEST_USER_ID)

    assert llm.prompts == []
    assert repo.bumped_versions == []
    assert repo.bumped_sections == []


@pytest.mark.asyncio
async def test_rerun_with_missing_checkpoint_fails_and_persists_nothing() -> None:
    repo, rid = _make_repo_with_report()
    llm = ScriptedLLM()

    with pytest.raises(RerunStateUnavailableError, match="checkpoint"):
        await _usecase(repo, llm, FakeRunState()).execute(rid, "analysis", user_id=TEST_USER_ID)

    assert llm.prompts == []
    assert repo.bumped_versions == []
    assert repo.bumped_sections == []


@pytest.mark.asyncio
async def test_rerun_of_a_section_the_run_never_planned_fails() -> None:
    repo, rid = _make_repo_with_report()
    state = make_run_state()
    state["outline"] = [state["outline"][0]]

    with pytest.raises(RerunStateUnavailableError, match="analysis"):
        await _usecase(repo, ScriptedLLM(), FakeRunState({RUN_ID: state})).execute(
            rid, "analysis", user_id=TEST_USER_ID
        )

    assert repo.bumped_sections == []


@pytest.mark.asyncio
async def test_rerun_that_would_end_with_zero_citations_fails_and_persists_nothing() -> None:
    repo, rid = _make_repo_with_report()
    run_state = FakeRunState({RUN_ID: make_run_state(evidence=False)})

    with pytest.raises(RerunQualityError, match="citation"):
        await _usecase(repo, ScriptedLLM(), run_state).execute(rid, "analysis", user_id=TEST_USER_ID)

    assert repo.bumped_versions == []
    assert repo.bumped_sections == []


@pytest.mark.asyncio
async def test_rerun_that_produces_only_refusal_text_fails_and_persists_nothing() -> None:
    repo, rid = _make_repo_with_report()
    llm = ScriptedLLM("提供された証拠に基づいた執筆は不可能です。")

    with pytest.raises(RerunQualityError, match="no usable text"):
        await _usecase(repo, llm, FakeRunState({RUN_ID: make_run_state()})).execute(
            rid, "analysis", user_id=TEST_USER_ID
        )

    assert repo.bumped_versions == []
    assert repo.bumped_sections == []


@pytest.mark.asyncio
async def test_rerun_whose_text_has_no_visible_citation_marker_is_rejected_by_the_writer_and_persists_nothing() -> None:
    repo, rid = _make_repo_with_report()
    llm = ScriptedLLM("引用の印を付けない段落の本文である。")

    with pytest.raises(RerunQualityError, match="no usable text"):
        await _usecase(repo, llm, FakeRunState({RUN_ID: make_run_state()})).execute(
            rid, "analysis", user_id=TEST_USER_ID
        )

    assert repo.bumped_sections == []


@pytest.mark.asyncio
async def test_rerun_with_checkpointing_disabled_says_so() -> None:
    repo, rid = _make_repo_with_report()

    with pytest.raises(RerunStateUnavailableError, match="disabled"):
        await _usecase(repo, ScriptedLLM(), FakeRunState(disabled=True)).execute(rid, "analysis", user_id=TEST_USER_ID)

    assert repo.bumped_versions == []


@pytest.mark.asyncio
async def test_rerun_of_the_summary_persists_the_summary_paragraph_the_writer_produced() -> None:
    repo, rid = _make_repo_with_report()

    await _usecase(repo, ScriptedLLM("要約の本文である。"), FakeRunState({RUN_ID: make_run_state()})).execute(
        rid, "summary", user_id=TEST_USER_ID
    )

    assert repo.bumped_sections[0][3] == "要約の本文である。"
    assert repo.bumped_citations[0]


@pytest.mark.asyncio
async def test_rerun_of_a_summary_that_says_two_parties_are_unrelated_is_persisted() -> None:
    repo, rid = _make_repo_with_report()
    text = "市は両社の取引と今回の事故は全く無関係だと説明した。"

    await _usecase(repo, ScriptedLLM(text), FakeRunState({RUN_ID: make_run_state()})).execute(
        rid, "summary", user_id=TEST_USER_ID
    )

    assert repo.bumped_sections[0][3] == text


def test_the_whole_section_legacy_prompt_is_gone() -> None:
    assert importlib.util.find_spec("acolyte.domain.writer_prompt") is None


@pytest.mark.asyncio
async def test_rerun_section_not_found_raises() -> None:
    repo, rid = _make_repo_with_report()
    uc = _usecase(repo, ScriptedLLM(), FakeRunState())

    with pytest.raises(ValueError, match="Section"):
        await uc.execute(rid, "nonexistent", user_id=TEST_USER_ID)


@pytest.mark.asyncio
async def test_rerun_section_report_not_found_raises() -> None:
    uc = _usecase(FakeRepo(), ScriptedLLM(), FakeRunState())

    with pytest.raises(ValueError, match="Report"):
        await uc.execute(uuid4(), "summary", user_id=TEST_USER_ID)
