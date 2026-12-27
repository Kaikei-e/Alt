"""Unit tests for SubworkerDAO."""

from __future__ import annotations

from types import SimpleNamespace
from unittest.mock import AsyncMock, MagicMock
from uuid import uuid4

import pytest

from recap_subworker.db.dao import (
    DiagnosticEntry,
    NewRun,
    PersistedCluster,
    PersistedSentence,
    SubworkerDAO,
)

EXPECTED_INSERTED_RUN_ID = 99


@pytest.mark.asyncio
async def test_insert_run_returns_generated_id() -> None:
    session = AsyncMock()
    result = MagicMock()
    result.scalar_one.return_value = EXPECTED_INSERTED_RUN_ID
    session.execute.return_value = result
    dao = SubworkerDAO(session)

    run_id = await dao.insert_run(
        NewRun(job_id=uuid4(), genre="ai", status="running", request_payload={})
    )

    assert run_id == EXPECTED_INSERTED_RUN_ID
    session.execute.assert_awaited()


@pytest.mark.asyncio
async def test_find_run_by_idempotency_returns_record() -> None:
    job_id = uuid4()
    session = AsyncMock()
    # `.first` must be a plain (non-async) MagicMock: AsyncMock cascades
    # "async" to every auto-created child attribute, so leaving `.first`
    # unset here would make `result.first()` return an unawaited coroutine.
    result = MagicMock()
    result.first = MagicMock(
        return_value=SimpleNamespace(
            id=1,
            job_id=job_id,
            genre="ai",
            status="running",
            cluster_count=0,
            request_payload={"idempotency_key": "abc"},
            response_payload=None,
            error_message=None,
        )
    )
    session.execute.return_value = result
    dao = SubworkerDAO(session)

    record = await dao.find_run_by_idempotency(job_id, "ai", "abc")

    assert record is not None
    assert record.run_id == 1
    session.execute.assert_awaited()


@pytest.mark.asyncio
async def test_insert_clusters_inserts_sentences() -> None:
    session = AsyncMock()
    cluster_result = MagicMock()
    cluster_result.scalar_one.return_value = 7
    execute_results = [cluster_result, MagicMock()]
    session.execute.side_effect = execute_results
    dao = SubworkerDAO(session)
    cluster = PersistedCluster(
        cluster_id=0,
        size=2,
        label="topic",
        top_terms=["ai"],
        stats={"avg_sim": 0.9},
        sentences=[
            PersistedSentence(
                article_id="art-1",
                paragraph_idx=0,
                sentence_id=0,
                sentence_text="Sentence with enough length for storage.",
                lang="ja",
                score=0.8,
            )
        ],
    )

    await dao.insert_clusters(42, [cluster])

    assert session.execute.await_count == len(execute_results)
    first_stmt = session.execute.await_args_list[0].args[0]
    assert "recap_subworker_clusters" in str(first_stmt)


@pytest.mark.asyncio
async def test_upsert_diagnostics_uses_conflict_update() -> None:
    session = AsyncMock()
    dao = SubworkerDAO(session)

    await dao.upsert_diagnostics(1, [DiagnosticEntry(metric="embed_ms", value=1.23)])

    session.execute.assert_awaited()
    stmt = session.execute.await_args_list[0].args[0]
    assert "ON CONFLICT" in str(stmt)


@pytest.mark.asyncio
async def test_upsert_run_diagnostics_uses_conflict_update() -> None:
    session = AsyncMock()
    dao = SubworkerDAO(session)

    await dao.upsert_run_diagnostics(
        run_id=42,
        cluster_avg_similarity_mean=0.85,
        cluster_avg_similarity_variance=0.01,
        cluster_avg_similarity_p95=0.92,
        cluster_avg_similarity_max=0.95,
        cluster_count=5,
    )

    session.execute.assert_awaited()
    stmt = session.execute.await_args_list[0].args[0]
    assert "ON CONFLICT" in str(stmt)
    assert "recap_run_diagnostics" in str(stmt)


@pytest.mark.asyncio
async def test_fail_orphaned_runs_updates_every_running_row() -> None:
    session = AsyncMock()
    result = MagicMock()
    running_rows = [(1,), (2,)]
    result.all = MagicMock(return_value=running_rows)
    session.execute.return_value = result
    dao = SubworkerDAO(session)

    swept = await dao.fail_orphaned_runs("orphaned by restart")

    assert swept == len(running_rows)
    stmt = session.execute.await_args.args[0]
    compiled = stmt.compile()
    assert "UPDATE recap_subworker_runs SET status" in str(compiled)
    assert "WHERE recap_subworker_runs.status = " in str(compiled)
    assert "failed" in compiled.params.values()
    assert "running" in compiled.params.values()
    assert "finished_at=clock_timestamp()" in str(compiled)
    assert "orphaned by restart" in compiled.params.values()


@pytest.mark.asyncio
async def test_fail_orphaned_admin_jobs_updates_every_running_row() -> None:
    session = AsyncMock()
    result = MagicMock()
    running_rows = [(uuid4(),), (uuid4(),)]
    result.all = MagicMock(return_value=running_rows)
    session.execute.return_value = result
    dao = SubworkerDAO(session)

    swept = await dao.fail_orphaned_admin_jobs("admin job orphaned by restart")

    assert swept == len(running_rows)
    stmt = session.execute.await_args.args[0]
    compiled = stmt.compile()
    assert "UPDATE admin_jobs SET status" in str(compiled)
    assert "WHERE admin_jobs.status = " in str(compiled)
    assert "failed" in compiled.params.values()
    assert "running" in compiled.params.values()
    assert "admin job orphaned by restart" in compiled.params.values()


@pytest.mark.asyncio
async def test_mark_run_failure_only_updates_running_run() -> None:
    session = AsyncMock()
    result = MagicMock()
    result.all = MagicMock(return_value=[])
    session.execute.return_value = result
    dao = SubworkerDAO(session)

    updated = await dao.mark_run_failure(42, "failed", "connection is closed")

    assert updated is False
    stmt = session.execute.await_args.args[0]
    compiled = stmt.compile()
    assert "UPDATE recap_subworker_runs SET status" in str(compiled)
    assert "WHERE recap_subworker_runs.id = " in str(compiled)
    assert "AND recap_subworker_runs.status = " in str(compiled)
    assert "running" in compiled.params.values()
    assert "finished_at=clock_timestamp()" in str(compiled)


@pytest.mark.asyncio
async def test_mark_run_success_records_the_end_of_the_run() -> None:
    session = AsyncMock()

    await SubworkerDAO(session).mark_run_success(42, 3, {}, "partial")

    compiled = session.execute.await_args.args[0].compile()
    assert "finished_at=clock_timestamp()" in str(compiled)
