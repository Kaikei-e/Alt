"""Tests for main dependency wiring."""

from __future__ import annotations

import asyncio
import sys
from http import HTTPStatus
from pathlib import Path
from types import ModuleType, SimpleNamespace
from typing import TYPE_CHECKING
from unittest.mock import AsyncMock, MagicMock

import httpx
import pytest
from fastapi.testclient import TestClient

from news_creator import otel as otel_module
from news_creator.config.distributed_be_config import RemoteTarget
from news_creator.gateway.distributing_gateway import DistributingGateway
from news_creator.gateway.redis_cache_gateway import NullCacheGateway, RedisCacheGateway
from news_creator.gateway.remote_chat_driver import RemoteChatDriver
from news_creator.gateway.remote_health_checker import RemoteHealthChecker

if TYPE_CHECKING:
    from main import DependencyContainer


class _DummyGateway:
    def __init__(self, config: object) -> None:
        self.config = config
        self.driver = object()
        self.initialize_count = 0
        self.cleanup_count = 0

    async def initialize(self) -> None:
        self.initialize_count += 1

    async def cleanup(self) -> None:
        self.cleanup_count += 1


class _DummyWarmupService:
    def __init__(self, config: object, driver: object) -> None:
        self.config = config
        self.driver = driver

    async def warmup_models(self) -> None:
        return None


class _DummySummarizeUsecase:
    def __init__(self, config: object, llm_provider: object) -> None:
        self.config = config
        self.llm_provider = llm_provider


class _DummyRecapUsecase:
    def __init__(
        self, config: object, llm_provider: object, cache: object = None
    ) -> None:
        self.config = config
        self.llm_provider = llm_provider
        self.cache = cache


class _DummyRecapCardUsecase:
    def __init__(
        self, config: object, llm_provider: object, cache: object = None
    ) -> None:
        self.config = config
        self.llm_provider = llm_provider
        self.cache = cache


class _DummyThemePageUsecase:
    def __init__(
        self, config: object, llm_provider: object, cache: object = None
    ) -> None:
        self.config = config
        self.llm_provider = llm_provider
        self.cache = cache


class _DummyExpandUsecase:
    def __init__(self, config: object, llm_provider: object) -> None:
        self.config = config
        self.llm_provider = llm_provider


class _DummyPlanQueryUsecase:
    def __init__(self, config: object, llm_provider: object) -> None:
        self.config = config
        self.llm_provider = llm_provider


class _DummyMorningLetterUsecase:
    def __init__(self, config: object, llm_provider: object) -> None:
        self.config = config
        self.llm_provider = llm_provider


class _DummyRerankUsecase:
    def __init__(self) -> None:
        pass

    async def warmup(self) -> None:
        return None


class _DummyDistributedGateway:
    def __init__(
        self,
        local_gateway: _DummyGateway,
        health_checker: _DummyRemoteHealthChecker,
        remote_driver: _DummyRemoteChatDriver,
        enabled: bool = True,
    ) -> None:
        self.local_gateway = local_gateway
        self.health_checker = health_checker
        self.remote_driver = remote_driver
        self.enabled = enabled

    async def initialize(self) -> None:
        await self.local_gateway.initialize()
        if self.enabled:
            await self.remote_driver.initialize()
            await self.health_checker.start()

    async def cleanup(self) -> None:
        await self.local_gateway.cleanup()
        if self.enabled:
            await self.health_checker.stop()
            await self.remote_driver.cleanup()


class _DummyRemoteChatDriver:
    def __init__(
        self, timeout_seconds: int, reasoning_effort: str | None = None
    ) -> None:
        self.timeout_seconds = timeout_seconds
        self.reasoning_effort = reasoning_effort
        self.initialize_count = 0
        self.cleanup_count = 0

    async def initialize(self) -> None:
        self.initialize_count += 1

    async def cleanup(self) -> None:
        self.cleanup_count += 1


