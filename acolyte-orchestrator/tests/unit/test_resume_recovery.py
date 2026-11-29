"""Regression tests for the operator resume path (scripts/resume_run.py).

Two defects that only surface when a run is resumed rather than started:

- "error"/"failure_code" are LastValue channels, so a failed attempt's values
  are restored from the checkpoint. connect_service's "terminal checkpoint
  without final_version_no, re-running pipeline" branch feeds the initial
  state back in untouched, so _finalize_guard saw the *previous* attempt's
  error and aborted with no_evidence — every resume failed identically, even
  after the upstream that caused the original failure had recovered (and the
  10-minute circuit breaker then blocked the ordinary retry too).

- Article bodies only ever live in the process-local MemoryContentStore LRU,
  filled as a side effect of the gatherer's search. A run resumed in a fresh
  process hydrates 0 of N curated articles; that used to be an INFO log plus
  a generic end-of-pipeline "no_content", indistinguishable from articles
  that genuinely carry no body.
"""

from __future__ import annotations

import json
from types import SimpleNamespace
from unittest.mock import MagicMock
from uuid import UUID, uuid4

import pytest
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from langgraph.checkpoint.memory import MemorySaver
from structlog.testing import capture_logs

from acolyte.config.settings import Settings
from acolyte.domain.brief import ReportBrief
from acolyte.domain.run import ReportRun
from acolyte.gateway.memory_content_store import MemoryContentStore
from acolyte.gateway.memory_job_gw import MemoryJobGateway
from acolyte.gateway.memory_report_gw import MemoryReportGateway
from acolyte.handler.connect_service import AcolyteConnectService
from acolyte.port.evidence_provider import ArticleHit, EvidenceProviderError, RecapHit
from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.report_graph import build_report_graph
from scripts.resume_run import _build_pipeline_deps
from tests.backend_token import sign_backend_token

_TOPIC = "AI trends 2026"
_SIGNING_KEY = Ed25519PrivateKey.generate()
CUSTOM_CONTENT_STORE_MAX_SIZE = 42


class FakeLLM:
    """Writer gets generic prose, critic always accepts, curator selects nothing
    (the deterministic <= max_evidence path keeps everything anyway)."""

    def __init__(self) -> None:
        self.prompts: list[str] = []

    async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
        self.prompts.append(prompt)
        if "critic" in prompt.lower() or "evaluate" in prompt.lower():
            return LLMResponse(
                text=json.dumps({"reasoning": "ok", "verdict": "accept", "revise_sections": [], "feedback": {}}),
                model="fake-model",
            )
        if "curator" in prompt.lower() or "select" in prompt.lower():
            return LLMResponse(text=json.dumps([]), model="fake-model")
        return LLMResponse(text="Generated section content.[S1]", model="fake-model")


class RecoveringEvidence:
    """Every search fails until `recovered` flips — the upstream outage that
    produced the failed checkpoint, then healed before the operator resumed."""

    def __init__(self) -> None:
        self.recovered = False

    async def search_articles(self, query: str, **kwargs: object) -> list[ArticleHit]:
        if not self.recovered:
            raise EvidenceProviderError
        return [ArticleHit(article_id="art-1", title="Article One", score=1.0, language="en")]

    async def fetch_article_metadata(self, article_ids: list[str]) -> list:
        return []

    async def fetch_article_body(self, article_id: str) -> str:
        return ""

    async def search_recaps(self, query: str, *, limit: int = 10) -> list[RecapHit]:
        if not self.recovered:
            raise EvidenceProviderError
        return []


class ArticleOnlyEvidence:
    """Search always returns one article; bodies live only in the content store."""

    async def search_articles(self, query: str, **kwargs: object) -> list[ArticleHit]:
        return [ArticleHit(article_id="art-1", title="Article One", score=1.0, language="en")]

    async def fetch_article_metadata(self, article_ids: list[str]) -> list:
        return []

    async def fetch_article_body(self, article_id: str) -> str:
        return ""

    async def search_recaps(self, query: str, *, limit: int = 10) -> list[RecapHit]:
        return []


class RecapOnlyEvidence:
    """No articles at all — nothing for the hydrator to request a body for."""

    async def search_articles(self, query: str, **kwargs: object) -> list[ArticleHit]:
        return []

    async def fetch_article_metadata(self, article_ids: list[str]) -> list:
        return []

    async def fetch_article_body(self, article_id: str) -> str:
        return ""

    async def search_recaps(self, query: str, *, limit: int = 10) -> list[RecapHit]:
        return [RecapHit(recap_id="recap-1", title="Recap One", score=1.0)]


def _service(graph: object, repo: MemoryReportGateway, jobs: MemoryJobGateway) -> AcolyteConnectService:
    settings = SimpleNamespace(
        checkpoint_enabled=True,
        default_model="fake-model",
        resolve_backend_token_verify_key=_SIGNING_KEY.public_key,
    )
    return AcolyteConnectService(settings, repo, job_queue=jobs, graph=graph)  # type: ignore[bad-argument-type]


