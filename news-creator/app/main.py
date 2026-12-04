"""
News Creator Service - Refactored with Clean Architecture.

This is the main entry point that wires together all layers:
- Config: Environment-based configuration
- Domain: Models and business entities
- Port: Interfaces for external dependencies
- Gateway: Anti-Corruption Layer for external services
- Driver: HTTP clients for external APIs
- Usecase: Business logic orchestration
- Handler: REST API endpoints
"""

import asyncio
import contextlib
import logging
import os
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager

from fastapi import FastAPI, Response
from prometheus_client import CONTENT_TYPE_LATEST, generate_latest, make_asgi_app

from news_creator.config.config import NewsCreatorConfig
from news_creator.gateway.ollama_gateway import OllamaGateway
from news_creator.gateway.redis_cache_gateway import NullCacheGateway, RedisCacheGateway
from news_creator.handler import (
    create_expand_query_router,
    create_generate_router,
    create_health_router,
    create_recap_card_router,
    create_recap_summary_router,
    create_summarize_router,
    create_theme_page_router,
    create_translate_router,
)
from news_creator.handler.chat_handler import create_chat_router
from news_creator.handler.morning_letter_handler import create_morning_letter_router
from news_creator.handler.plan_query_handler import create_plan_query_router
from news_creator.handler.rerank_handler import create_rerank_router
from news_creator.otel import (
    get_otel_logging_handler,
    init_otel_provider,
    instrument_fastapi,
)
from news_creator.port.cache_port import CachePort
from news_creator.port.llm_provider_port import LLMProviderPort
from news_creator.services.event_loop_lag_probe import run_event_loop_lag_probe
from news_creator.services.model_warmup import ModelWarmupService
from news_creator.usecase.expand_query_usecase import ExpandQueryUsecase
from news_creator.usecase.morning_letter_usecase import MorningLetterUsecase
from news_creator.usecase.plan_query_usecase import PlanQueryUsecase
from news_creator.usecase.recap_card_usecase import RecapCardUsecase
from news_creator.usecase.recap_summary_usecase import RecapSummaryUsecase
from news_creator.usecase.rerank_usecase import RerankUsecase
from news_creator.usecase.summarize_usecase import SummarizeUsecase
from news_creator.usecase.theme_page_usecase import ThemePageUsecase
from news_creator.usecase.translate_usecase import TranslateUsecase
from news_creator.utils.context_logger import (
    BusinessContextFilter,
    BusinessContextJSONFormatter,
)

# Initialize OpenTelemetry first (before logging setup)
otel_shutdown = init_otel_provider()

# Configure logging with ADR 98 compliant business context
LOG_LEVEL = os.getenv("LOG_LEVEL", "INFO").upper()
log_level = getattr(logging, LOG_LEVEL, logging.INFO)

# Create root logger with business context support
root_logger = logging.getLogger()
root_logger.setLevel(log_level)

# Remove existing handlers to avoid duplicate logs
for handler in root_logger.handlers[:]:
    root_logger.removeHandler(handler)

# Create handler with ADR 98 compliant JSON formatter
handler = logging.StreamHandler()
handler.setLevel(log_level)
handler.setFormatter(BusinessContextJSONFormatter(datefmt="%Y-%m-%dT%H:%M:%S%z"))
handler.addFilter(BusinessContextFilter())
root_logger.addHandler(handler)

# Re-add OTel logging handler (it was removed when clearing handlers above)
otel_handler = get_otel_logging_handler()
if otel_handler is not None:
    root_logger.addHandler(otel_handler)

logger = logging.getLogger(__name__)


