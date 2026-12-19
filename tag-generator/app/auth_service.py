"""
Authentication service integration for tag-generator.
Implements user-specific tag generation with tenant isolation.
Also runs background tag generation service for batch processing.
"""

import asyncio
import inspect
import os
import threading
from collections.abc import AsyncIterator, Callable
from contextlib import asynccontextmanager
from dataclasses import dataclass
from functools import wraps
from types import TracebackType
from typing import Any, Never, Protocol, cast

import structlog
from fastapi import FastAPI, HTTPException, Request
from pydantic import BaseModel, Field

from tag_generator.infra.inbound_tls import resolve_inbound_tls_bind, start_inbound_tls_listener
from tag_generator.infra.logging_config import setup_logging
from tag_generator.infra.otel import init_otel_provider
from tag_generator.infra.peer_identity import (
    PeerIdentityMiddleware,
    allowed_peers_from_env,
    resolve_authenticated_peer,
    strict_from_env,
)
from tag_generator.infra.pki import start_enrollment

try:  # Prefer shared auth client when available
    from alt_auth.client import AuthClient, AuthConfig, UserContext, require_auth  # type: ignore

    _ALT_AUTH_AVAILABLE = True
except ModuleNotFoundError:
    _ALT_AUTH_AVAILABLE = False

    @dataclass
    class AuthConfig:
        auth_service_url: str
        service_name: str
        service_secret: str
        token_ttl: int = 3600

    @dataclass
    class UserContext:
        user_id: str = "anonymous"
        tenant_id: str = "public"
        roles: tuple[str, ...] = ()
        metadata: dict[str, Any] | None = None

    class AuthClient:
        """Fallback authentication client that performs no external validation."""

        def __init__(self, config: AuthConfig) -> None:
            self.config = config

        async def __aenter__(self) -> AuthClient:
            return self

        async def __aexit__(
            self,
            exc_type: type[BaseException] | None,
            exc: BaseException | None,
            tb: TracebackType | None,
        ) -> bool:
            return False

    class _AuthDecorator(Protocol):
        def __call__[F: Callable[..., object]](self, func: F) -> F: ...

    def require_auth(_client: AuthClient | None = None) -> _AuthDecorator:
        """Fallback decorator used when alt_auth.client is not installed.

        Fails closed: every call to a route wrapped with this decorator is
        rejected instead of silently proceeding with a fabricated anonymous
        UserContext. See .claude/rules/di-wiring.md (Python: an
        `except ImportError` no-op/anonymous auth fallback is forbidden --
        a missing auth module must fail closed, not disable authentication).
        """

        def decorator[F: Callable[..., object]](func: F) -> F:
            if inspect.iscoroutinefunction(func):

                @wraps(func)
                async def async_wrapper(*args: object, **kwargs: object) -> Never:
                    _reject_unauthenticated_route(func.__name__)

                return cast("F", async_wrapper)

            @wraps(func)
            def sync_wrapper(*args: object, **kwargs: object) -> Never:
                _reject_unauthenticated_route(func.__name__)

            return cast("F", sync_wrapper)

        return decorator


logger = structlog.get_logger(__name__)


def _reject_unauthenticated_route(func_name: str) -> Never:
    logger.error(
        "auth_route_rejected",
        reason="alt_auth.client is not installed; refusing to serve authenticated route",
        func=func_name,
    )
    raise HTTPException(
        status_code=503,
        detail="Authentication is unavailable (alt_auth.client not installed)",
    )


if _ALT_AUTH_AVAILABLE:
    logger.info("auth_enabled", detail="alt_auth.client is installed; per-user authentication is enforced")
else:
    logger.error(
        "auth_disabled",
        detail=(
            "alt_auth.client not found; /api/v1/generate-tags and /api/v1/user-preferences "
            "will fail closed (503) instead of running unauthenticated"
        ),
    )


@dataclass
class TagGenerationRequest:
    article_id: str
    title: str
    content: str
    metadata: dict[str, Any] | None = None


@dataclass
class TagResult:
    tag: str
    confidence: float
    category: str
    source: str = "ml_model"


