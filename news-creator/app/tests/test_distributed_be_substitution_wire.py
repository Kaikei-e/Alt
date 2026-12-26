"""Wire-level tests for a dead target that the router keeps listing and answers for with another model."""

import asyncio
import logging
from collections.abc import AsyncIterator, Iterator
from contextlib import asynccontextmanager
from types import SimpleNamespace
from typing import Any
from unittest.mock import MagicMock

import pytest
import pytest_asyncio
from aiohttp import web
from aiohttp.test_utils import TestServer
from opentelemetry.metrics import NoOpMeter

from news_creator.config.distributed_be_config import RemoteTarget
from news_creator.domain.models import LLMGenerateResponse
from news_creator.gateway import dispatch_metrics, remote_health_checker
from news_creator.gateway.distributing_gateway import DistributingGateway
from news_creator.gateway.remote_chat_driver import RemoteChatDriver
from news_creator.gateway.remote_health_checker import RemoteHealthChecker

FRAIL = "provider-a/model-a:27b"
STEADY = "provider-b/model-b"
PROMPT = "<|turn>user\nSummarize this invented article.<turn|>\n<|turn>model\n"
COOLDOWN_SECONDS = 60


class _Router:
    """An OpenAI-compatible router: `down` upstreams stay listed, and `substitute` answers for them if set."""

    def __init__(self) -> None:
        self.listed = [FRAIL, STEADY]
        self.down: set[str] = set()
        self.substitute: str | None = STEADY
        self.reply_model: dict[str, dict[str, Any]] = {}
        self.asked: list[str] = []
        self.steady_held: asyncio.Event | None = None
        self.release_steady = asyncio.Event()

    async def models(self, _request: web.Request) -> web.Response:
        return web.json_response({"data": [{"id": name} for name in self.listed]})

    async def chat(self, request: web.Request) -> web.Response:
        asked = (await request.json())["model"]
        self.asked.append(asked)
        served = asked
        if asked in self.down:
            if self.substitute is None or self.substitute in self.down:
                return web.json_response({"error": "upstream refused"}, status=502)
            served = self.substitute
        if asked == STEADY and self.steady_held and not self.steady_held.is_set():
            self.steady_held.set()
            await self.release_steady.wait()
        return web.json_response(
            {
                **self.reply_model.get(served, {"model": served.partition("/")[2]}),
                "choices": [
                    {
                        "message": {"content": f"summary by {served}"},
                        "finish_reason": "stop",
                    }
                ],
            }
        )


class _Service:
    """The real gateway, driver and health checker in front of a `_Router`, on a hand-driven clock."""

    def __init__(self, router: _Router, base_url: str, clock: SimpleNamespace) -> None:
        self.router = router
        self._clock = clock
        self.checker = RemoteHealthChecker(
            [RemoteTarget(base_url, name, 32768) for name in router.listed],
            cooldown_seconds=COOLDOWN_SECONDS,
        )
        local = MagicMock(config=None)
        local.initialize = local.cleanup = _async_none
        local.hold_slot = _local_slot
        local.generate_raw = _local_summary
        self.gateway = DistributingGateway(
            local, self.checker, RemoteChatDriver(timeout_seconds=5)
        )

    async def summarize(self) -> str:
        self._clock.now += 1
        async with self.gateway.hold_slot(is_high_priority=False):
            result = await self.gateway.generate_raw(PROMPT)
        return result.response

    async def summarize_times(self, count: int) -> list[str]:
        return [await self.summarize() for _ in range(count)]

    async def pass_time(self, seconds: float) -> None:
        self._clock.now += seconds
        await self.checker._check_all()

    async def summarize_while_steady_is_busy(self) -> str:
        """Occupy the steady target with one request, then send a second one."""
        held = self.router.steady_held = asyncio.Event()
        self.router.release_steady.clear()
        first = asyncio.create_task(self.summarize())
        try:
            async with asyncio.timeout(5):
                await held.wait()
            return await self.summarize()
        finally:
            self.router.release_steady.set()
            await first

    def healthy(self, model: str) -> bool:
        return next(s["healthy"] for s in self.checker.status() if s["model"] == model)