class DependencyContainer:
    """Dependency Injection Container for News Creator Service."""

    def __init__(self) -> None:
        """Initialize all dependencies with proper layering."""
        # The mTLS listener runs with lifespan="off", so /health/deep reads this flag.
        self._ready: bool = False

        # Config layer
        self.config = NewsCreatorConfig()

        # Gateway layer (ACL)
        self.ollama_gateway = OllamaGateway(self.config)

        # Distributed BE dispatch (optional, default OFF)
        self.llm_provider: LLMProviderPort
        if self.config.distributed_be_enabled:
            from news_creator.gateway.distributing_gateway import (  # noqa: PLC0415 - optional distributed-BE module imported only when enabled
                DistributingGateway,
            )
            from news_creator.gateway.remote_chat_driver import (  # noqa: PLC0415 - optional distributed-BE module imported only when enabled
                RemoteChatDriver,
            )
            from news_creator.gateway.remote_health_checker import (  # noqa: PLC0415 - optional distributed-BE module imported only when enabled
                RemoteHealthChecker,
            )

            remote_driver = RemoteChatDriver(
                timeout_seconds=self.config.distributed_be_timeout_seconds,
                reasoning_effort=self.config.distributed_be_reasoning_effort,
            )
            health_checker = RemoteHealthChecker(
                targets=self.config.distributed_be_targets,
                interval_seconds=self.config.distributed_be_health_interval_seconds,
                cooldown_seconds=self.config.distributed_be_cooldown_seconds,
                timeout_seconds=min(
                    self.config.distributed_be_health_interval_seconds,
                    self.config.distributed_be_timeout_seconds,
                ),
                unhealthy_threshold=self.config.distributed_be_unhealthy_threshold,
            )
            self.llm_provider = DistributingGateway(
                local_gateway=self.ollama_gateway,
                health_checker=health_checker,
                remote_driver=remote_driver,
                enabled=True,
            )
            logger.info(
                "distributed_be_enabled",
                extra={
                    "targets": [t.key for t in self.config.distributed_be_targets],
                    "reasoning_effort": self.config.distributed_be_reasoning_effort,
                },
            )
        else:
            self.llm_provider = self.ollama_gateway
            logger.info("distributed_be_disabled")

        # Service layer
        self.model_warmup_service = ModelWarmupService(
            self.config, self.ollama_gateway.driver
        )

        # Cache gateway (optional, config-gated). CACHE_ENABLED must produce
        # a real, observable wiring state -- never a silently-ignored value
        # (CLAUDE.md rule 8 / di-wiring.md).
        self.cache_gateway: CachePort
        if self.config.cache_enabled:
            self.cache_gateway = RedisCacheGateway(self.config)
        else:
            self.cache_gateway = NullCacheGateway()
            logger.info("cache_disabled")

        # Usecase layer
        # Only SummarizeUsecase receives DistributingGateway; structured-JSON
        # and interactive usecases always run against local ollama_gateway.
        self.summarize_usecase = SummarizeUsecase(
            config=self.config,
            llm_provider=self.llm_provider,
        )
        self.translate_usecase = TranslateUsecase(
            config=self.config,
            llm_provider=self.ollama_gateway,
            cache=self.cache_gateway,
        )
        self.recap_summary_usecase = RecapSummaryUsecase(
            config=self.config,
            llm_provider=self.ollama_gateway,
            cache=self.cache_gateway,
        )
        self.recap_card_usecase = RecapCardUsecase(
            config=self.config,
            llm_provider=self.ollama_gateway,
            cache=self.cache_gateway,
        )
        self.theme_page_usecase = ThemePageUsecase(
            config=self.config,
            llm_provider=self.ollama_gateway,
            cache=self.cache_gateway,
        )
        self.expand_query_usecase = ExpandQueryUsecase(
            config=self.config,
            llm_provider=self.ollama_gateway,
        )
        self.plan_query_usecase = PlanQueryUsecase(
            config=self.config,
            llm_provider=self.ollama_gateway,
        )
        # Rerank usecase (cross-encoder, no Ollama dependency)
        self.rerank_usecase = RerankUsecase()
        # Morning Letter usecase
        self.morning_letter_usecase = MorningLetterUsecase(
            config=self.config,
            llm_provider=self.ollama_gateway,
        )

    @property
    def ready(self) -> bool:
        """Whether initialize() has completed and cleanup() has not started."""
        return self._ready

    async def initialize(self) -> None:
        """Initialize all async resources."""
        await self.llm_provider.initialize()
        await self.cache_gateway.initialize()
        if self.config.cache_enabled:
            logger.info(
                "cache_enabled",
                extra={"cache_redis_url": self.config.cache_redis_url},
            )
        # Warm up models if enabled
        await self.model_warmup_service.warmup_models()
        await self.rerank_usecase.warmup()
        self._ready = True
        logger.info("All dependencies initialized")

    async def cleanup(self) -> None:
        """Cleanup all async resources."""
        self._ready = False
        await self.llm_provider.cleanup()
        await self.cache_gateway.cleanup()
        logger.info("All dependencies cleaned up")


