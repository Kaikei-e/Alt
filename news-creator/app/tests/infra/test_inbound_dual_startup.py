"""A failed startup on the plaintext listener must end the process instead of leaving :9443 serving."""

from __future__ import annotations

import asyncio
import ssl
from types import SimpleNamespace
from typing import ClassVar

import pytest

from news_creator.infra import inbound_server

_LISTENERS = 2


class _FakeServer:
    """Stands in for uvicorn.Server; the plaintext listener is the one that runs the lifespan."""

    instances: ClassVar[list[_FakeServer]] = []
    plaintext_starts: ClassVar[bool] = False
    all_started: ClassVar[asyncio.Event]

    def __init__(self, config: SimpleNamespace) -> None:
        self.config = config
        self.started = False
        self._exit = asyncio.Event()
        _FakeServer.instances.append(self)

    @property
    def should_exit(self) -> bool:
        return self._exit.is_set()

    @should_exit.setter
    def should_exit(self, value: bool) -> None:
        if value:
            self._exit.set()

    async def serve(self) -> None:
        runs_lifespan = getattr(self.config, "lifespan", "auto") != "off"
        if runs_lifespan and not _FakeServer.plaintext_starts:
            return
        self.started = True
        if sum(s.started for s in _FakeServer.instances) == _LISTENERS:
            _FakeServer.all_started.set()
        await self._exit.wait()


async def _never_rotates(reloader: object) -> None:
    del reloader
    await asyncio.Event().wait()


@pytest.fixture
def fake_listeners(monkeypatch: pytest.MonkeyPatch) -> type[_FakeServer]:
    _FakeServer.instances = []
    _FakeServer.plaintext_starts = False
    _FakeServer.all_started = asyncio.Event()
    monkeypatch.setattr(
        inbound_server.uvicorn, "Config", lambda *a, **kw: SimpleNamespace(**kw)
    )
    monkeypatch.setattr(inbound_server.uvicorn, "Server", _FakeServer)
    monkeypatch.setattr(inbound_server, "watch_inbound_cert_rotation", _never_rotates)
    monkeypatch.setattr(inbound_server, "inbound_mtls_port", lambda: 0)
    monkeypatch.setattr(inbound_server, "ssl_context_factory_for", lambda ctx: None)
    monkeypatch.setattr(inbound_server, "wrap_http_protocol", lambda proto: proto)
    monkeypatch.setattr(
        inbound_server,
        "inbound_listener_timeouts",
        lambda: SimpleNamespace(response_header_timeout=0),
    )
    return _FakeServer


def _config() -> inbound_server._DualServeConfig:
    return inbound_server._DualServeConfig(
        host="127.0.0.1",
        plaintext_port=0,
        log_level="info",
        keep_alive=5,
        ctx=ssl.create_default_context(),
        reloader=SimpleNamespace(),  # type: ignore[arg-type]
    )


def test_plaintext_startup_failure_stops_mtls_and_exits_nonzero(
    fake_listeners: type[_FakeServer],
) -> None:
    async def run() -> None:
        await asyncio.wait_for(inbound_server._serve_dual(_config()), timeout=2)

    with pytest.raises(SystemExit) as exc:
        asyncio.run(run())

    assert exc.value.code not in (0, None)
    mtls = next(
        s
        for s in fake_listeners.instances
        if getattr(s.config, "lifespan", "auto") == "off"
    )
    assert mtls.should_exit is True


def test_normal_shutdown_after_startup_is_not_a_failure(
    fake_listeners: type[_FakeServer],
) -> None:
    fake_listeners.plaintext_starts = True

    async def run() -> None:
        task = asyncio.create_task(inbound_server._serve_dual(_config()))
        await asyncio.wait_for(fake_listeners.all_started.wait(), timeout=2)
        for server in fake_listeners.instances:
            server.should_exit = True
        await asyncio.wait_for(task, timeout=2)

    asyncio.run(run())
