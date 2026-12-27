"""The claim/finalise state machine, exercised against a real PostgreSQL.

The claim is one statement with a CTE, ``FOR UPDATE SKIP LOCKED`` and a lease
written into ``next_attempt_at``; none of that can be verified against a fake
cursor. Setup for this module is described in
tests/integration/test_notification_outbox_tx.py — same disposable database,
same always-rolled-back transaction.
"""

from __future__ import annotations

import json
import os
from collections.abc import AsyncIterator, Awaitable, Callable
from contextlib import AbstractAsyncContextManager, asynccontextmanager
from datetime import UTC, datetime, timedelta
from typing import Any
from uuid import UUID, uuid4

import psycopg
import pytest
from structlog.testing import capture_logs

from acolyte.domain.notification import PendingNotification
from acolyte.gateway.postgres_notification_outbox_gw import PostgresNotificationOutboxGateway
from acolyte.usecase.relay_notifications_uc import RelayNotificationsUsecase

_DSN = os.getenv("ACOLYTE_TEST_DB_DSN", "")
BACKLOG_AGE_SECONDS = 90.0

pytestmark = pytest.mark.skipif(
    not _DSN,
    reason="ACOLYTE_TEST_DB_DSN not set (needs a disposable Postgres with the acolyte schema)",
)


class _SingleConnectionPool:
    def __init__(self, conn: psycopg.AsyncConnection[Any]) -> None:
        self._conn = conn

    def connection(self) -> AbstractAsyncContextManager[psycopg.AsyncConnection[Any]]:
        return _conn_cm(self._conn)


@asynccontextmanager
async def _conn_cm(conn: psycopg.AsyncConnection[Any]) -> AsyncIterator[psycopg.AsyncConnection[Any]]:
    yield conn


class _RollbackError(Exception):
    pass


async def _insert_row(conn: psycopg.AsyncConnection[Any], dedupe_key: str, occurred_at: datetime) -> UUID:
    cur = await conn.execute(
        "INSERT INTO notification_outbox (dedupe_key, user_id, kind, payload, occurred_at) "
        "VALUES (%s, %s, %s, %s::jsonb, %s) RETURNING id",
        [
            dedupe_key,
            uuid4(),
            "acolyte_report_ready",
            json.dumps({"kind": "acolyte_report_ready", "url": "/acolyte/reports/x"}),
            occurred_at,
        ],
    )
    row = await cur.fetchone()
    assert row is not None
    return row[0]


async def _state_of(conn: psycopg.AsyncConnection[Any], notification_id: UUID) -> tuple[Any, ...]:
    cur = await conn.execute(
        "SELECT state, attempts, locked_by, last_error, forwarded_at, "
        "next_attempt_at > clock_timestamp() AS deferred "
        "FROM notification_outbox WHERE id = %s",
        [notification_id],
    )
    row = await cur.fetchone()
    assert row is not None
    return tuple(row)


async def _exercise_claim_and_finalise(
    conn: psycopg.AsyncConnection[Any],
    gw: PostgresNotificationOutboxGateway,
    occurred_at: datetime,
) -> None:
    async with conn.transaction():
        first = await _insert_row(conn, f"acolyte:{uuid4()}", occurred_at)
        second = await _insert_row(conn, f"acolyte:{uuid4()}", occurred_at)

        claimed = await gw.claim_batch("relay-1", 10)
        assert {c.notification_id for c in claimed} == {first, second}
        assert all(c.attempts == 1 for c in claimed)
        assert all(c.payload["kind"] == "acolyte_report_ready" for c in claimed)

        state, attempts, locked_by, _, _, deferred = await _state_of(conn, first)
        assert (state, attempts, locked_by, deferred) == ("forwarding", 1, "relay-1", True)

        # The lease is the whole reclaim mechanism: a second relay must
        # not pick the same rows up while the first is still forwarding.
        assert await gw.claim_batch("relay-2", 10) == []

        assert await gw.mark_forwarded(first, attempts=1)
        state, _, _, last_error, forwarded_at, _ = await _state_of(conn, first)
        assert state == "forwarded"
        assert last_error is None
        assert forwarded_at is not None

        assert await gw.mark_failed(second, attempts=1, error="connection refused")
        state, attempts, _, last_error, _, deferred = await _state_of(conn, second)
        assert (state, attempts, last_error) == ("pending", 1, "connection refused")
        # Retry is scheduled, but full jitter may draw ~0s, so only the
        # state transition is asserted, not the delay.

        # A backlog exists (one pending row, business time 90s old).
        assert await gw.oldest_pending_age_seconds() >= BACKLOG_AGE_SECONDS

        await conn.execute(
            "UPDATE notification_outbox SET attempts = 7, next_attempt_at = clock_timestamp() WHERE id = %s", [second]
        )
        (last_try,) = await gw.claim_batch("relay-1", 10)
        assert await gw.mark_failed(second, attempts=last_try.attempts, error="410 gone")
        state, _, _, last_error, _, _ = await _state_of(conn, second)
        assert (state, last_error) == ("dead", "410 gone")

        # Terminal rows leave the claim query, so the gauge falls back
        # to zero instead of reporting a backlog nobody can drain.
        assert await gw.oldest_pending_age_seconds() == 0.0
        assert await gw.claim_batch("relay-1", 10) == []

        raise _RollbackError


