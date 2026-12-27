"""Enrollment starts before the in-process :9443 listener consumes certs."""

from __future__ import annotations

import asyncio
import threading
import time
from unittest.mock import AsyncMock

import pytest

import auth_service
import tag_generator.service as service_mod
import tag_generator.stream_consumer as stream_consumer_mod
from tag_generator.stream_consumer import ConsumerConfig, StreamConsumer


@pytest.mark.asyncio
async def test_lifespan_starts_enrollment_before_inbound_tls(monkeypatch: pytest.MonkeyPatch) -> None:
    order: list[str] = []

    class _FakePki:
        async def aclose(self) -> None:
            order.append("pki_stop")

    async def _fake_enroll(service_name: str) -> _FakePki:
        assert service_name == "tag-generator"
        order.append("pki_start")
        return _FakePki()

    class _FakeRuntime:
        async def aclose(self) -> None:
            order.append("tls_stop")

    async def _fake_tls(_app: object, _bind: object) -> _FakeRuntime:
        order.append("tls_start")
        return _FakeRuntime()

    monkeypatch.setattr(auth_service, "start_enrollment", _fake_enroll)
    monkeypatch.setattr(auth_service, "start_inbound_tls_listener", _fake_tls)
    monkeypatch.setattr(auth_service.tag_service, "initialize", AsyncMock())
    monkeypatch.setattr(auth_service.tag_service, "cleanup", AsyncMock())
    monkeypatch.setattr(auth_service, "_run_background_tag_generation", lambda: None)

    async with auth_service.app.router.lifespan_context(auth_service.app):
        assert order[:2] == ["pki_start", "tls_start"]

    assert "tls_stop" in order
    assert "pki_stop" in order
    assert order.index("pki_start") < order.index("tls_start")
    assert order.index("tls_stop") < order.index("pki_stop")


