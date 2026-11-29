"""The relevance gate ends a run before any text is read or written."""

from __future__ import annotations

from datetime import datetime
from uuid import UUID, uuid4

import pytest
from langgraph.checkpoint.memory import MemorySaver

from acolyte.port.evidence_provider import ArticleHit, RecapHit
from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.report_graph import (
    INSUFFICIENT_EVIDENCE_FAILURE_CODE,
    NO_EVIDENCE_FAILURE_CODE,
    _RelevanceGuard,
    _route_relevance_guard,
    build_report_graph,
)
from tests.conftest import TEST_USER_ID
from tests.curation_deps import curation_deps
from tests.fake_article_content import FakeArticleContent
from tests.fake_relevance import FakeRelevanceScorer
from tests.unit.test_report_graph_evidence_gate import FakeLLM, FakeReportRepo

MIN_RELEVANT = 3
BODY = "Example Corp announced a new plant in 2026 that will add 400 jobs across three regions."


class _ThreeArticles:
    async def search_articles(
        self,
        query: str,
        *,
        user_id: UUID,
        limit: int = 20,
        published_after: datetime | None = None,
        published_before: datetime | None = None,
    ) -> list[ArticleHit]:
        return [ArticleHit(article_id=f"art-{i}", title=f"Article {i}", score=1.0, language="en") for i in range(3)]

    async def search_recaps(self, query: str, *, limit: int = 10) -> list[RecapHit]:
        return []


class _RecordingLLM(FakeLLM):
    def __init__(self) -> None:
        self.prompts: list[str] = []

    async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
        self.prompts.append(prompt)
        return await super().generate(prompt, **kwargs)


def _state(report_id: object) -> dict:
    return {
        "report_id": str(report_id),
        "run_id": str(uuid4()),
        "brief": {"topic": "Example Corp"},
        "revision_count": 0,
        "user_id": TEST_USER_ID,
    }


# --- the guard node and router in isolation ---


@pytest.mark.asyncio
async def test_guard_aborts_below_the_minimum_with_the_counts_in_the_message() -> None:
    result = await _RelevanceGuard(MIN_RELEVANT)({"relevant_evidence_count": 2})

    assert result["failure_code"] == INSUFFICIENT_EVIDENCE_FAILURE_CODE
    assert "2" in result["error"]
    assert str(MIN_RELEVANT) in result["error"]


@pytest.mark.asyncio
async def test_guard_message_states_scored_surviving_and_unscored_counts() -> None:
    result = await _RelevanceGuard(MIN_RELEVANT)(
        {"relevant_evidence_count": 1, "scored_evidence_count": 120, "unscored_evidence_count": 37}
    )

    assert "scored 120" in result["error"]
    assert "surviving 1" in result["error"]
    assert "unscored 37" in result["error"]


@pytest.mark.asyncio
async def test_guard_passes_at_the_minimum() -> None:
    assert await _RelevanceGuard(MIN_RELEVANT)({"relevant_evidence_count": MIN_RELEVANT}) == {}


@pytest.mark.asyncio
async def test_guard_keeps_the_no_evidence_verdict_for_a_gatherer_failure() -> None:
    result = await _RelevanceGuard(MIN_RELEVANT)(
        {"relevant_evidence_count": 0, "error": "All evidence searches failed"}
    )

    assert result == {"failure_code": NO_EVIDENCE_FAILURE_CODE}


def test_router_aborts_on_any_failure_code_and_continues_otherwise() -> None:
    assert _route_relevance_guard({"failure_code": INSUFFICIENT_EVIDENCE_FAILURE_CODE}) == "abort"
    assert _route_relevance_guard({}) == "continue"


# --- through the compiled graph ---


@pytest.mark.asyncio
async def test_too_few_relevant_articles_end_the_run_before_hydration_and_persist_nothing() -> None:
    llm = _RecordingLLM()
    repo = FakeReportRepo()
    report = await repo.create_report("Test Report", "weekly_briefing", user_id=TEST_USER_ID)
    content = FakeArticleContent({f"art-{i}": BODY for i in range(3)})
    scorer = FakeRelevanceScorer({"Article 0": 0.9, "Article 1": 0.9}, default=0.0)
    deps = curation_deps(scorer, min_relevant_evidence=MIN_RELEVANT)

    graph = build_report_graph(llm, _ThreeArticles(), repo, article_content=content, **deps)
    result = await graph.ainvoke(_state(report.report_id))

    assert result["failure_code"] == INSUFFICIENT_EVIDENCE_FAILURE_CODE
    assert "2" in result["error"]
    assert content.calls == []
    assert not result.get("hydrated_evidence")
    assert not result.get("sections")
    assert result.get("final_version_no") is None
    assert repo.bump_version_calls == 0
    assert repo.section_versions == []
    assert not any("Normalize one quote" in p for p in llm.prompts)


@pytest.mark.asyncio
async def test_the_simple_pipeline_without_article_content_is_gated_too() -> None:
    llm = _RecordingLLM()
    repo = FakeReportRepo()
    report = await repo.create_report("Test Report", "weekly_briefing", user_id=TEST_USER_ID)
    deps = curation_deps(FakeRelevanceScorer(default=0.0), min_relevant_evidence=MIN_RELEVANT)

    result = await build_report_graph(llm, _ThreeArticles(), repo, **deps).ainvoke(_state(report.report_id))

    assert result["failure_code"] == INSUFFICIENT_EVIDENCE_FAILURE_CODE
    assert repo.bump_version_calls == 0


@pytest.mark.asyncio
async def test_a_rerank_failure_fails_the_run_with_its_own_code_and_never_continues_unscored() -> None:
    llm = _RecordingLLM()
    repo = FakeReportRepo()
    report = await repo.create_report("Test Report", "weekly_briefing", user_id=TEST_USER_ID)
    content = FakeArticleContent({f"art-{i}": BODY for i in range(3)})
    deps = curation_deps(FakeRelevanceScorer(fail=True))

    graph = build_report_graph(llm, _ThreeArticles(), repo, article_content=content, **deps)
    result = await graph.ainvoke(_state(report.report_id))

    assert result["failure_code"] == "rerank_failed"
    assert "scorer unavailable" in result["error"]
    assert content.calls == []
    assert repo.bump_version_calls == 0
    assert result.get("final_version_no") is None


@pytest.mark.asyncio
async def test_a_rerun_on_the_same_thread_after_an_abort_starts_clean() -> None:
    """The first attempt is rejected by the gate; once the scorer rates the articles relevant the same thread runs through."""
    llm = FakeLLM()
    repo = FakeReportRepo()
    report = await repo.create_report("Test Report", "weekly_briefing", user_id=TEST_USER_ID)
    content = FakeArticleContent({f"art-{i}": BODY for i in range(3)})
    scorer = FakeRelevanceScorer(default=0.0)
    deps = curation_deps(scorer, min_relevant_evidence=MIN_RELEVANT)
    graph = build_report_graph(llm, _ThreeArticles(), repo, article_content=content, checkpointer=MemorySaver(), **deps)
    config = {"configurable": {"thread_id": "t-relevance-rerun"}}

    first = await graph.ainvoke(_state(report.report_id), config)
    assert first["failure_code"] == INSUFFICIENT_EVIDENCE_FAILURE_CODE

    scorer.default = 0.9
    second = await graph.ainvoke(_state(report.report_id), config)

    assert second.get("failure_code") is None
    assert second["relevant_evidence_count"] == MIN_RELEVANT
    assert second.get("final_version_no") is not None