async def _exercise_expired_lease_death(
    conn: psycopg.AsyncConnection[Any],
    gw: PostgresNotificationOutboxGateway,
) -> None:
    async with conn.transaction():
        stranded = await _insert_row(conn, f"acolyte:{uuid4()}", datetime.now(UTC))
        # A relay that died mid-forward, eight times over: 'forwarding'
        # with an expired lease and no mark_failed ever reached.
        await conn.execute(
            "UPDATE notification_outbox SET state = 'forwarding', attempts = 8, "
            "next_attempt_at = clock_timestamp() - make_interval(secs => 1) WHERE id = %s",
            [stranded],
        )

        assert await gw.claim_batch("relay-1", 10) == []

        state, _, _, last_error, _, _ = await _state_of(conn, stranded)
        assert state == "dead"
        assert last_error == "lease expired with attempts exhausted"

        raise _RollbackError


@pytest.mark.asyncio
async def test_claim_leases_finalise_and_backlog_age() -> None:
    async with await psycopg.AsyncConnection.connect(_DSN, autocommit=False) as conn:
        gw = PostgresNotificationOutboxGateway(_SingleConnectionPool(conn))  # type: ignore[arg-type]
        occurred_at = datetime.now(UTC) - timedelta(seconds=BACKLOG_AGE_SECONDS)

        with pytest.raises(_RollbackError):
            await _exercise_claim_and_finalise(conn, gw, occurred_at)


@pytest.mark.asyncio
async def test_a_row_a_crashed_relay_left_behind_eventually_dies() -> None:
    async with await psycopg.AsyncConnection.connect(_DSN, autocommit=False) as conn:
        gw = PostgresNotificationOutboxGateway(_SingleConnectionPool(conn))  # type: ignore[arg-type]

        with pytest.raises(_RollbackError):
            await _exercise_expired_lease_death(conn, gw)


async def _snapshot(conn: psycopg.AsyncConnection[Any], notification_id: UUID) -> dict[str, Any]:
    cur = await conn.execute("SELECT to_jsonb(o) FROM notification_outbox o WHERE id = %s", [notification_id])
    row = await cur.fetchone()
    assert row is not None
    return row[0]


async def _expire_leases(conn: psycopg.AsyncConnection[Any]) -> None:
    await conn.execute("UPDATE notification_outbox SET next_attempt_at = clock_timestamp() - make_interval(secs => 1)")


@pytest.mark.asyncio
@pytest.mark.parametrize("late_write", ["forwarded", "failed"])
@pytest.mark.parametrize("new_holder_done", [False, True])
async def test_a_relay_whose_lease_expired_cannot_overwrite_the_new_holder(
    late_write: str, new_holder_done: bool
) -> None:
    async def exercise(conn: psycopg.AsyncConnection[Any]) -> None:
        gw = PostgresNotificationOutboxGateway(_SingleConnectionPool(conn))  # type: ignore[arg-type]
        async with conn.transaction():
            row_id = await _insert_row(conn, f"acolyte:{uuid4()}", datetime.now(UTC))
            (late,) = await gw.claim_batch("relay-a", 10)
            await _expire_leases(conn)
            (holder,) = await gw.claim_batch("relay-b", 10)
            assert holder.notification_id == row_id
            if new_holder_done:
                assert await gw.mark_forwarded(holder.notification_id, holder.attempts)
            before = await _snapshot(conn, row_id)

            if late_write == "forwarded":
                held = await gw.mark_forwarded(late.notification_id, late.attempts)
            else:
                held = await gw.mark_failed(late.notification_id, late.attempts, "timed out")

            assert held is False
            assert await _snapshot(conn, row_id) == before
            raise _RollbackError

    async with await psycopg.AsyncConnection.connect(_DSN, autocommit=False) as conn:
        with pytest.raises(_RollbackError):
            await exercise(conn)


class _Forwarder:
    def __init__(self, on_forward: Callable[[], Awaitable[None]]) -> None:
        self._on_forward = on_forward
        self.seen: list[PendingNotification] = []

    async def forward(self, notification: PendingNotification) -> None:
        self.seen.append(notification)
        await self._on_forward()


async def _accept() -> None:
    return None


@pytest.mark.asyncio
async def test_a_late_relay_does_not_cause_a_second_notification() -> None:
    async def exercise(conn: psycopg.AsyncConnection[Any]) -> None:
        gw = PostgresNotificationOutboxGateway(_SingleConnectionPool(conn))  # type: ignore[arg-type]
        holder = _Forwarder(_accept)
        holder_relay = RelayNotificationsUsecase(gw, holder, worker_id="relay-b", batch_size=10)

        async def taken_over() -> None:
            await _expire_leases(conn)
            assert await holder_relay.tick() == 1
            raise TimeoutError

        late_relay = RelayNotificationsUsecase(gw, _Forwarder(taken_over), worker_id="relay-a", batch_size=10)
        async with conn.transaction():
            row_id = await _insert_row(conn, f"acolyte:{uuid4()}", datetime.now(UTC))

            with capture_logs() as logs:
                assert await late_relay.tick() == 0
            await conn.execute("UPDATE notification_outbox SET next_attempt_at = clock_timestamp()")
            await holder_relay.tick()

            assert len(holder.seen) == 1
            assert (await _state_of(conn, row_id))[0] == "forwarded"
            assert [e["log_level"] for e in logs if e["event"] == "notification_lease_lost"] == ["warning"]
            raise _RollbackError

    async with await psycopg.AsyncConnection.connect(_DSN, autocommit=False) as conn:
        with pytest.raises(_RollbackError):
            await exercise(conn)