class _DummyRemoteHealthChecker:
    def __init__(
        self,
        targets: list[RemoteTarget],
        interval_seconds: int = 30,
        cooldown_seconds: int = 60,
        timeout_seconds: int = 10,
        unhealthy_threshold: int = 2,
    ) -> None:
        self.targets = targets
        self.interval_seconds = interval_seconds
        self.cooldown_seconds = cooldown_seconds
        self.timeout_seconds = timeout_seconds
        self.unhealthy_threshold = unhealthy_threshold
        self.start_count = 0
        self.stop_count = 0

    async def start(self) -> None:
        self.start_count += 1

    async def stop(self) -> None:
        self.stop_count += 1


@pytest.fixture(autouse=True)
def _setup_main_wiring_env(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    """Isolate telemetry and ensure Redis authentication fail-fast contract is satisfied."""
    secret_file = tmp_path / "redis_secret.txt"
    secret_file.write_text("test-wiring-redis-password")
    monkeypatch.setenv("REDIS_PASSWORD_FILE", str(secret_file))
    monkeypatch.setenv("OTEL_ENABLED", "false")
    import main  # noqa: F401, PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED


class _DummyCacheConfig(SimpleNamespace):
    """Minimal config for cache-wiring tests (no distributed BE noise)."""

    def __init__(
        self,
        cache_enabled: bool,
        cache_redis_password: str | None = "test-wiring-redis-password",  # noqa: S107 - test fixture default password
    ) -> None:
        super().__init__(
            distributed_be_enabled=False,
            distributed_be_targets=[],
            distributed_be_reasoning_effort=None,
            cache_enabled=cache_enabled,
            cache_redis_url="redis://cache-test:6379/0",
            cache_redis_password=cache_redis_password,
            cache_ttl_seconds=3600,
        )


class _SpyCacheGateway:
    """Records lifecycle calls without touching a real Redis connection."""

    def __init__(self, config: object = None) -> None:
        self.config = config
        self.initialized = False
        self.cleaned_up = False

    async def initialize(self) -> None:
        self.initialized = True

    async def cleanup(self) -> None:
        self.cleaned_up = True

    async def get(self, key: str) -> None:
        return None

    async def set(self, key: str, value: str, ttl_seconds: int | None = None) -> bool:
        return True

    async def delete(self, key: str) -> bool:
        return False


def test_dependency_container_routes_only_summarize_usecase_through_distributing_gateway(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """When enabled, only SummarizeUsecase receives DistributingGateway; all other usecases receive local ollama_gateway."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    targets = [
        RemoteTarget(
            base_url="http://router.example:8080",
            model="provider-a/model-a:latest",
            num_ctx=32768,
        )
    ]

    expected_interval_seconds = 15
    expected_timeout_seconds = 120
    expected_cooldown_seconds = 45

    class _EnabledConfig(SimpleNamespace):
        def __init__(self) -> None:
            super().__init__(
                distributed_be_enabled=True,
                distributed_be_targets=targets,
                distributed_be_reasoning_effort="low",
                distributed_be_health_interval_seconds=expected_interval_seconds,
                distributed_be_timeout_seconds=expected_timeout_seconds,
                distributed_be_cooldown_seconds=expected_cooldown_seconds,
                distributed_be_unhealthy_threshold=2,
                cache_enabled=False,
                cache_redis_url="redis://localhost:6379/0",
                cache_redis_password=None,
                cache_ttl_seconds=3600,
            )

    monkeypatch.setattr(main_module, "NewsCreatorConfig", _EnabledConfig)
    monkeypatch.setattr(main_module, "OllamaGateway", _DummyGateway)
    monkeypatch.setattr(main_module, "ModelWarmupService", _DummyWarmupService)
    monkeypatch.setattr(main_module, "SummarizeUsecase", _DummySummarizeUsecase)
    monkeypatch.setattr(main_module, "RecapSummaryUsecase", _DummyRecapUsecase)
    monkeypatch.setattr(main_module, "RecapCardUsecase", _DummyRecapCardUsecase)
    monkeypatch.setattr(main_module, "ThemePageUsecase", _DummyThemePageUsecase)
    monkeypatch.setattr(main_module, "ExpandQueryUsecase", _DummyExpandUsecase)
    monkeypatch.setattr(main_module, "PlanQueryUsecase", _DummyPlanQueryUsecase)
    monkeypatch.setattr(main_module, "MorningLetterUsecase", _DummyMorningLetterUsecase)
    monkeypatch.setattr(main_module, "RerankUsecase", _DummyRerankUsecase)

    distributing_mod = ModuleType("news_creator.gateway.distributing_gateway")
    distributing_mod.DistributingGateway = _DummyDistributedGateway
    remote_chat_mod = ModuleType("news_creator.gateway.remote_chat_driver")
    remote_chat_mod.RemoteChatDriver = _DummyRemoteChatDriver
    remote_health_mod = ModuleType("news_creator.gateway.remote_health_checker")
    remote_health_mod.RemoteHealthChecker = _DummyRemoteHealthChecker
    monkeypatch.setitem(
        sys.modules, "news_creator.gateway.distributing_gateway", distributing_mod
    )
    monkeypatch.setitem(
        sys.modules, "news_creator.gateway.remote_chat_driver", remote_chat_mod
    )
    monkeypatch.setitem(
        sys.modules, "news_creator.gateway.remote_health_checker", remote_health_mod
    )

    with caplog.at_level("INFO"):
        container = main_module.DependencyContainer()

    dist_gw = container.summarize_usecase.llm_provider
    assert isinstance(dist_gw, _DummyDistributedGateway)
    assert dist_gw.local_gateway is container.ollama_gateway
    assert dist_gw.remote_driver.timeout_seconds == expected_timeout_seconds
    assert dist_gw.remote_driver.reasoning_effort == "low"
    assert dist_gw.health_checker.targets == targets
    assert dist_gw.health_checker.interval_seconds == expected_interval_seconds
    assert dist_gw.health_checker.cooldown_seconds == expected_cooldown_seconds
    assert dist_gw.health_checker.timeout_seconds == expected_interval_seconds

    # All other LLM usecases must receive self.ollama_gateway directly
    assert container.recap_summary_usecase.llm_provider is container.ollama_gateway
    assert container.recap_card_usecase.llm_provider is container.ollama_gateway
    assert container.theme_page_usecase.llm_provider is container.ollama_gateway
    assert container.expand_query_usecase.llm_provider is container.ollama_gateway
    assert container.plan_query_usecase.llm_provider is container.ollama_gateway
    assert container.morning_letter_usecase.llm_provider is container.ollama_gateway

    enabled_logs = [
        r for r in caplog.records if "distributed_be_enabled" in r.getMessage()
    ]
    disabled_logs = [
        r for r in caplog.records if "distributed_be_disabled" in r.getMessage()
    ]
    assert len(enabled_logs) == 1
    assert len(disabled_logs) == 0


def test_dependency_container_logs_distributed_be_disabled_when_off(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """When disabled, startup logs distributed_be_disabled and wires ollama_gateway everywhere."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    monkeypatch.setattr(
        main_module,
        "NewsCreatorConfig",
        lambda: _DummyCacheConfig(cache_enabled=False),
    )
    monkeypatch.setattr(main_module, "OllamaGateway", _DummyGateway)
    monkeypatch.setattr(main_module, "ModelWarmupService", _DummyWarmupService)

    with caplog.at_level("INFO"):
        container = main_module.DependencyContainer()

    assert container.summarize_usecase.llm_provider is container.ollama_gateway
    assert container.recap_summary_usecase.llm_provider is container.ollama_gateway
    assert container.recap_card_usecase.llm_provider is container.ollama_gateway
    assert container.theme_page_usecase.llm_provider is container.ollama_gateway
    assert container.expand_query_usecase.llm_provider is container.ollama_gateway
    assert container.plan_query_usecase.llm_provider is container.ollama_gateway
    assert container.morning_letter_usecase.llm_provider is container.ollama_gateway

    enabled_logs = [
        r for r in caplog.records if "distributed_be_enabled" in r.getMessage()
    ]
    disabled_logs = [
        r for r in caplog.records if "distributed_be_disabled" in r.getMessage()
    ]
    assert len(enabled_logs) == 0
    assert len(disabled_logs) == 1


@pytest.mark.asyncio
async def test_dependency_container_initializes_and_cleans_up_local_gateway_exactly_once(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """When distributed BE is enabled, local ollama_gateway is initialized and cleaned up exactly once."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    targets = [
        RemoteTarget(
            base_url="http://router.example:8080",
            model="provider-a/model-a:latest",
            num_ctx=32768,
        )
    ]

    class _EnabledConfig(SimpleNamespace):
        def __init__(self) -> None:
            super().__init__(
                distributed_be_enabled=True,
                distributed_be_targets=targets,
                distributed_be_reasoning_effort=None,
                distributed_be_health_interval_seconds=30,
                distributed_be_timeout_seconds=120,
                distributed_be_cooldown_seconds=60,
                distributed_be_unhealthy_threshold=2,
                cache_enabled=False,
                cache_redis_url="redis://localhost:6379/0",
                cache_redis_password=None,
                cache_ttl_seconds=3600,
            )

    monkeypatch.setattr(main_module, "NewsCreatorConfig", _EnabledConfig)
    monkeypatch.setattr(main_module, "OllamaGateway", _DummyGateway)
    monkeypatch.setattr(main_module, "ModelWarmupService", _DummyWarmupService)
    monkeypatch.setattr(main_module, "RerankUsecase", _DummyRerankUsecase)

    distributing_mod = ModuleType("news_creator.gateway.distributing_gateway")
    distributing_mod.DistributingGateway = _DummyDistributedGateway
    remote_chat_mod = ModuleType("news_creator.gateway.remote_chat_driver")
    remote_chat_mod.RemoteChatDriver = _DummyRemoteChatDriver
    remote_health_mod = ModuleType("news_creator.gateway.remote_health_checker")
    remote_health_mod.RemoteHealthChecker = _DummyRemoteHealthChecker
    monkeypatch.setitem(
        sys.modules, "news_creator.gateway.distributing_gateway", distributing_mod
    )
    monkeypatch.setitem(
        sys.modules, "news_creator.gateway.remote_chat_driver", remote_chat_mod
    )
    monkeypatch.setitem(
        sys.modules, "news_creator.gateway.remote_health_checker", remote_health_mod
    )

    container = main_module.DependencyContainer()
    await container.initialize()
    assert container.ollama_gateway.initialize_count == 1

    await container.cleanup()
    assert container.ollama_gateway.cleanup_count == 1


@pytest.mark.asyncio
async def test_dependency_container_real_distributing_gateway_lifecycle_initializes_and_cleans_up_local_once(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """T1: With DISTRIBUTED_BE_ENABLED=true and the real DistributingGateway, local gateway initialize/cleanup each run once."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    monkeypatch.setenv("DISTRIBUTED_BE_ENABLED", "true")
    monkeypatch.setenv(
        "DISTRIBUTED_BE_TARGETS",
        "http://router.example:8080|provider-a/model-a:latest|32768",
    )
    monkeypatch.setenv("INFERENCE_AUTH", "disabled")
    monkeypatch.setenv("CACHE_ENABLED", "false")

    monkeypatch.setattr(main_module, "OllamaGateway", _DummyGateway)
    monkeypatch.setattr(main_module, "ModelWarmupService", _DummyWarmupService)
    monkeypatch.setattr(main_module, "RerankUsecase", _DummyRerankUsecase)

    def _fake_session(*_args: object, **_kwargs: object) -> MagicMock:
        sess = MagicMock()
        sess.closed = False
        sess.headers = {}
        sess.close = AsyncMock()
        return sess

    monkeypatch.setattr(
        "news_creator.gateway.remote_chat_driver.aiohttp.ClientSession",
        _fake_session,
    )
    monkeypatch.setattr(
        "news_creator.gateway.remote_health_checker.aiohttp.ClientSession",
        _fake_session,
    )
    monkeypatch.setattr(
        RemoteHealthChecker,
        "_check_all",
        AsyncMock(),
    )

    container = main_module.DependencyContainer()
    assert isinstance(container.llm_provider, DistributingGateway)
    assert isinstance(container.llm_provider._remote_driver, RemoteChatDriver)
    assert isinstance(container.llm_provider._health_checker, RemoteHealthChecker)

    await container.initialize()
    assert container.ollama_gateway.initialize_count == 1

    await container.cleanup()
    assert container.ollama_gateway.cleanup_count == 1


def test_dependency_container_fails_fast_when_distributed_be_enabled_with_empty_targets(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """DISTRIBUTED_BE_ENABLED=true with empty DISTRIBUTED_BE_TARGETS fails container construction."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    monkeypatch.setenv("DISTRIBUTED_BE_ENABLED", "true")
    monkeypatch.setenv("DISTRIBUTED_BE_TARGETS", "")

    with pytest.raises(ValueError, match="DISTRIBUTED_BE_TARGETS"):
        main_module.DependencyContainer()


def _build_cache_wiring_container(
    monkeypatch: pytest.MonkeyPatch, cache_enabled: bool
) -> DependencyContainer:
    """Build a DependencyContainer with only the heavy Ollama-side classes
    stubbed out, keeping the real RecapSummaryUsecase / cache gateway classes
    so the actual wiring in main.py is exercised (not re-implemented in the
    test double)."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    monkeypatch.setattr(
        main_module, "NewsCreatorConfig", lambda: _DummyCacheConfig(cache_enabled)
    )
    monkeypatch.setattr(main_module, "OllamaGateway", _DummyGateway)
    monkeypatch.setattr(main_module, "ModelWarmupService", _DummyWarmupService)

    return main_module.DependencyContainer()


def test_dependency_container_wires_real_cache_when_cache_enabled_true(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """CACHE_ENABLED=true must produce a real RedisCacheGateway wired into
    RecapSummaryUsecase -- not a silently-ignored config value (CLAUDE.md
    rule 8 / di-wiring.md), and must not log cache_enabled before connecting."""
    with caplog.at_level("INFO"):
        container = _build_cache_wiring_container(monkeypatch, cache_enabled=True)

    assert isinstance(container.cache_gateway, RedisCacheGateway)
    assert container.recap_summary_usecase.cache is container.cache_gateway
    assert container.recap_card_usecase.cache is container.cache_gateway
    assert container.theme_page_usecase.cache is container.cache_gateway
    assert not any("cache_enabled" in record.message for record in caplog.records)


def test_dependency_container_wires_null_cache_when_cache_enabled_false(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """CACHE_ENABLED=false must wire an explicit NullCacheGateway (not bare
    None) so 'disabled' is a loud, explicit state rather than an absence."""
    with caplog.at_level("INFO"):
        container = _build_cache_wiring_container(monkeypatch, cache_enabled=False)

    assert isinstance(container.cache_gateway, NullCacheGateway)
    assert container.recap_summary_usecase.cache is container.cache_gateway
    assert container.recap_card_usecase.cache is container.cache_gateway
    assert container.theme_page_usecase.cache is container.cache_gateway
    assert any("cache_disabled" in record.message for record in caplog.records)


@pytest.mark.asyncio
async def test_dependency_container_initialize_and_cleanup_manage_cache_lifecycle(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """initialize()/cleanup() must drive the cache gateway's own lifecycle,
    and log cache_enabled only after initialize() succeeds."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    monkeypatch.setattr(
        main_module, "NewsCreatorConfig", lambda: _DummyCacheConfig(cache_enabled=True)
    )
    monkeypatch.setattr(main_module, "OllamaGateway", _DummyGateway)
    monkeypatch.setattr(main_module, "ModelWarmupService", _DummyWarmupService)
    monkeypatch.setattr(main_module, "RerankUsecase", _DummyRerankUsecase)
    monkeypatch.setattr(main_module, "RedisCacheGateway", _SpyCacheGateway)

    with caplog.at_level("INFO"):
        container = main_module.DependencyContainer()
        assert not any("cache_enabled" in record.message for record in caplog.records)

        spy_cache = container.cache_gateway
        assert isinstance(spy_cache, _SpyCacheGateway)

        await container.initialize()
        assert spy_cache.initialized is True
        assert any("cache_enabled" in record.message for record in caplog.records)

    await container.cleanup()
    assert spy_cache.cleaned_up is True


@pytest.mark.asyncio
async def test_dependency_container_does_not_log_cache_enabled_when_connect_fails(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """When cache_gateway.initialize() fails, container.initialize() must raise
    and never emit cache_enabled."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    class _FailingCacheGateway(_SpyCacheGateway):
        async def initialize(self) -> None:
            msg = "Connection refused"
            raise ConnectionError(msg)

    monkeypatch.setattr(
        main_module, "NewsCreatorConfig", lambda: _DummyCacheConfig(cache_enabled=True)
    )
    monkeypatch.setattr(main_module, "OllamaGateway", _DummyGateway)
    monkeypatch.setattr(main_module, "ModelWarmupService", _DummyWarmupService)
    monkeypatch.setattr(main_module, "RerankUsecase", _DummyRerankUsecase)
    monkeypatch.setattr(main_module, "RedisCacheGateway", _FailingCacheGateway)

    with caplog.at_level("INFO"):
        container = main_module.DependencyContainer()
        with pytest.raises(ConnectionError, match="Connection refused"):
            await container.initialize()

    assert not any("cache_enabled" in record.message for record in caplog.records)


@pytest.mark.asyncio
async def test_lifespan_starts_and_cancels_event_loop_lag_probe(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """lifespan() must start the event-loop-lag probe as a background task
    at startup and cancel it cleanly at shutdown -- not leave it dangling,
    and not simply forget to start it."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    expected_lag_warn_ms = 500

    class _DummyContainer:
        def __init__(self) -> None:
            self.config = SimpleNamespace(event_loop_lag_warn_ms=expected_lag_warn_ms)

        async def initialize(self) -> None:
            return None

        async def cleanup(self) -> None:
            return None

    monkeypatch.setattr(main_module, "container", _DummyContainer())
    monkeypatch.setattr(main_module, "otel_shutdown", lambda: None)

    probe_started = asyncio.Event()
    probe_cancelled = asyncio.Event()
    received_threshold: float | None = None

    async def fake_probe(*, warn_threshold_ms: float) -> None:
        nonlocal received_threshold
        received_threshold = warn_threshold_ms
        probe_started.set()
        try:
            await asyncio.sleep(100)
        except asyncio.CancelledError:
            probe_cancelled.set()
            raise

    monkeypatch.setattr(main_module, "run_event_loop_lag_probe", fake_probe)

    async with main_module.lifespan(main_module.app):
        await asyncio.wait_for(probe_started.wait(), timeout=1.0)

    assert received_threshold == expected_lag_warn_ms
    assert probe_cancelled.is_set(), (
        "lifespan must cancel the lag probe task on shutdown, not leave it dangling"
    )


def test_dependency_container_fails_fast_when_redis_auth_unconfigured(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """DependencyContainer startup must fail fast if Redis auth is unconfigured."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    monkeypatch.delenv("REDIS_PASSWORD_FILE", raising=False)
    monkeypatch.delenv("REDIS_AUTH", raising=False)

    with pytest.raises(RuntimeError, match="redis authentication requires"):
        main_module.DependencyContainer()


def test_dependency_container_fails_fast_when_inference_auth_unconfigured(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """Startup must fail when the generation-proxy bearer is neither set nor disabled."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    monkeypatch.delenv("INFERENCE_SERVICE_TOKEN_FILE", raising=False)
    monkeypatch.delenv("INFERENCE_AUTH", raising=False)

    with pytest.raises(ValueError, match="INFERENCE_SERVICE_TOKEN_FILE"):
        main_module.DependencyContainer()


@pytest.mark.asyncio
async def test_dependency_container_drivers_send_resolved_inference_token(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """The container's real Ollama drivers carry the bearer read from the token file."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    token_file = tmp_path / "inference.token"
    token_file.write_text("container-wired-token\n", encoding="utf-8")
    monkeypatch.setenv("INFERENCE_SERVICE_TOKEN_FILE", str(token_file))
    monkeypatch.delenv("INFERENCE_AUTH", raising=False)

    container = main_module.DependencyContainer()
    gateway = container.ollama_gateway
    monkeypatch.setattr(
        gateway.driver, "verify_upstream_kind", AsyncMock(), raising=False
    )
    await gateway.initialize()
    try:
        expected = "Bearer container-wired-token"
        assert gateway.driver.session.headers["Authorization"] == expected
        assert gateway.stream_driver.session.headers["Authorization"] == expected
    finally:
        await gateway.cleanup()


def test_dependency_container_wires_resolved_redis_password(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """DependencyContainer must pass resolved Redis password to CachePort when CACHE_ENABLED=true."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    secret_file = tmp_path / "secret.txt"
    secret_file.write_text("custom-auth-password")
    monkeypatch.setenv("REDIS_PASSWORD_FILE", str(secret_file))
    monkeypatch.setenv("CACHE_ENABLED", "true")
    monkeypatch.delenv("REDIS_AUTH", raising=False)

    monkeypatch.setattr(main_module, "OllamaGateway", _DummyGateway)
    monkeypatch.setattr(main_module, "ModelWarmupService", _DummyWarmupService)

    container = main_module.DependencyContainer()

    assert container.config.cache_redis_password == "custom-auth-password"  # noqa: S105 - test fixture password
    assert isinstance(container.cache_gateway, RedisCacheGateway)
    assert container.cache_gateway.config.cache_redis_password == "custom-auth-password"  # noqa: S105 - test fixture password


def test_dependency_container_accepts_explicit_redis_auth_disabled(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """DependencyContainer allows startup with None password when REDIS_AUTH=disabled."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    monkeypatch.delenv("REDIS_PASSWORD_FILE", raising=False)
    monkeypatch.setenv("REDIS_AUTH", "disabled")
    monkeypatch.setenv("CACHE_ENABLED", "false")

    monkeypatch.setattr(main_module, "OllamaGateway", _DummyGateway)
    monkeypatch.setattr(main_module, "ModelWarmupService", _DummyWarmupService)

    container = main_module.DependencyContainer()

    assert container.config.cache_redis_password is None
    assert isinstance(container.cache_gateway, NullCacheGateway)


def test_metrics_endpoint_returns_200_without_redirect() -> None:
    """GET /metrics (without trailing slash) must return 200 directly without a 307 redirect."""
    import main as main_module  # noqa: PLC0415 - import after env fixture sets REDIS_PASSWORD_FILE/OTEL_ENABLED

    client = TestClient(main_module.app)
    response = client.get("/metrics", follow_redirects=False)

    assert response.status_code == HTTPStatus.OK
    assert "text/plain" in response.headers.get("content-type", "")


def test_instrument_fastapi_excludes_health_metrics_and_asgi_send_receive_spans(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """instrument_fastapi must exclude health/metrics/api/tags URLs and ASGI receive/send spans."""
    monkeypatch.setenv("OTEL_ENABLED", "true")
    mock_instrument = MagicMock()
    monkeypatch.setattr(
        otel_module.FastAPIInstrumentor, "instrument_app", mock_instrument
    )

    dummy_app = object()
    otel_module.instrument_fastapi(dummy_app)

    mock_instrument.assert_called_once_with(
        dummy_app,
        excluded_urls="health,metrics,api/tags",
        exclude_spans=["receive", "send"],
    )


@pytest.mark.asyncio
async def test_dependency_container_readiness_flag_set_only_after_rerank_warmup_completes(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """container.ready stays False until rerank_usecase.warmup() finishes and resets on cleanup."""
    main_module = sys.modules["main"]

    warmup_started = asyncio.Event()
    release_warmup = asyncio.Event()

    class _BlockingRerankUsecase:
        async def warmup(self) -> None:
            warmup_started.set()
            await release_warmup.wait()

    monkeypatch.setattr(
        main_module,
        "NewsCreatorConfig",
        lambda: _DummyCacheConfig(cache_enabled=False),
    )
    monkeypatch.setattr(main_module, "OllamaGateway", _DummyGateway)
    monkeypatch.setattr(main_module, "ModelWarmupService", _DummyWarmupService)
    monkeypatch.setattr(main_module, "RerankUsecase", _BlockingRerankUsecase)

    container = main_module.DependencyContainer()
    assert container.ready is False

    init_task = asyncio.create_task(container.initialize())
    await asyncio.wait_for(warmup_started.wait(), timeout=1.0)
    assert container.ready is False

    release_warmup.set()
    await asyncio.wait_for(init_task, timeout=1.0)
    assert container.ready is True

    await container.cleanup()
    assert container.ready is False


@pytest.mark.asyncio
async def test_dependency_container_stays_not_ready_when_initialize_fails(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """If initialize() raises, container.ready remains False."""
    main_module = sys.modules["main"]

    class _FailingCacheGateway(_SpyCacheGateway):
        async def initialize(self) -> None:
            msg = "Connection refused"
            raise ConnectionError(msg)

    monkeypatch.setattr(
        main_module,
        "NewsCreatorConfig",
        lambda: _DummyCacheConfig(cache_enabled=True),
    )
    monkeypatch.setattr(main_module, "OllamaGateway", _DummyGateway)
    monkeypatch.setattr(main_module, "ModelWarmupService", _DummyWarmupService)
    monkeypatch.setattr(main_module, "RerankUsecase", _DummyRerankUsecase)
    monkeypatch.setattr(main_module, "RedisCacheGateway", _FailingCacheGateway)

    container = main_module.DependencyContainer()
    assert container.ready is False
    with pytest.raises(ConnectionError, match="Connection refused"):
        await container.initialize()
    assert container.ready is False


@pytest.mark.asyncio
async def test_app_health_deep_returns_503_not_ready_until_lifespan_initialize_finishes(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """main.app (shared by mTLS lifespan='off') serves 503 not_ready until lifespan finishes."""
    main_module = sys.modules["main"]

    warmup_started = asyncio.Event()
    release_warmup = asyncio.Event()

    async def _blocking_warmup() -> None:
        warmup_started.set()
        await release_warmup.wait()

    monkeypatch.setattr(main_module.container, "_ready", False, raising=False)
    monkeypatch.setattr(
        main_module.container.llm_provider, "initialize", AsyncMock(), raising=False
    )
    monkeypatch.setattr(
        main_module.container.llm_provider, "cleanup", AsyncMock(), raising=False
    )
    monkeypatch.setattr(
        main_module.container.llm_provider,
        "list_models",
        AsyncMock(return_value=[{"name": "gemma4-e4b-12k"}]),
        raising=False,
    )
    monkeypatch.setattr(
        main_module.container.cache_gateway, "initialize", AsyncMock(), raising=False
    )
    monkeypatch.setattr(
        main_module.container.cache_gateway, "cleanup", AsyncMock(), raising=False
    )
    monkeypatch.setattr(
        main_module.container.model_warmup_service,
        "warmup_models",
        AsyncMock(),
        raising=False,
    )
    monkeypatch.setattr(
        main_module.container.rerank_usecase, "warmup", _blocking_warmup, raising=False
    )
    monkeypatch.setattr(main_module, "otel_shutdown", lambda: None)

    async def _noop_lag_probe(*, warn_threshold_ms: float) -> None:
        del warn_threshold_ms
        await asyncio.Event().wait()

    monkeypatch.setattr(main_module, "run_event_loop_lag_probe", _noop_lag_probe)

    transport = httpx.ASGITransport(app=main_module.app)
    async with httpx.AsyncClient(transport=transport, base_url="http://test") as client:
        # Before lifespan runs (mTLS server with lifespan="off" serving concurrently)
        before_resp = await client.get("/health/deep")
        assert before_resp.status_code == HTTPStatus.SERVICE_UNAVAILABLE
        assert before_resp.json()["checks"][0]["reason"] == "not_ready"

        # Start plaintext lifespan; while rerank warmup is in progress, still 503 not_ready
        lifespan_cm = main_module.lifespan(main_module.app)
        enter_task = asyncio.create_task(lifespan_cm.__aenter__())
        await asyncio.wait_for(warmup_started.wait(), timeout=1.0)

        during_resp = await client.get("/health/deep")
        assert during_resp.status_code == HTTPStatus.SERVICE_UNAVAILABLE
        assert during_resp.json()["checks"][0]["reason"] == "not_ready"

        # Complete warmup -> initialize finishes -> /health/deep returns 200 pass
        release_warmup.set()
        await asyncio.wait_for(enter_task, timeout=1.0)
        try:
            ready_resp = await client.get("/health/deep")
            assert ready_resp.status_code == HTTPStatus.OK
            assert ready_resp.json()["status"] == "pass"
        finally:
            await lifespan_cm.__aexit__(None, None, None)