async def _async_none() -> None:
    return None


@asynccontextmanager
async def _local_slot(is_high_priority: bool = False) -> AsyncIterator[Any]:
    yield 0.0, None, None


async def _local_summary(_prompt: str, **_kwargs: object) -> LLMGenerateResponse:
    return LLMGenerateResponse(response="local summary", model="local", done=True)


@pytest.fixture(autouse=True)
def _own_meter() -> Iterator[None]:
    dispatch_metrics.reset_metrics_for_tests(NoOpMeter("test"))
    yield
    dispatch_metrics.reset_metrics_for_tests(None)


@pytest.fixture
def clock(monkeypatch: pytest.MonkeyPatch) -> SimpleNamespace:
    state = SimpleNamespace(now=1000.0)
    monkeypatch.setattr(
        remote_health_checker, "time", SimpleNamespace(monotonic=lambda: state.now)
    )
    return state


@pytest.fixture
def router() -> _Router:
    return _Router()


@pytest_asyncio.fixture
async def service(router: _Router, clock: SimpleNamespace) -> AsyncIterator[_Service]:
    async with _serving(router, clock) as running:
        yield running


@asynccontextmanager
async def _serving(router: _Router, clock: SimpleNamespace) -> AsyncIterator[_Service]:
    app = web.Application()
    app.router.add_get("/v1/models", router.models)
    app.router.add_post("/v1/chat/completions", router.chat)
    server = TestServer(app)
    await server.start_server()
    running = _Service(router, str(server.make_url("")).rstrip("/"), clock)
    await running.gateway.initialize()
    try:
        yield running
    finally:
        await running.gateway.cleanup()
        await server.close()


@pytest.mark.asyncio
async def test_two_working_targets_share_the_requests(service: _Service) -> None:
    await service.summarize_times(4)

    assert service.router.asked == [FRAIL, STEADY, FRAIL, STEADY]
    assert service.healthy(FRAIL)
    assert service.healthy(STEADY)


@pytest.mark.asyncio
async def test_target_answered_for_by_another_model_is_dropped_after_one_request(
    service: _Service,
) -> None:
    service.router.down = {FRAIL}

    summaries = await service.summarize_times(5)

    assert summaries == [f"summary by {STEADY}"] * 5
    assert service.router.asked == [FRAIL, STEADY, STEADY, STEADY, STEADY]
    assert not service.healthy(FRAIL)
    assert service.healthy(STEADY)


@pytest.mark.asyncio
@pytest.mark.parametrize("substitute", [STEADY, None], ids=["substituted", "http 502"])
async def test_failed_target_is_not_tried_again_while_a_working_target_is_free(
    service: _Service, substitute: str | None
) -> None:
    service.router.down = {FRAIL}
    service.router.substitute = substitute
    await service.summarize()
    service.router.asked.clear()

    for _ in range(3):
        await service.pass_time(3600)
        assert await service.summarize() == f"summary by {STEADY}"

    assert service.router.asked == [STEADY] * 3
    assert not service.healthy(FRAIL)
    assert service.checker.status()[0]["consecutive_failures"] == 1


@pytest.mark.asyncio
async def test_recovered_target_is_used_when_needed_and_then_shares_the_requests(
    service: _Service,
) -> None:
    service.router.down = {FRAIL}
    await service.summarize_times(3)

    service.router.down = set()
    await service.pass_time(COOLDOWN_SECONDS + 1)
    assert await service.summarize_while_steady_is_busy() == f"summary by {FRAIL}"
    assert service.healthy(FRAIL)

    service.router.asked.clear()
    await service.summarize_times(4)
    assert sorted(service.router.asked) == [FRAIL, FRAIL, STEADY, STEADY]


@pytest.mark.asyncio
async def test_target_still_answered_for_by_another_model_waits_longer_each_time(
    service: _Service,
) -> None:
    service.router.down = {FRAIL}
    await service.summarize()

    await service.pass_time(COOLDOWN_SECONDS + 1)
    assert await service.summarize_while_steady_is_busy() == f"summary by {STEADY}"
    assert service.router.asked[-1] == FRAIL

    await service.pass_time(COOLDOWN_SECONDS + 1)
    assert await service.summarize_while_steady_is_busy() == "local summary"

    await service.pass_time(COOLDOWN_SECONDS)
    assert await service.summarize_while_steady_is_busy() == f"summary by {STEADY}"
    assert service.router.asked[-1] == FRAIL


