"""The report pipeline completes against exactly the answers the staging LLM stub gives.

The browser-level suite in e2e/playwright/acolyte-orchestrator drives a run through the
real graph against compose/news-creator-ollama-stub and the seeded corpus. This test
replays that slice in process: the real nodes, a language model that returns what the stub
returns for each prompt, and search, rerank and article text shaped like the seed.
"""

from __future__ import annotations

import asyncio
import importlib.util
import json
import re
from dataclasses import replace
from pathlib import Path
from typing import TYPE_CHECKING, Any
from uuid import UUID, uuid4

import pytest
from langgraph.checkpoint.memory import MemorySaver

from acolyte.config.settings import Settings
from acolyte.domain.hyde import build_hyde_messages, sanitize_hyde_output
from acolyte.gateway.memory_report_gw import MemoryReportGateway
from acolyte.port.evidence_provider import ArticleHit
from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.nodes.writer_node import WriterNode
from acolyte.usecase.graph.report_graph import build_report_graph
from acolyte.usecase.rerun_section_uc import RerunSectionUsecase
from tests.fake_article_content import FakeArticleContent

if TYPE_CHECKING:
    from types import ModuleType

    from acolyte.domain.report import Report

_REPO_ROOT = Path(__file__).resolve().parents[3]
_STUB_DIR = _REPO_ROOT / "compose" / "news-creator-ollama-stub"
_SEED = _REPO_ROOT / "e2e" / "fixtures" / "acolyte-orchestrator" / "seed-docs.json"
_TEST_USER_ID = UUID("00000000-0000-0000-0000-000000000001")
_TOPIC = "AI infrastructure trends"
_SNIPPET_CHARS = 120


def _load_stub_answers() -> ModuleType:
    spec = importlib.util.spec_from_file_location("deterministic_answers", _STUB_DIR / "deterministic_answers.py")
    assert spec is not None
    assert spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


_ANSWERS = _load_stub_answers()


class _StubLLM:
    """Answers like the stub: an Acolyte prompt gets its deterministic answer, anything else a QueryPlan-shaped JSON."""

    def __init__(self) -> None:
        self.unrecognised: list[str] = []

    async def generate(self, prompt: str, **_: object) -> LLMResponse:
        answer = _ANSWERS.acolyte_answer(prompt)
        if answer is None:
            self.unrecognised.append(prompt[:80])
            answer = json.dumps({"reasoning": "unrecognised prompt"})
        return LLMResponse(text=answer, model="stub-model")


def _seed() -> list[dict[str, Any]]:
    return json.loads(_SEED.read_text(encoding="utf-8"))


def _html_body(content: str) -> str:
    return "".join(f"<p>{sentence}。</p>" for sentence in content.split("。") if sentence)


class _SeedSearch:
    """What search-indexer returns for the test user's seeded documents whose title shares a word with the query."""

    async def search_articles(self, query: str, *, user_id: UUID, **_: object) -> list[ArticleHit]:
        wanted = {w.lower() for w in query.split()}
        return [
            ArticleHit(
                article_id=doc["id"],
                title=doc["title"],
                tags=doc["tags"],
                score=0.9,
                language=doc["language"],
                snippet=doc["content"][:_SNIPPET_CHARS],
            )
            for doc in _seed()
            if doc["user_id"] == str(user_id) and wanted & {w.lower() for w in re.findall(r"[A-Za-z]+", doc["title"])}
        ]


class _StubRerank:
    async def score(self, query: str, candidates: list[str]) -> list[float]:
        return [_ANSWERS.rerank_score(query, candidate) for candidate in candidates]


class _ReportWithSuccessfulRun(MemoryReportGateway):
    """The in-memory gateway never records which run succeeded; the rerun reads it from the report row."""

    def __init__(self, successful_run_id: UUID) -> None:
        super().__init__()
        self._successful_run_id = successful_run_id

    async def get_report(self, report_id: UUID) -> Report | None:
        report = await super().get_report(report_id)
        return None if report is None else replace(report, latest_successful_run_id=self._successful_run_id)


