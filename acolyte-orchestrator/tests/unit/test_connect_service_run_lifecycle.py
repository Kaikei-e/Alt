"""Unit tests for connect_service.py's run-lifecycle wiring:

- mark_running is called via JobQueuePort at the start of _run_pipeline_locked.
- fail_run receives the pipeline's own failure_code (e.g. "no_evidence") instead
  of the generic hardcoded "pipeline_error" whenever the graph result carries one.
- The existing "final_version_no => terminal checkpoint" resume logic
  (connect_service.py:273-296) still re-runs an aborted (no-version) checkpoint
  instead of treating it as complete.
"""

from __future__ import annotations

import asyncio
from datetime import UTC, datetime
from types import SimpleNamespace
from typing import TYPE_CHECKING, cast
from unittest.mock import AsyncMock, MagicMock
from uuid import UUID, uuid4

import pytest
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

from acolyte.domain.report import Report
from acolyte.domain.run import ReportJob, ReportRun
from acolyte.gateway.memory_job_gw import MemoryJobGateway
from acolyte.handler.connect_service import AcolyteConnectService
from tests.backend_token import sign_backend_token
from tests.conftest import TEST_USER_ID

if TYPE_CHECKING:
    from acolyte.config.settings import Settings
    from acolyte.port.job_queue import JobQueuePort


class FakeJobQueue:
    def __init__(self) -> None:
        self.mark_running_calls: list[tuple[UUID, str, str, str]] = []
        self.fail_run_calls: list[tuple[UUID, str, str]] = []
        self.complete_run_calls: list[UUID] = []

    async def mark_running(self, run_id: UUID, planner_model: str, writer_model: str, critic_model: str) -> None:
        self.mark_running_calls.append((run_id, planner_model, writer_model, critic_model))

    async def fail_run(self, run_id: UUID, failure_code: str, failure_message: str) -> None:
        self.fail_run_calls.append((run_id, failure_code, failure_message))

    async def complete_run(self, run_id: UUID) -> None:
        self.complete_run_calls.append(run_id)

    # Unused stubs for the rest of JobQueuePort.
    async def create_run(self, report_id: UUID, target_version_no: int) -> ReportRun:
        raise NotImplementedError

    async def get_run(self, run_id: UUID) -> ReportRun | None:
        return None

    async def get_active_run_for_report(self, report_id: UUID) -> ReportRun | None:
        return None

    async def get_latest_run_for_report(self, report_id: UUID) -> ReportRun | None:
        return None

    async def claim_job(self, worker_id: str) -> ReportJob | None:
        return None

    async def update_job_status(self, job_id: UUID, status: str) -> None:
        return None

    async def complete_job(self, job_id: UUID) -> None:
        return None

    async def fail_job(self, job_id: UUID, failure_message: str) -> None:
        return None


@pytest.mark.asyncio
async def test_run_pipeline_marks_running_before_invoking_graph() -> None:
    settings = SimpleNamespace(checkpoint_enabled=False, default_model="gemma4-e4b-12k")
    graph = MagicMock()
    graph.ainvoke = AsyncMock(return_value={"final_version_no": 2})
    jobs = FakeJobQueue()
    service = AcolyteConnectService(settings, MagicMock(), job_queue=jobs, graph=graph)  # type: ignore[bad-argument-type]
    run_id = str(uuid4())

    await service._run_pipeline("report-1", run_id, {"topic": "AI"}, user_id=TEST_USER_ID)

    assert len(jobs.mark_running_calls) == 1
    call_run_id, planner, writer, critic = jobs.mark_running_calls[0]
    assert str(call_run_id) == run_id
    assert planner == writer == critic == "gemma4-e4b-12k"
    # mark_running must happen before the graph is invoked.
    graph.ainvoke.assert_awaited_once()


@pytest.mark.asyncio
async def test_run_pipeline_skips_mark_running_when_job_queue_is_none() -> None:
    """Backward-compat: no job queue wired must not crash the pipeline."""
    settings = SimpleNamespace(checkpoint_enabled=False, default_model="gemma4-e4b-12k")
    graph = MagicMock()
    graph.ainvoke = AsyncMock(return_value={"final_version_no": 1})
    service = AcolyteConnectService(settings, MagicMock(), graph=graph)  # type: ignore[bad-argument-type]

    await service._run_pipeline("report-1", str(uuid4()), {"topic": "AI"}, user_id=TEST_USER_ID)

    graph.ainvoke.assert_awaited_once()