# --- Finding 038: the checkpoint's stale error must not abort the re-run ---


def _generate_test_token(user_id: UUID) -> str:
    return sign_backend_token(_SIGNING_KEY, user_id)


@pytest.mark.asyncio
async def test_resume_after_upstream_recovery_clears_the_previous_attempts_error() -> None:
    """scripts/resume_run.py re-runs a terminal, version-less checkpoint. The
    failed attempt's error must not survive into the new attempt's
    finalize_guard, or the resume can only ever reproduce no_evidence."""
    llm = FakeLLM()
    evidence = RecoveringEvidence()
    repo = MemoryReportGateway()
    jobs = MemoryJobGateway()
    user_id = uuid4()
    report = await repo.create_report("Test Report", "weekly_briefing", user_id=user_id)
    run = await jobs.create_run(report.report_id, 1)
    content_store = MemoryContentStore()
    await content_store.store("art-1", "Article One has a full body with plenty of relevant sentences to cite.")
    graph = build_report_graph(llm, evidence, repo, content_store=content_store, checkpointer=MemorySaver())
    service = _service(graph, repo, jobs)

    # Attempt 1: upstream is down — no_evidence, terminal checkpoint, no version.

    assert report.user_id is not None
    await service.resume_pipeline(
        str(report.report_id),
        str(run.run_id),
        {"topic": _TOPIC},
        token=_generate_test_token(report.user_id),
    )
    failed = await jobs.get_run(run.run_id)
    assert failed is not None
    assert failed.run_status == "failed"
    assert failed.failure_code == "no_evidence"

    # Attempt 2: operator resumes once search-indexer is back.
    evidence.recovered = True

    assert report.user_id is not None
    await service.resume_pipeline(
        str(report.report_id),
        str(run.run_id),
        {"topic": _TOPIC},
        token=_generate_test_token(report.user_id),
    )

    # The stale no_evidence is gone. This fake LLM plans no claims, so the re-run
    # now ends at the content gate instead of persisting a version of empty sections.
    resumed = await jobs.get_run(run.run_id)
    assert resumed is not None
    assert resumed.failure_code == "quality_gate_failed"
    assert resumed.run_status == "failed"
    stored = await repo.get_report(report.report_id)
    assert stored is not None
    assert stored.current_version == 0


# --- Finding 039: an empty content store must be its own, explicit failure ---


@pytest.mark.asyncio
async def test_resume_with_empty_content_store_fails_with_content_store_miss() -> None:
    """The gatherer's search populated the LRU in the *previous* process; the
    resumed run hydrates 0/N and must say so, not report a generic
    end-of-pipeline no_content."""
    llm = FakeLLM()
    repo = MemoryReportGateway()
    jobs = MemoryJobGateway()
    user_id = uuid4()
    report = await repo.create_report("Test Report", "weekly_briefing", user_id=user_id)
    run = await jobs.create_run(report.report_id, 1)
    graph = build_report_graph(
        llm,
        ArticleOnlyEvidence(),
        repo,
        content_store=MemoryContentStore(),  # fresh process — nothing cached
        checkpointer=MemorySaver(),
    )
    service = _service(graph, repo, jobs)

    assert report.user_id is not None
    await service.resume_pipeline(
        str(report.report_id),
        str(run.run_id),
        {"topic": _TOPIC},
        token=_generate_test_token(report.user_id),
    )

    failed = await jobs.get_run(run.run_id)
    assert failed is not None
    assert failed.run_status == "failed"
    # The literal is what an operator reads out of report_runs.failure_code,
    # and what start_run_uc's circuit breaker matches on — pin the string.
    assert failed.failure_code == "content_store_miss"
    assert (await repo.get_report(report.report_id)).current_version == 0  # type: ignore[optional-member-access]


@pytest.mark.asyncio
async def test_content_store_miss_aborts_before_the_writer_runs() -> None:
    """Fail at the hydration boundary, not 70 minutes of LLM calls later."""
    llm = FakeLLM()
    repo = MemoryReportGateway()
    user_id = uuid4()
    report = await repo.create_report("Test Report", "weekly_briefing", user_id=user_id)

    graph = build_report_graph(llm, ArticleOnlyEvidence(), repo, content_store=MemoryContentStore())
    result = await graph.ainvoke(
        {
            "report_id": str(report.report_id),
            "run_id": str(uuid4()),
            "brief": {"topic": _TOPIC},
            "revision_count": 0,
            "user_id": user_id,
        }
    )

    assert result.get("curated")  # the curator did select the article
    assert not result.get("sections")  # …but the writer never ran
    assert not result.get("critique")


@pytest.mark.asyncio
async def test_recap_only_run_is_not_a_content_store_miss() -> None:
    """Zero articles requested means zero hydrated is correct, not a miss."""
    llm = FakeLLM()
    repo = MemoryReportGateway()
    user_id = uuid4()
    report = await repo.create_report("Test Report", "weekly_briefing", user_id=user_id)

    graph = build_report_graph(llm, RecapOnlyEvidence(), repo, content_store=MemoryContentStore())
    result = await graph.ainvoke(
        {
            "report_id": str(report.report_id),
            "run_id": str(uuid4()),
            "brief": {"topic": _TOPIC},
            "revision_count": 0,
            "user_id": user_id,
        }
    )

    assert result.get("failure_code") != "content_store_miss"