class AuthenticatedTagGeneratorService:
    """Tag generator service. Authentication is established at the TLS
    transport layer (mTLS); the legacy AuthConfig.service_secret field is
    set to an empty string for forward-compatible struct construction."""

    def __init__(self) -> None:
        self.auth_config = AuthConfig(
            auth_service_url=os.getenv(
                "AUTH_SERVICE_URL",
                "http://auth-service.alt-auth.svc.cluster.local:8080",
            ),
            service_name="tag-generator",
            service_secret="",
            token_ttl=3600,
        )

        self.auth_client: AuthClient | None = None
        logger.info(
            "Authenticated tag generator service initialized",
            auth_service_url=self.auth_config.auth_service_url,
            service_name=self.auth_config.service_name,
        )

    async def initialize(self) -> None:
        """Initialize the authentication client."""
        self.auth_client = AuthClient(self.auth_config)
        await self.auth_client.__aenter__()
        logger.info("Authentication client initialized")

    async def cleanup(self) -> None:
        """Cleanup authentication client."""
        if self.auth_client:
            await self.auth_client.__aexit__(None, None, None)
            logger.info("Authentication client cleaned up")

    async def generate_personalized_tags(
        self, request: TagGenerationRequest, user_context: UserContext
    ) -> list[TagResult]:
        """Generate personalized tags for a user."""
        logger.info(
            "Generating personalized tags",
            user_id=user_context.user_id,
            tenant_id=user_context.tenant_id,
            article_id=request.article_id,
        )

        try:
            # Get user-specific tag preferences
            user_preferences = await self._get_user_tag_preferences(user_context.tenant_id, user_context.user_id)

            # Generate tags using ML model with user preferences
            tags = await self._generate_tags_with_preferences(request, user_preferences)

            # Save generated tags to user-specific storage
            await self._save_user_tags(user_context.tenant_id, user_context.user_id, request.article_id, tags)

            logger.info(
                "Personalized tags generated successfully",
                user_id=user_context.user_id,
                tenant_id=user_context.tenant_id,
                article_id=request.article_id,
                tag_count=len(tags),
            )

        except Exception as e:
            logger.exception(
                "Failed to generate personalized tags",
                user_id=user_context.user_id,
                tenant_id=user_context.tenant_id,
                article_id=request.article_id,
                error=str(e),
            )
            raise
        else:
            return tags

    async def _get_user_tag_preferences(self, tenant_id: str, user_id: str) -> dict[str, Any]:
        """Get user's tag generation preferences."""
        # TODO: Implement database lookup for user preferences
        # This should be tenant-isolated
        logger.debug("Retrieving user tag preferences", tenant_id=tenant_id, user_id=user_id)

        # Default preferences for now
        return {
            "preferred_categories": ["technology", "science", "business"],
            "confidence_threshold": 0.6,
            "max_tags": 10,
            "language_preference": "en",
        }

    async def _generate_tags_with_preferences(
        self, request: TagGenerationRequest, user_preferences: dict[str, Any]
    ) -> list[TagResult]:
        """Generate tags from a fixed keyword table with user preferences.

        NOT ML-backed: this is a keyword-lookup stub, not the KeyBERT/
        sentence-transformers pipeline used elsewhere in this service
        (tag_generator.tag_extractor.extract). TagResult.source reflects
        that so callers can distinguish stub output from real ML results.
        TODO: Integrate with the actual ML tag extraction pipeline.
        """

        content_text = f"{request.title} {request.content}".lower()

        # Keyword-based tag generation (to be replaced with ML model)
        tag_keywords = {
            "technology": ["tech", "software", "programming", "ai", "machine learning"],
            "science": ["research", "study", "experiment", "analysis", "data"],
            "business": ["market", "company", "revenue", "strategy", "growth"],
            "health": ["health", "medical", "wellness", "fitness", "nutrition"],
            "environment": ["climate", "environment", "sustainability", "green", "eco"],
        }

        tags = []
        preferred_categories = user_preferences.get("preferred_categories", [])
        confidence_threshold = user_preferences.get("confidence_threshold", 0.6)
        max_tags = user_preferences.get("max_tags", 10)

        for category, keywords in tag_keywords.items():
            # Prioritize preferred categories
            category_boost = 0.2 if category in preferred_categories else 0.0

            for keyword in keywords:
                if keyword in content_text:
                    confidence = min(0.8 + category_boost, 1.0)
                    if confidence >= confidence_threshold:
                        tags.append(
                            TagResult(
                                tag=keyword,
                                confidence=confidence,
                                category=category,
                                source="keyword_stub_personalized",
                            )
                        )

        # Sort by confidence and limit to max_tags
        return sorted(tags, key=lambda x: x.confidence, reverse=True)[:max_tags]

    async def _save_user_tags(self, tenant_id: str, user_id: str, article_id: str, tags: list[TagResult]) -> None:
        """Save generated tags to user-specific storage."""
        logger.debug(
            "Saving user tags",
            tenant_id=tenant_id,
            user_id=user_id,
            article_id=article_id,
            tag_count=len(tags),
        )

        # TODO: Implement database save with tenant isolation
        # This should save to a tenant-specific table/collection
        pass