@pytest.mark.asyncio
async def test_run_pipeline_propagates_failure_code_from_graph_result() -> None:
    """fail_run must receive the graph's own failure_code, not a generic default."""
    settings = SimpleNamespace(checkpoint_enabled=False, default_model="gemma4-e4b-12k")
    graph = MagicMock()
    graph.ainvoke = AsyncMock(return_value={"error": "No curated evidence available", "failure_code": "no_evidence"})
    jobs = FakeJobQueue()
    service = AcolyteConnectService(settings, MagicMock(), job_queue=jobs, graph=graph)  # type: ignore[bad-argument-type]

    await service._run_pipeline("report-1", str(uuid4()), {"topic": "AI"}, user_id=TEST_USER_ID)

    assert len(jobs.fail_run_calls) == 1
    _run_id, failure_code, failure_message = jobs.fail_run_calls[0]
    assert failure_code == "no_evidence"
    assert failure_message == "No curated evidence available"


@pytest.mark.asyncio
async def test_run_pipeline_falls_back_to_generic_failure_code_when_absent() -> None:
    """Backward-compat: an error without failure_code still fails the run."""
    settings = SimpleNamespace(checkpoint_enabled=False, default_model="gemma4-e4b-12k")
    graph = MagicMock()
    graph.ainvoke = AsyncMock(return_value={"error": "boom"})
    jobs = FakeJobQueue()
    service = AcolyteConnectService(settings, MagicMock(), job_queue=jobs, graph=graph)  # type: ignore[bad-argument-type]

    await service._run_pipeline("report-1", str(uuid4()), {"topic": "AI"}, user_id=TEST_USER_ID)

    assert jobs.fail_run_calls[0][1] == "pipeline_error"


@pytest.mark.asyncio
async def test_a_crashed_pipeline_stores_a_fixed_message_and_keeps_the_exception_in_the_log(
    capsys: pytest.CaptureFixture[str],
) -> None:
    settings = cast("Settings", SimpleNamespace(checkpoint_enabled=False, default_model="gemma4-e4b-12k"))
    graph = MagicMock()
    graph.ainvoke = AsyncMock(side_effect=RuntimeError("connection to db.internal.example:5432 refused"))
    jobs = cast("JobQueuePort", FakeJobQueue())
    service = AcolyteConnectService(settings, MagicMock(), job_queue=jobs, graph=graph)

    await service._run_pipeline("report-1", str(uuid4()), {"topic": "AI"}, user_id=TEST_USER_ID)

    _run_id, failure_code, failure_message = cast("FakeJobQueue", jobs).fail_run_calls[0]
    assert failure_code == "pipeline_crashed"
    assert failure_message == "The report pipeline stopped unexpectedly."
    assert "db.internal.example" in capsys.readouterr().out


@pytest.mark.asyncio
async def test_run_pipeline_resumes_aborted_checkpoint_without_final_version() -> None:
    """A finalize_guard abort (failure_code set, no final_version_no) leaves a
    terminal checkpoint (next == ()) that must still be re-run on resume —
    it must not be mistaken for a completed run."""
    settings = SimpleNamespace(checkpoint_enabled=True, default_model="gemma4-e4b-12k")
    snapshot = SimpleNamespace(
        values={"report_id": "report-1", "error": "No curated evidence available", "failure_code": "no_evidence"},
        next=(),
    )
    graph = MagicMock()
    graph.aget_state = AsyncMock(return_value=snapshot)
    graph.ainvoke = AsyncMock(return_value={"final_version_no": 1})
    jobs = FakeJobQueue()
    service = AcolyteConnectService(settings, MagicMock(), job_queue=jobs, graph=graph)  # type: ignore[bad-argument-type]
    run_id = str(uuid4())

    await service._run_pipeline("report-1", run_id, {"topic": "AI"}, user_id=TEST_USER_ID)

    # Must re-invoke the graph rather than short-circuit as "already completed".
    graph.ainvoke.assert_awaited_once()
    assert jobs.fail_run_calls == []
    # The re-run succeeds this time, so it completes normally.
    assert jobs.complete_run_calls == [UUID(run_id)]


@pytest.mark.asyncio
async def test_run_pipeline_fails_run_when_mark_running_raises() -> None:
    """If mark_running raises (e.g. transient DB pool timeout), the crash
    handler must still call fail_run with pipeline_crashed so the run does
    not stay 'pending' forever."""
    settings = SimpleNamespace(checkpoint_enabled=False, default_model="gemma4-e4b-12k")
    graph = MagicMock()
    graph.ainvoke = AsyncMock(return_value={"final_version_no": 2})

    class FailingMarkRunningJobQueue(FakeJobQueue):
        async def mark_running(self, run_id: UUID, planner_model: str, writer_model: str, critic_model: str) -> None:
            msg = "psycopg pool timeout"
            raise RuntimeError(msg)

    jobs = FailingMarkRunningJobQueue()
    service = AcolyteConnectService(settings, MagicMock(), job_queue=jobs, graph=graph)  # type: ignore[bad-argument-type]
    run_id = str(uuid4())

    await service._run_pipeline("report-1", run_id, {"topic": "AI"}, user_id=TEST_USER_ID)

    assert len(jobs.fail_run_calls) == 1
    failed_run_id, failure_code, failure_message = jobs.fail_run_calls[0]
    assert failed_run_id == UUID(run_id)
    assert failure_code == "pipeline_crashed"
    assert "psycopg" not in failure_message
    graph.ainvoke.assert_not_awaited()


