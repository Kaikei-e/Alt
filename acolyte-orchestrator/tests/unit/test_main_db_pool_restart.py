"""The report pool of the composition root across a restart of its database."""

from __future__ import annotations

import asyncio
import contextlib
import importlib
import sys
from typing import TYPE_CHECKING

import pytest

if TYPE_CHECKING:
    from collections.abc import AsyncIterator
    from types import ModuleType

_SSL_REQUEST = 80877103
_POOLED = 6


def _message(kind: bytes, body: bytes = b"") -> bytes:
    return kind + (len(body) + 4).to_bytes(4, "big") + body


class _FakePostgres:
    """Enough of the PostgreSQL wire protocol to log in and to answer statements without parameters."""

    def __init__(self) -> None:
        self._clients: list[asyncio.StreamWriter] = []
        self._server: asyncio.Server | None = None
        self.refusals = 0
        self.closed_by_client = 0

    @property
    def dsn(self) -> str:
        assert self._server is not None
        return f"postgresql://test@127.0.0.1:{self._server.sockets[0].getsockname()[1]}/test"

    async def start(self) -> None:
        self._server = await asyncio.start_server(self._serve, "127.0.0.1", 0)

    def cut_connections(self, count: int | None = None) -> None:
        """What a restarted database looks like to its clients: old sessions are gone, new ones are welcome."""
        for writer in self._clients[:count]:
            writer.close()
        del self._clients[:count]

    async def stop(self) -> None:
        self.cut_connections()
        assert self._server is not None
        self._server.close()
        await self._server.wait_closed()

    async def _serve(self, reader: asyncio.StreamReader, writer: asyncio.StreamWriter) -> None:
        self._clients.append(writer)
        with contextlib.suppress(asyncio.IncompleteReadError, ConnectionError):
            await self._log_in(reader, writer)
            while True:
                kind = await reader.readexactly(1)
                body = await reader.readexactly(int.from_bytes(await reader.readexactly(4), "big") - 4)
                if kind == b"Q":
                    writer.write(self._answer(body.rstrip(b"\0")))
                elif kind == b"X":
                    self.closed_by_client += 1
        if writer in self._clients:
            self._clients.remove(writer)
        writer.close()

    @staticmethod
    async def _log_in(reader: asyncio.StreamReader, writer: asyncio.StreamWriter) -> None:
        while True:
            body = await reader.readexactly(int.from_bytes(await reader.readexactly(4), "big") - 4)
            if int.from_bytes(body[:4], "big") != _SSL_REQUEST:
                break
            writer.write(b"N")
        writer.write(
            _message(b"R", bytes(4))
            + _message(b"S", b"server_version\x0017.0\0")
            + _message(b"S", b"client_encoding\0UTF8\0")
            + _message(b"K", bytes(8))
            + _message(b"Z", b"I")
        )

    def _answer(self, statement: bytes) -> bytes:
        if self.refusals:
            self.refusals -= 1
            return _message(b"E", b"SERROR\0C57014\0Mcanceling statement\0\0") + _message(b"Z", b"I")
        if not statement:
            return _message(b"I") + _message(b"Z", b"I")
        status = b"I" if statement.startswith((b"COMMIT", b"ROLLBACK")) else b"T"
        return _message(b"C", statement.split()[0] + b"\0") + _message(b"Z", status)


@pytest.fixture
async def database() -> AsyncIterator[_FakePostgres]:
    server = _FakePostgres()
    await server.start()
    yield server
    await server.stop()


@pytest.fixture
async def main_module(database: _FakePostgres, monkeypatch: pytest.MonkeyPatch) -> AsyncIterator[ModuleType]:
    """A fresh main.py: a pool opens only once, so the copy other tests import is not used up here."""
    monkeypatch.setenv("ACOLYTE_DB_DSN", database.dsn)
    monkeypatch.delitem(sys.modules, "main", raising=False)
    module = importlib.import_module("main")
    # A repeated statement would switch to the extended protocol, which the fake server does not speak.
    module._pool.kwargs = {"prepare_threshold": None}
    await module._pool.open()
    yield module
    await module._pool.close()


async def _statement(module: ModuleType, together: asyncio.Barrier | None = None) -> None:
    async with module._pool.connection() as conn:
        await conn.execute("SELECT 1")
        if together is not None:
            await together.wait()


async def _concurrent_statements(module: ModuleType) -> None:
    together = asyncio.Barrier(_POOLED)
    await asyncio.gather(*(_statement(module, together) for _ in range(_POOLED)))


@pytest.mark.asyncio
async def test_reads_after_a_database_restart_are_answered_within_two_seconds(
    main_module: ModuleType, database: _FakePostgres
) -> None:
    await _concurrent_statements(main_module)
    assert main_module._pool.get_stats()["pool_available"] == _POOLED

    database.cut_connections()

    async with asyncio.timeout(2):
        for _ in range(_POOLED):
            await _statement(main_module)


@pytest.mark.asyncio
async def test_recovery_from_an_outage_never_closes_a_working_connection(
    main_module: ModuleType, database: _FakePostgres
) -> None:
    await _concurrent_statements(main_module)

    async with asyncio.timeout(2):
        for _ in range(3):
            database.cut_connections(2)
            await _concurrent_statements(main_module)

    assert database.closed_by_client == 0


@pytest.mark.asyncio
async def test_an_error_on_a_living_connection_closes_no_connection(
    main_module: ModuleType, database: _FakePostgres
) -> None:
    await _concurrent_statements(main_module)

    database.refusals = 1
    await _statement(main_module)

    assert database.refusals == 0
    assert database.closed_by_client == 0