# Global service instance
tag_service = AuthenticatedTagGeneratorService()

# Background tag generation service
_background_tag_service = None
_CONSUMER_SHUTDOWN_TIMEOUT_SECONDS = 10.0
_stream_consumers: list[Any] = []
_consumer_threads: list[threading.Thread] = []

# Liveness flags surfaced via /health. Set to False when the background
# batch-processing service or a stream consumer thread dies unexpectedly, so
# the container healthcheck can detect it instead of reporting healthy while
# tag generation is silently dead.
_background_service_healthy = True

# Per-consumer, so one healthy consumer cannot mask a dead sibling, and
# recoverable, so a consumer that comes back clears its own entry. The previous
# single write-once-false flag meant a transient Redis error pinned /health at
# 503 until the container was recreated.
_consumer_health: dict[str, bool] = {}


def _mark_consumer_health(name: str, healthy: bool) -> None:
    """Record the current state of one stream consumer."""
    _consumer_health[name] = healthy


def _unhealthy_consumers() -> list[str]:
    """Consumers that are currently down, in registration order."""
    return [name for name, healthy in _consumer_health.items() if not healthy]


def _run_background_tag_generation() -> None:
    """Run tag generation service in background thread."""
    global _background_tag_service, _background_service_healthy  # noqa: PLW0603 - module-level runtime state patched directly in unit tests
    try:
        from tag_generator.config import (  # noqa: PLC0415 - heavy ML import stays in the background thread so the API binds first and a load failure is reported through /health
            TagGeneratorConfig,
        )
        from tag_generator.service import (  # noqa: PLC0415 - heavy ML import stays in the background thread so the API binds first and a load failure is reported through /health
            TagGeneratorService,
        )
        from tag_generator.stream_consumer import (  # noqa: PLC0415 - heavy ML import stays in the background thread so the API binds first and a load failure is reported through /health
            ConsumerConfig,
            StreamConsumer,
            supervise,
        )
        from tag_generator.stream_event_handler import (  # noqa: PLC0415 - heavy ML import stays in the background thread so the API binds first and a load failure is reported through /health
            TagGeneratorEventHandler,
        )

        logger.info("Starting background tag generation service")
        config = TagGeneratorConfig()
        _background_tag_service = TagGeneratorService(config)

        # Initialize Redis Streams consumer for on-the-fly tag generation (ADR-168)
        consumer_config = ConsumerConfig.from_env()
        if consumer_config.enabled:
            logger.info(
                "initializing_redis_streams_consumer",
                stream=consumer_config.stream_key,
                group=consumer_config.group_name,
                consumer=consumer_config.consumer_name,
            )
            event_handler = TagGeneratorEventHandler(_background_tag_service)
            consumer = StreamConsumer(consumer_config, event_handler)

            # Inject stream_consumer into event_handler for reply functionality
            event_handler.stream_consumer = consumer

            # Run consumer in separate thread, under supervision: a transient
            # Redis error must not end stream-driven tagging for the lifetime of
            # the container.
            def run_consumer() -> None:
                supervise(
                    "articles",
                    lambda: None if consumer.is_stopped else asyncio.run(consumer.start()),
                    on_health=_mark_consumer_health,
                )

            consumer_thread = threading.Thread(
                target=run_consumer,
                daemon=True,
                name="redis-streams-consumer",
            )
            _stream_consumers.append(consumer)
            _consumer_threads.append(consumer_thread)
            consumer_thread.start()
            logger.info("redis_streams_consumer_started")
        else:
            logger.info("redis_streams_consumer_disabled")

        # Initialize dedicated tags stream consumer for on-the-fly tag generation
        tags_consumer_config = ConsumerConfig.tags_stream_from_env()
        if tags_consumer_config.enabled:
            logger.info(
                "initializing_tags_stream_consumer",
                stream=tags_consumer_config.stream_key,
                group=tags_consumer_config.group_name,
                consumer=tags_consumer_config.consumer_name,
            )
            tags_event_handler = TagGeneratorEventHandler(_background_tag_service)
            tags_consumer = StreamConsumer(tags_consumer_config, tags_event_handler)
            tags_event_handler.stream_consumer = tags_consumer

            def run_tags_consumer() -> None:
                supervise(
                    "tags",
                    lambda: None if tags_consumer.is_stopped else asyncio.run(tags_consumer.start()),
                    on_health=_mark_consumer_health,
                )

            tags_consumer_thread = threading.Thread(
                target=run_tags_consumer,
                daemon=True,
                name="redis-streams-tags-consumer",
            )
            _stream_consumers.append(tags_consumer)
            _consumer_threads.append(tags_consumer_thread)
            tags_consumer_thread.start()
            logger.info("tags_stream_consumer_started")
        else:
            logger.info("tags_stream_consumer_disabled")

        # Run batch processing service (blocking)
        _background_tag_service.run_service()
    except Exception as e:
        logger.exception("Background tag generation service failed", error=str(e))
        # Don't raise - allow API server to continue running, but stop
        # reporting healthy: batch tag generation is dead.
        _background_service_healthy = False