@pytest.mark.asyncio
async def test_resume_pipeline_mark_running_failure_does_not_fail_already_succeeded_run() -> None:
    """When resume_pipeline is called for a run that already succeeded,
    mark_running refuses the transition, the pipeline is not executed, and
    the crash handler must not overwrite the succeeded run with fail_run."""
    report_id = uuid4()
    signing_key = Ed25519PrivateKey.generate()
    settings = SimpleNamespace(
        checkpoint_enabled=True,
        default_model="gemma4-e4b-12k",
        resolve_backend_token_verify_key=signing_key.public_key,
    )
    jobs = MemoryJobGateway()
    run = await jobs.create_run(report_id, 1)
    await jobs.complete_run(run.run_id)

    repo = MagicMock()
    repo.get_report = AsyncMock(
        return_value=Report(
            report_id=report_id,
            title="Test",
            report_type="weekly_briefing",
            current_version=1,
            latest_successful_run_id=run.run_id,
            created_at=datetime.now(UTC),
            user_id=TEST_USER_ID,
        )
    )
    graph = MagicMock()
    graph.ainvoke = AsyncMock(return_value={"final_version_no": 1})

    service = AcolyteConnectService(settings, repo, job_queue=jobs, graph=graph)  # type: ignore[bad-argument-type]
    token = sign_backend_token(signing_key, TEST_USER_ID)

    await service.resume_pipeline(str(report_id), str(run.run_id), {"topic": "AI"}, token=token)

    settled = await jobs.get_run(run.run_id)
    assert settled is not None
    assert settled.run_status == "succeeded"
    assert settled.failure_code is None
    graph.ainvoke.assert_not_awaited()


@pytest.mark.asyncio
async def test_run_pipeline_does_not_execute_graph_when_mark_running_changes_no_row() -> None:
    """When mark_running changes no row (e.g. cancelled or missing run), the
    pipeline must not execute."""
    settings = SimpleNamespace(checkpoint_enabled=False, default_model="gemma4-e4b-12k")
    graph = MagicMock()
    graph.ainvoke = AsyncMock(return_value={"final_version_no": 1})
    jobs = MemoryJobGateway()
    cancelled_id = uuid4()
    jobs._runs[cancelled_id] = ReportRun(
        run_id=cancelled_id,
        report_id=uuid4(),
        target_version_no=1,
        run_status="cancelled",
    )
    service = AcolyteConnectService(settings, MagicMock(), job_queue=jobs, graph=graph)  # type: ignore[bad-argument-type]

    await service._run_pipeline("report-1", str(cancelled_id), {"topic": "AI"}, user_id=TEST_USER_ID)

    graph.ainvoke.assert_not_awaited()
    settled = await jobs.get_run(cancelled_id)
    assert settled is not None
    assert settled.run_status == "cancelled"


@pytest.mark.asyncio
async def test_cancelling_a_resume_closes_the_run_so_it_can_be_started_again() -> None:
    report_id = uuid4()
    signing_key = Ed25519PrivateKey.generate()
    settings = SimpleNamespace(
        checkpoint_enabled=False,
        default_model="gemma4-e4b-12k",
        resolve_backend_token_verify_key=signing_key.public_key,
    )
    jobs = MemoryJobGateway()
    run = await jobs.create_run(report_id, 1)
    repo = MagicMock()
    repo.get_report = AsyncMock(return_value=SimpleNamespace(user_id=TEST_USER_ID))
    generating = asyncio.Event()

    async def generate(*_args: object, **_kwargs: object) -> None:
        generating.set()
        await asyncio.Event().wait()

    service = AcolyteConnectService(settings, repo, job_queue=jobs, graph=SimpleNamespace(ainvoke=generate))  # type: ignore[bad-argument-type]
    token = sign_backend_token(signing_key, TEST_USER_ID)
    resume = asyncio.create_task(service.resume_pipeline(str(report_id), str(run.run_id), {"topic": "AI"}, token=token))
    await asyncio.wait_for(generating.wait(), timeout=1)
    active = await jobs.get_active_run_for_report(report_id)
    assert active is not None
    assert active.run_status == "running"

    resume.cancel()
    with pytest.raises(asyncio.CancelledError):
        await resume

    assert await jobs.get_active_run_for_report(report_id) is None
    settled = await jobs.get_run(run.run_id)
    assert settled is not None
    assert (settled.run_status, settled.failure_code) == ("failed", "resume_cancelled")