# Global dependency container
container = DependencyContainer()


@asynccontextmanager
async def lifespan(app: FastAPI) -> AsyncIterator[None]:
    """Application lifespan management."""
    await container.initialize()
    lag_probe_task = asyncio.create_task(
        run_event_loop_lag_probe(
            warn_threshold_ms=container.config.event_loop_lag_warn_ms
        )
    )
    try:
        yield
    finally:
        lag_probe_task.cancel()
        with contextlib.suppress(asyncio.CancelledError):
            await lag_probe_task
        await container.cleanup()
        # Shutdown OTel providers
        otel_shutdown()


# Create FastAPI application
app = FastAPI(
    title="News Creator Service",
    version="2.0.0",
    description="LLM-based content generation service with Clean Architecture",
    lifespan=lifespan,
)

# Instrument FastAPI with OpenTelemetry
instrument_fastapi(app)

# peer-identity capture for mTLS audit (ADR-000737).
from news_creator.infra.peer_identity import (  # noqa: E402
    PeerIdentityMiddleware,
    allowed_peers_from_env,
    strict_from_env,
)

app.add_middleware(
    PeerIdentityMiddleware,
    allowed=allowed_peers_from_env(),
    strict=strict_from_env(),
)


# Prometheus scrape endpoint — serves OTel instruments registered via
# PrometheusMetricReader along with any native prometheus_client metrics.
@app.get("/metrics", include_in_schema=False)
async def metrics_endpoint() -> Response:
    """Serve Prometheus metrics directly at /metrics without 307 redirect."""
    return Response(content=generate_latest(), media_type=CONTENT_TYPE_LATEST)


app.mount("/metrics", make_asgi_app())

# Register routers with dependency injection
app.include_router(
    create_summarize_router(container.summarize_usecase), tags=["summarization"]
)
app.include_router(
    create_translate_router(container.translate_usecase), tags=["translation"]
)
app.include_router(create_generate_router(container.llm_provider), tags=["generation"])
app.include_router(
    create_recap_summary_router(container.recap_summary_usecase), tags=["recap-summary"]
)
app.include_router(
    create_recap_card_router(container.recap_card_usecase), tags=["recap-cards"]
)
app.include_router(
    create_theme_page_router(container.theme_page_usecase), tags=["theme-pages"]
)
app.include_router(
    create_expand_query_router(container.expand_query_usecase), tags=["query-expansion"]
)
app.include_router(
    create_plan_query_router(container.plan_query_usecase), tags=["query-planning"]
)
app.include_router(create_rerank_router(container.rerank_usecase), tags=["reranking"])
app.include_router(
    create_chat_router(container.ollama_gateway, container.config), tags=["chat-proxy"]
)
app.include_router(
    create_health_router(container.llm_provider, is_ready=lambda: container.ready),
    tags=["health"],
)
app.include_router(
    create_morning_letter_router(container.morning_letter_usecase),
    tags=["morning-letter"],
)


if __name__ == "__main__":
    import uvicorn

    uvicorn.run(app, host="0.0.0.0", port=8001)  # nosec B104  # noqa: S104 - container service intentionally binds all interfaces