@asynccontextmanager
async def lifespan(app: FastAPI) -> AsyncIterator[None]:
    """Application lifespan management."""
    otel_shutdown = init_otel_provider()
    setup_logging(enable_otel=True)

    pki_handle = None
    inbound_tls_runtime = None
    tag_service_initialized = False

    try:
        logger.info("FastAPI lifespan: startup phase")

        # Initialize API service
        await tag_service.initialize()
        tag_service_initialized = True
        logger.info("API service initialized")

        # Cert lifecycle must finish (or explicitly disable) before :9443
        # consumes the leaf. Disabled is the dual-run default until compose
        # cutover sets PKI_ENROLLMENT=enabled.
        pki_handle = await start_enrollment("tag-generator")
        inbound_tls_runtime = await start_inbound_tls_listener(
            app,
            resolve_inbound_tls_bind(
                plaintext_host="0.0.0.0",  # noqa: S104 - container listener; exposure is controlled by the compose network  # nosec B104
                plaintext_port=int(os.getenv("PORT", "9400")),
            ),
        )

        # Start background tag generation service in a separate thread
        logger.info("Starting background tag generation service thread")
        background_thread = threading.Thread(
            target=_run_background_tag_generation, daemon=True, name="tag-generation-service"
        )
        background_thread.start()
        logger.info("Background tag generation service thread started")

        yield
    finally:
        # Cleanup
        logger.info("FastAPI lifespan: shutdown phase")
        for consumer in tuple(_stream_consumers):
            consumer.stop()
        for consumer_thread in tuple(_consumer_threads):
            if consumer_thread.is_alive():
                await asyncio.to_thread(consumer_thread.join, _CONSUMER_SHUTDOWN_TIMEOUT_SECONDS)
        _stream_consumers.clear()
        _consumer_threads.clear()
        if inbound_tls_runtime is not None:
            await inbound_tls_runtime.aclose()
        if pki_handle is not None:
            await pki_handle.aclose()
        if tag_service_initialized:
            await tag_service.cleanup()
        # Note: Background thread will be terminated when main process exits
        logger.info("Tag generator service shutting down")
        otel_shutdown()


# FastAPI application with authentication
app = FastAPI(title="Tag Generator Service", version="1.0.0", lifespan=lifespan)

# Wave 4 in-process mTLS injects the verified client-cert CN into
# request.state. The sidecar header is honoured only on the plaintext
# loopback dual-run path until compose/pki.yaml drops PROXY_LISTEN.
app.add_middleware(
    PeerIdentityMiddleware,
    allowed=allowed_peers_from_env(),
    strict=strict_from_env(),
)
# Flipping strict=True is safe with respect to header forgery: in-process
# mTLS takes identity from the client cert, and the sidecar header is
# honoured only on loopback. It still rejects every caller that has not
# moved to :9443, which is why it is not flipped here.


@app.post("/api/v1/generate-tags")
@require_auth(tag_service.auth_client)
async def generate_tags_endpoint(request: TagGenerationRequest, user_context: UserContext) -> dict[str, Any]:
    """Generate tags for an article with user authentication."""
    try:
        tags = await tag_service.generate_personalized_tags(request, user_context)

        return {
            "success": True,
            "tags": [
                {
                    "tag": tag.tag,
                    "confidence": tag.confidence,
                    "category": tag.category,
                    "source": tag.source,
                }
                for tag in tags
            ],
            "user_id": user_context.user_id,
            "tenant_id": user_context.tenant_id,
            "article_id": request.article_id,
            "timestamp": "2025-01-01T00:00:00Z",  # TODO: Use actual timestamp
        }

    except Exception as e:
        logger.exception(
            "Tag generation endpoint failed",
            user_id=user_context.user_id,
            article_id=request.article_id,
            error=str(e),
        )
        raise HTTPException(status_code=500, detail="Tag generation failed") from e