@pytest.mark.asyncio
async def test_every_target_down_is_asked_once_and_the_local_model_answers(
    service: _Service,
) -> None:
    service.router.down = {FRAIL, STEADY}

    assert await service.summarize_times(3) == ["local summary"] * 3
    assert service.router.asked == [FRAIL, STEADY]

    service.router.down = {FRAIL}
    await service.pass_time(COOLDOWN_SECONDS + 1)
    assert await service.summarize_times(2) == [f"summary by {STEADY}"] * 2
    assert service.healthy(STEADY)


@pytest.mark.asyncio
@pytest.mark.parametrize(
    ("declared", "served"),
    [
        ("provider-a/model-a:27b", "model-a:27b"),
        ("provider-a/model-a:27b", "provider-a/model-a:27b"),
        ("model-a:27b", "provider-a/model-a:27b"),
        ("provider-a/org/model-a", "org/model-a"),
        ("provider-a/model-a:latest", "model-a"),
        ("provider-a/model-a", "model-a:latest"),
        ("provider-a/Model-A:27B", " model-a:27b "),
    ],
)
async def test_other_spelling_of_the_declared_model_keeps_the_target(
    router: _Router, clock: SimpleNamespace, declared: str, served: str
) -> None:
    router.listed = [declared, STEADY]
    router.reply_model = {declared: {"model": served}}

    async with _serving(router, clock) as service:
        await service.summarize_times(4)

        assert router.asked == [declared, STEADY, declared, STEADY]
        assert service.healthy(declared)


@pytest.mark.asyncio
@pytest.mark.parametrize(
    ("declared", "served"),
    [
        ("provider-a/model-a:27b", "model-a:8b"),
        ("provider-a/model-a", "big-model-a"),
        ("provider-a/model-a", "model-a-mini"),
        ("provider-a/model-a:27b", "provider-c/model-a:27b"),
    ],
)
async def test_similar_name_of_another_model_drops_the_target(
    router: _Router, clock: SimpleNamespace, declared: str, served: str
) -> None:
    router.listed = [declared, STEADY]
    router.reply_model = {declared: {"model": served}}

    async with _serving(router, clock) as service:
        await service.summarize_times(4)

        assert router.asked == [declared, STEADY, STEADY, STEADY]
        assert not service.healthy(declared)


@pytest.mark.asyncio
@pytest.mark.parametrize(
    "reply_model",
    [{}, {"model": None}, {"model": ""}, {"model": "  "}, {"model": 7}],
    ids=["absent", "null", "empty", "blank", "not a string"],
)
async def test_reply_without_a_model_name_keeps_the_target(
    service: _Service, reply_model: dict[str, Any]
) -> None:
    service.router.reply_model = {FRAIL: reply_model}

    await service.summarize_times(4)

    assert service.router.asked == [FRAIL, STEADY, FRAIL, STEADY]
    assert service.healthy(FRAIL)


@pytest.mark.asyncio
async def test_drop_and_recovery_are_logged_and_a_listing_alone_is_not_recovery(
    service: _Service, caplog: pytest.LogCaptureFixture
) -> None:
    def logged(level: int, *words: str) -> list[str]:
        return [
            r.getMessage()
            for r in caplog.records
            if r.levelno == level and all(w in r.getMessage() for w in words)
        ]

    caplog.set_level(logging.INFO, logger="news_creator.gateway")
    service.router.down = {FRAIL}
    await service.summarize()

    assert len(logged(logging.WARNING, FRAIL, "model-b")) == 1
    assert len(logged(logging.WARNING, FRAIL, "excluded", "60s")) == 1

    await service.pass_time(COOLDOWN_SECONDS + 1)
    assert logged(logging.INFO, FRAIL, "recovered") == []

    service.router.down = set()
    await service.summarize_while_steady_is_busy()
    assert len(logged(logging.INFO, FRAIL, "recovered")) == 1