@pytest.mark.asyncio
async def test_lifespan_stops_and_awaits_stream_consumers_before_closing_shared_clients(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """On shutdown, lifespan must signal both stream consumers to stop and await
    their threads before closing TLS/PKI handles and cleaning up tag_service.
    """
    expected_consumers = 2
    order: list[str] = []
    both_started = threading.Event()
    started_streams: list[str] = []
    created_consumers: list[StreamConsumer] = []

    class _FakeService:
        def __init__(self, _config: object = None) -> None:
            pass

        def run_service(self) -> None:
            pass

    class _FakeConsumer(StreamConsumer):
        def __init__(self, config: ConsumerConfig, handler: object) -> None:
            super().__init__(config, handler)  # type: ignore[arg-type]
            self._loop: asyncio.AbstractEventLoop | None = None
            self._stop_event: asyncio.Event | None = None

        async def start(self) -> None:
            self._loop = asyncio.get_running_loop()
            self._stop_event = asyncio.Event()
            if self._shutdown:
                self._stop_event.set()
            started_streams.append(self.config.stream_key)
            if len(started_streams) >= expected_consumers:
                both_started.set()
            await self._stop_event.wait()
            await asyncio.sleep(0.02)
            order.append(f"consumer_awaited:{self.config.stream_key}")

        def stop(self) -> None:
            order.append(f"consumer_stop:{self.config.stream_key}")
            super().stop()
            if self._loop is not None and self._stop_event is not None and not self._loop.is_closed():
                self._loop.call_soon_threadsafe(self._stop_event.set)

    def _make_consumer(config: ConsumerConfig, handler: object) -> _FakeConsumer:
        inst = _FakeConsumer(config, handler)  # type: ignore[arg-type]
        created_consumers.append(inst)
        return inst

    class _FakePki:
        async def aclose(self) -> None:
            order.append("pki_stop")

    async def _fake_enroll(_service_name: str) -> _FakePki:
        return _FakePki()

    class _FakeRuntime:
        async def aclose(self) -> None:
            order.append("tls_stop")

    async def _fake_tls(_app: object, _bind: object) -> _FakeRuntime:
        return _FakeRuntime()

    async def _fake_cleanup() -> None:
        order.append("tag_service_cleanup")

    monkeypatch.setattr(service_mod, "TagGeneratorService", _FakeService)
    monkeypatch.setattr(
        stream_consumer_mod.ConsumerConfig,
        "from_env",
        classmethod(lambda cls: ConsumerConfig(enabled=True, stream_key="alt:events:articles")),
    )
    monkeypatch.setattr(
        stream_consumer_mod.ConsumerConfig,
        "tags_stream_from_env",
        classmethod(lambda cls: ConsumerConfig(enabled=True, stream_key="alt:events:tags")),
    )
    monkeypatch.setattr(stream_consumer_mod, "StreamConsumer", _make_consumer)
    monkeypatch.setattr(auth_service, "start_enrollment", _fake_enroll)
    monkeypatch.setattr(auth_service, "start_inbound_tls_listener", _fake_tls)
    monkeypatch.setattr(auth_service.tag_service, "initialize", AsyncMock())
    monkeypatch.setattr(auth_service.tag_service, "cleanup", _fake_cleanup)

    try:
        async with auth_service.app.router.lifespan_context(auth_service.app):
            started = await asyncio.to_thread(both_started.wait, 2.0)
            assert started, "both stream consumers should start during lifespan"

        assert len(created_consumers) == expected_consumers
        assert all(c.is_stopped for c in created_consumers)
        assert "consumer_stop:alt:events:articles" in order
        assert "consumer_stop:alt:events:tags" in order
        assert "consumer_awaited:alt:events:articles" in order
        assert "consumer_awaited:alt:events:tags" in order
        assert order.index("consumer_awaited:alt:events:articles") < order.index("tls_stop")
        assert order.index("consumer_awaited:alt:events:tags") < order.index("tls_stop")
        assert order.index("tls_stop") < order.index("pki_stop")
        assert order.index("pki_stop") < order.index("tag_service_cleanup")
    finally:
        for c in created_consumers:
            StreamConsumer.stop(c)


@pytest.mark.asyncio
async def test_lifespan_shutdown_iterates_snapshot_of_consumers_and_threads(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """Shutdown must iterate a snapshot of _stream_consumers and _consumer_threads."""

    class _FakePki:
        async def aclose(self) -> None:
            pass

    async def _fake_enroll(_service_name: str) -> _FakePki:
        return _FakePki()

    class _FakeRuntime:
        async def aclose(self) -> None:
            pass

    async def _fake_tls(_app: object, _bind: object) -> _FakeRuntime:
        return _FakeRuntime()

    class _LateConsumer:
        def __init__(self) -> None:
            self.stopped = False

        def stop(self) -> None:
            self.stopped = True

    late_consumer = _LateConsumer()

    class _MutatingConsumer:
        def stop(self) -> None:
            auth_service._stream_consumers.append(late_consumer)

    class _LateThread(threading.Thread):
        def __init__(self) -> None:
            super().__init__()
            self.joined = False

        def is_alive(self) -> bool:
            return True

        def join(self, timeout: float | None = None) -> None:
            self.joined = True

    late_thread = _LateThread()

    class _MutatingThread(threading.Thread):
        def is_alive(self) -> bool:
            auth_service._consumer_threads.append(late_thread)
            return False

    monkeypatch.setattr(auth_service, "start_enrollment", _fake_enroll)
    monkeypatch.setattr(auth_service, "start_inbound_tls_listener", _fake_tls)
    monkeypatch.setattr(auth_service.tag_service, "initialize", AsyncMock())
    monkeypatch.setattr(auth_service.tag_service, "cleanup", AsyncMock())
    monkeypatch.setattr(auth_service, "_run_background_tag_generation", lambda: None)

    auth_service._stream_consumers.clear()
    auth_service._consumer_threads.clear()
    try:
        async with auth_service.app.router.lifespan_context(auth_service.app):
            auth_service._stream_consumers.append(_MutatingConsumer())
            auth_service._consumer_threads.append(_MutatingThread())

        assert late_consumer.stopped is False
        assert late_thread.joined is False
    finally:
        auth_service._stream_consumers.clear()
        auth_service._consumer_threads.clear()


@pytest.mark.asyncio
async def test_lifespan_shutdown_gives_all_consumers_one_shared_deadline(monkeypatch: pytest.MonkeyPatch) -> None:
    """Two consumers that do not finish must not double the time that shutdown takes."""

    async def _no_tls(_app: object, _bind: object) -> None:
        return None

    monkeypatch.setattr(auth_service, "start_enrollment", AsyncMock(return_value=None))
    monkeypatch.setattr(auth_service, "start_inbound_tls_listener", _no_tls)
    monkeypatch.setattr(auth_service.tag_service, "initialize", AsyncMock())
    monkeypatch.setattr(auth_service.tag_service, "cleanup", AsyncMock())
    monkeypatch.setattr(auth_service, "_run_background_tag_generation", lambda: None)
    monkeypatch.setattr(auth_service, "_CONSUMER_SHUTDOWN_TIMEOUT_SECONDS", 1.0)
    less_than_two_deadlines = 1.6

    release = threading.Event()
    stuck = [threading.Thread(target=release.wait, daemon=True) for _ in range(2)]
    for thread in stuck:
        thread.start()
    try:
        async with auth_service.app.router.lifespan_context(auth_service.app):
            auth_service._consumer_threads.extend(stuck)
            started = time.monotonic()
        assert time.monotonic() - started < less_than_two_deadlines
    finally:
        release.set()