@app.get("/health")
async def health_check() -> dict[str, str]:
    """Health check endpoint.

    Reports unhealthy if the background batch tag-generation service or a
    stream consumer is down, instead of always claiming healthy while those
    threads are silently dead. Consumer state is per-consumer and clears itself
    once a supervised restart succeeds, so a transient Redis outage no longer
    needs a container recreate to get back to healthy.
    """
    if not _background_service_healthy:
        raise HTTPException(
            status_code=503,
            detail="Background tag generation is unhealthy: the batch service has died",
        )
    down = _unhealthy_consumers()
    if down:
        raise HTTPException(
            status_code=503,
            detail=f"Stream consumers are down: {', '.join(down)}",
        )
    return {"status": "healthy", "service": "tag-generator"}


@app.get("/api/v1/user-preferences")
@require_auth(tag_service.auth_client)
async def get_user_preferences(user_context: UserContext) -> dict[str, Any]:
    """Get user's tag generation preferences."""
    preferences = await tag_service._get_user_tag_preferences(user_context.tenant_id, user_context.user_id)

    return {
        "user_id": user_context.user_id,
        "tenant_id": user_context.tenant_id,
        "preferences": preferences,
    }


def verify_service_token(request: Request) -> None:
    """Verify that the request arrived from an authenticated service peer.

    Fails closed: rejects anonymous, missing, or spoofed peer identity before inference.
    Valid recap-worker mTLS extraction passes without any unrelated extra token.
    """
    peer = getattr(request.state, "peer_identity", None)
    if not peer:
        peer = resolve_authenticated_peer(request)

    if not peer:
        logger.warning(
            "service_peer_identity_rejected",
            path=request.url.path,
            reason="missing_or_untrusted_peer_identity",
        )
        raise HTTPException(
            status_code=401,
            detail="Missing or unauthenticated service peer identity",
        )

    allowed = allowed_peers_from_env()
    if not allowed:
        logger.warning(
            "service_peer_identity_forbidden",
            path=request.url.path,
            reason="no_peers_allowlisted",
        )
        raise HTTPException(
            status_code=403,
            detail="no peers allowlisted",
        )
    if peer not in allowed:
        logger.warning(
            "service_peer_identity_forbidden",
            path=request.url.path,
            peer=peer,
            reason="peer_not_allowlisted",
        )
        raise HTTPException(
            status_code=403,
            detail=f"Service peer '{peer}' not allowlisted",
        )


class ExtractTagsRequest(BaseModel):
    """Request model for text-based tag extraction."""

    title: str = Field(..., max_length=1000)
    content: str = Field(..., max_length=100_000)


@app.post("/api/v1/extract-tags")
async def extract_tags_endpoint(
    request: Request,
    body: ExtractTagsRequest,
) -> dict[str, Any]:
    """
    Extract semantic tags from arbitrary text.
    Service-to-service endpoint (requires TLS peer identity header).
    Used by recap-worker to tag recap genre outputs.
    """
    verify_service_token(request)

    if _background_tag_service is None:
        raise HTTPException(status_code=503, detail="Tag extraction service not ready")

    try:
        outcome = await asyncio.to_thread(
            _background_tag_service.tag_extractor.extract_tags_with_metrics, body.title, body.content
        )
    except Exception as e:
        logger.exception("Tag extraction failed", error=str(e), title=body.title[:50])
        raise HTTPException(status_code=500, detail="Tag extraction failed") from e
    else:
        return {
            "success": True,
            "tags": outcome.tags,
            "confidence": outcome.confidence,
            "inference_ms": outcome.inference_ms,
            "language": outcome.language,
        }


if __name__ == "__main__":
    import uvicorn

    # Plaintext health / dual-run listener. Compose publishes 127.0.0.1:9400
    # only. East-west mTLS is INBOUND_TLS_HOST:INBOUND_TLS_PORT (:9443) when
    # INBOUND_TLS_ENABLED=true — that port has no plaintext fallback.
    port = int(os.getenv("PORT", "9400"))
    uvicorn.run(app, host="0.0.0.0", port=port)  # noqa: S104 - container listener; exposure is controlled by the compose network  # nosec B104