def test_resume_run_announces_that_its_content_store_starts_empty() -> None:
    """scripts/resume_run.py builds a brand-new LRU. Article bodies only enter
    it as a side effect of the gatherer's search, so a resume past the gatherer
    hydrates 0/N — the operator must be told that up front instead of inferring
    it from the failure code much later."""
    with capture_logs() as logs:
        _hyde_generator, content_store = _build_pipeline_deps(
            Settings(content_store_max_size=CUSTOM_CONTENT_STORE_MAX_SIZE), MagicMock()
        )

    assert isinstance(content_store, MemoryContentStore)
    assert len(content_store) == 0
    warnings = [e for e in logs if e.get("log_level") == "warning"]
    assert warnings, "an empty content store on resume must be logged, not silent"
    assert warnings[0].get("hydration_failure_code") == "content_store_miss"
    assert warnings[0].get("max_size") == CUSTOM_CONTENT_STORE_MAX_SIZE


# --- Sanity: the brief round-trip resume_run.py performs stays intact ---


@pytest.mark.asyncio
async def test_resume_pipeline_accepts_a_brief_dict_from_the_repository() -> None:
    """resume_run.py resolves run -> report -> brief.to_dict() before calling
    resume_pipeline; the recovery fixes must not change that contract."""
    llm = FakeLLM()
    evidence = ArticleOnlyEvidence()
    repo = MemoryReportGateway()
    jobs = MemoryJobGateway()
    user_id = uuid4()
    report = await repo.create_report("Test Report", "weekly_briefing", user_id=user_id)
    await repo.create_brief(report.report_id, ReportBrief(topic=_TOPIC, report_type="weekly_briefing"))
    run = await jobs.create_run(report.report_id, 1)

    content_store = MemoryContentStore()
    await content_store.store("art-1", "Article One has a full body with plenty of relevant sentences to cite.")
    graph = build_report_graph(llm, evidence, repo, content_store=content_store, checkpointer=MemorySaver())
    service = _service(graph, repo, jobs)

    brief = await repo.get_brief(report.report_id)
    assert brief is not None

    assert report.user_id is not None
    await service.resume_pipeline(
        str(report.report_id),
        str(run.run_id),
        brief.to_dict(),
        token=_generate_test_token(report.user_id),
    )

    completed = await jobs.get_run(run.run_id)
    assert completed is not None
    assert completed.run_status == "succeeded"
    assert completed.run_id == UUID(str(run.run_id))


@pytest.mark.asyncio
async def test_memory_job_gateway_enforces_run_status_transitions() -> None:
    """MemoryJobGateway must enforce the same status transition rules as Postgres:
    failed -> mark_running -> running (clearing failure fields) -> complete_run -> succeeded,
    succeeded -> fail_run is a no-op, and cancelled -> mark_running is refused."""
    gw = MemoryJobGateway()
    report_id = uuid4()

    run = await gw.create_run(report_id, 1)
    await gw.fail_run(run.run_id, "no_evidence", "upstream down")
    failed = await gw.get_run(run.run_id)
    assert failed is not None
    assert failed.run_status == "failed"
    assert failed.finished_at is not None
    assert failed.failure_code == "no_evidence"
    assert failed.failure_message == "upstream down"

    await gw.mark_running(run.run_id, "planner-m", "writer-m", "critic-m")
    running = await gw.get_run(run.run_id)
    assert running is not None
    assert running.run_status == "running"
    assert running.finished_at is None
    assert running.failure_code is None
    assert running.failure_message is None

    await gw.complete_run(run.run_id)
    succeeded = await gw.get_run(run.run_id)
    assert succeeded is not None
    assert succeeded.run_status == "succeeded"
    assert succeeded.finished_at is not None

    # succeeded -> fail_run is a no-op
    await gw.fail_run(run.run_id, "pipeline_crashed", "late crash")
    after_fail = await gw.get_run(run.run_id)
    assert after_fail is not None
    assert after_fail.run_status == "succeeded"
    assert after_fail.failure_code is None
    assert after_fail.failure_message is None

    # cancelled -> mark_running is refused, and complete_run is a no-op
    cancelled_id = uuid4()
    gw._runs[cancelled_id] = ReportRun(
        run_id=cancelled_id,
        report_id=report_id,
        target_version_no=2,
        run_status="cancelled",
    )
    with pytest.raises(RuntimeError, match=str(cancelled_id)):
        await gw.mark_running(cancelled_id, "planner-m", "writer-m", "critic-m")
    await gw.complete_run(cancelled_id)
    cancelled = await gw.get_run(cancelled_id)
    assert cancelled is not None
    assert cancelled.run_status == "cancelled"