class _StateOf:
    def __init__(self, state: dict) -> None:
        self._state = state

    async def load_run_state(self, run_id: UUID) -> dict | None:
        return self._state


@pytest.mark.asyncio
async def test_a_run_against_the_stub_answers_persists_a_version_and_a_section_can_be_rerun(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    monkeypatch.setenv("ACOLYTE_DB_DSN", "postgresql://test:test@localhost:5439/test")
    run_id = uuid4()
    repo = _ReportWithSuccessfulRun(run_id)
    llm = _StubLLM()
    settings = Settings()
    report = await repo.create_report("slice", "market_analysis", user_id=_TEST_USER_ID)
    graph = build_report_graph(
        llm,
        _SeedSearch(),
        repo,
        relevance_scorer=_StubRerank(),
        article_content=FakeArticleContent({doc["id"]: _html_body(doc["content"]) for doc in _seed()}),
        checkpointer=MemorySaver(),
        settings=settings,
    )

    result = await graph.ainvoke(
        {
            "report_id": str(report.report_id),
            "run_id": str(run_id),
            "brief": {"topic": _TOPIC, "report_type": "market_analysis"},
            "revision_count": 0,
            "user_id": _TEST_USER_ID,
        },
        {"configurable": {"thread_id": f"acolyte-run:{run_id}"}},
    )

    assert result.get("failure_code") is None, result.get("error")
    assert llm.unrecognised == []
    stored = await repo.get_report(report.report_id)
    assert stored is not None
    assert stored.current_version == 1
    sections = {s.section_key for s in await repo.get_sections(report.report_id)}
    assert {"executive_summary", "analysis", "conclusion"} <= sections
    assert re.search(r"\[S\d+\]", result["sections"]["analysis"])
    assert re.search(r"\[S\d+\]", result["sections"]["conclusion"])

    rerun = RerunSectionUsecase(
        repo,
        WriterNode(llm, settings=settings),
        _StateOf(dict(result)),
        generation_slot=asyncio.Semaphore(1),
    )

    assert await rerun.execute(report.report_id, "analysis", user_id=_TEST_USER_ID) == stored.current_version + 1


def test_a_prompt_that_is_not_acolytes_gets_no_acolyte_answer() -> None:
    assert _ANSWERS.acolyte_answer("Summarize this article in three bullets.") is None


@pytest.mark.parametrize("target_lang", ["en", "ja"])
def test_the_query_expansion_prompt_is_recognised_and_answered_with_a_usable_passage(target_lang: str) -> None:
    system_prompt, user_prompt = build_hyde_messages(_TOPIC, target_lang)

    answer = _ANSWERS.acolyte_answer(f"{system_prompt}\n{user_prompt}")

    assert answer is not None
    assert sanitize_hyde_output(answer, target_lang) is not None


@pytest.mark.parametrize(
    "candidate", ["AI infrastructure trends in GPU cluster scaling", "Rust borrow checker in depth", ""]
)
def test_rerank_scores_every_candidate_above_the_default_floor(monkeypatch: pytest.MonkeyPatch, candidate: str) -> None:
    monkeypatch.setenv("ACOLYTE_DB_DSN", "postgresql://test:test@localhost:5439/test")
    score = _ANSWERS.rerank_score(_TOPIC, candidate)

    assert score >= Settings().rerank_score_floor
    assert score == _ANSWERS.rerank_score(_TOPIC, candidate)


def test_rerank_scores_a_matching_candidate_above_an_unrelated_one() -> None:
    assert _ANSWERS.rerank_score(_TOPIC, "AI infrastructure trends in GPU cluster scaling") > _ANSWERS.rerank_score(
        _TOPIC, "Rust borrow checker in depth"
    )
