"""Application factory — Composition Root + DI wiring."""

from __future__ import annotations

import asyncio
import os
from contextlib import aclosing, asynccontextmanager, suppress
from typing import TYPE_CHECKING
from uuid import UUID

import httpx
import structlog
from psycopg import OperationalError
from psycopg_pool import AsyncConnectionPool
from starlette.applications import Starlette
from starlette.middleware import Middleware
from starlette.responses import JSONResponse
from starlette.routing import Mount, Route

import acolyte.gen  # noqa: F401 — must precede generated imports
from acolyte.config.settings import Settings
from acolyte.domain.fusion import RRFFusion
from acolyte.driver.datahub_client import DataHubClientFactory
from acolyte.gateway.checkpoint_factory import create_checkpointer
from acolyte.gateway.datahub_article_content_gw import DataHubArticleContentGateway
from acolyte.gateway.datahub_notification_gw import DataHubNotificationGateway
from acolyte.gateway.langgraph_run_state_gw import LangGraphRunStateGateway
from acolyte.gateway.news_creator_hyde_gw import build_hyde_generator
from acolyte.gateway.news_creator_rerank_gw import NewsCreatorRerankGateway
from acolyte.gateway.ollama_gw import OllamaGateway
from acolyte.gateway.postgres_job_gw import PostgresJobGateway
from acolyte.gateway.postgres_notification_outbox_gw import PostgresNotificationOutboxGateway
from acolyte.gateway.postgres_report_gw import PostgresReportGateway
from acolyte.gateway.search_indexer_gw import SearchIndexerGateway
from acolyte.gateway.vllm_gw import VllmGateway
from acolyte.gen.proto.alt.acolyte.v1.acolyte_connect import AcolyteServiceASGIApplication
from acolyte.handler.connect_service import AcolyteConnectService
from acolyte.infra.inbound_tls import resolve_inbound_tls_bind, start_inbound_tls_listener
from acolyte.infra.logging import configure_logging
from acolyte.infra.otel import init_otel_provider
from acolyte.infra.peer_identity import PeerIdentityMiddleware, allowed_peers_from_env
from acolyte.infra.pki import start_enrollment
from acolyte.infra.user_identity import UserIdentityInterceptor
from acolyte.usecase.backfill_report_owners_uc import BackfillReportOwnersUsecase
from acolyte.usecase.graph.report_graph import build_report_graph
from acolyte.usecase.reconcile_orphaned_runs_uc import ReconcileOrphanedRunsUsecase
from acolyte.usecase.relay_notifications_uc import RelayNotificationsUsecase

if TYPE_CHECKING:
    from collections.abc import AsyncGenerator

    from langgraph.graph.state import CompiledStateGraph
    from psycopg import AsyncConnection
    from starlette.requests import Request


settings = Settings()
configure_logging(log_level=settings.log_level)
_otel_handle = init_otel_provider()
if _otel_handle.logger_provider is not None:
    configure_logging(log_level=settings.log_level, logger_provider=_otel_handle.logger_provider)
logger = structlog.get_logger(__name__)


async def _check_pooled_connection(conn: AsyncConnection) -> None:
    # A database restart cuts every pooled connection, and the pool waits 1 s, 2 s, 4 s... from one dead one to the next.
    try:
        await AsyncConnectionPool.check_connection(conn)
    except OperationalError:
        await _pool.check()
        raise


# DB pool (opened in lifespan)
_dsn = settings.resolve_db_dsn()
_pool = AsyncConnectionPool(
    _dsn,
    min_size=settings.db_pool_min_size,
    max_size=settings.db_pool_max_size,
    open=False,
    check=_check_pooled_connection,
)
_report_repo = PostgresReportGateway(_pool)

# alt-data-hub client. Report generation reads every article's full text from
# it, so this is not behind any switch: a missing URL or certificate path
# raises here. This client reads the certificate files in the lifespan, after
# in-process enrollment has written them, and an unreadable file fails startup
# there. (build_ssl_context() below still loads the same leaf at import when
# MTLS_ENFORCE=true, so an empty certificate volume is not tolerated overall.)
_datahub_config = settings.resolve_datahub_config()
_datahub_client_factory = DataHubClientFactory(
    base_url=_datahub_config.datahub_url,
    cert_file=_datahub_config.cert_file,
    key_file=_datahub_config.key_file,
    ca_file=_datahub_config.ca_file,
    timeout_ms=_datahub_config.timeout_ms,
)
_article_content_gw = DataHubArticleContentGateway(_datahub_client_factory)
logger.info("article_content_enabled", datahub_url=_datahub_config.datahub_url)

# Notification outbox. One switch drives both halves: the producer writes the
# row inside the run-completion transaction, the relay forwards it to
# alt-data-hub. Missing configuration raises here, before the process serves
# anything — a relay that limps along without a target or a client certificate
# only shows up as an outbox that quietly grows.
_relay_config = settings.resolve_notification_relay_config()
_relay: RelayNotificationsUsecase | None = None
if _relay_config is None:
    logger.warning(
        "notification_outbox_relay_disabled",
        reason="NOTIFICATIONS_ENABLED is not true — report completions enqueue no notifications",
    )
else:
    _relay = RelayNotificationsUsecase(
        PostgresNotificationOutboxGateway(_pool),
        DataHubNotificationGateway(_datahub_client_factory, ttl_seconds=_relay_config.ttl_seconds),
        worker_id=settings.worker_id,
        batch_size=_relay_config.batch_size,
    )
    logger.info(
        "notification_outbox_relay_enabled",
        datahub_url=_relay_config.datahub_url,
        batch_size=_relay_config.batch_size,
        interval_seconds=_relay_config.interval_seconds,
    )

# Persistent job queue — must stay consistent with PostgresReportGateway.has_active_run
# (which reads report_runs), or the delete_report in-progress guard is always False
# after a restart. MemoryJobGateway is test-only (see tests/conftest.py).
_job_queue = PostgresJobGateway(
    _pool,
    notifications_enabled=_relay_config is not None,
)

# User identity verification (X-Alt-Backend-Token).
# Fails fast at startup if BACKEND_TOKEN_VERIFY_KEY_FILE is missing, unreadable, or not Ed25519.
_backend_token_verify_key = settings.resolve_backend_token_verify_key()
_user_identity_interceptor: UserIdentityInterceptor
if _backend_token_verify_key is None:
    _dev_user_id = settings.resolve_dev_user_id()
    _user_identity_interceptor = UserIdentityInterceptor(dev_user_id=_dev_user_id)
    logger.warning(
        "user_identity_disabled",
        dev_user_id=str(_dev_user_id),
        reason="BACKEND_TOKEN_VERIFICATION is disabled — using dev user identity",
    )
else:
    _user_identity_interceptor = UserIdentityInterceptor(
        verify_key=_backend_token_verify_key,
        issuer=settings.backend_token_issuer,
        audience=settings.backend_token_audience,
    )
    logger.info(
        "user_identity_enabled",
        issuer=settings.backend_token_issuer,
        audience=settings.backend_token_audience,
        verify_key_file=settings.backend_token_verify_key_file,
    )


# HTTP client for Ollama and search-indexer (600s timeout for 26B model with 8192 num_predict).
# When MTLS_ENFORCE=true the shared AsyncClient presents the acolyte-orchestrator
# leaf cert on every handshake; every downstream must trust alt-ca. The
# SSLContext is reused across requests and the lifespan spawns a watcher
# that reloads the leaf cert in place whenever pki-agent rotates it.
from acolyte.infra.mtls_client import (  # noqa: E402
    SslContextReloader,
    build_ssl_context,
    watch_cert_rotation,
)

_mtls_ctx = build_ssl_context()
_mtls_reloader: SslContextReloader | None = None
if _mtls_ctx is not None:
    _mtls_reloader = SslContextReloader(
        _mtls_ctx,
        os.environ["MTLS_CERT_FILE"],
        os.environ["MTLS_KEY_FILE"],
    )
_http_client = httpx.AsyncClient(
    timeout=httpx.Timeout(connect=10, read=600, write=10, pool=10),
    limits=httpx.Limits(max_connections=10, max_keepalive_connections=5),
    verify=_mtls_ctx if _mtls_ctx is not None else True,
)
if _mtls_ctx is not None:
    logger.info("acolyte-orchestrator outbound: mTLS enforce enabled")

# LLM gateway — provider selection via LLM_PROVIDER env var
if settings.llm_provider == "vllm":
    _llm_gw = VllmGateway(_http_client, settings)
else:
    _llm_gw = OllamaGateway(_http_client, settings)

# Evidence gateway (search-indexer / Meilisearch)
_search_gw = SearchIndexerGateway(_http_client, settings)

# Relevance gate: news-creator's cross-encoder scores every candidate before curation. Required —
# a run that cannot score its candidates fails instead of continuing unscored.
_rerank_gw = NewsCreatorRerankGateway.from_settings(_http_client, settings)
logger.info(
    "relevance_scoring_enabled",
    rerank_url=f"{settings.rerank_url}/v1/rerank",
    score_floor=settings.rerank_score_floor,
    min_relevant_evidence=settings.min_relevant_evidence,
)

# Fusion strategy for hybrid retrieval (Issue 7: RRF default, CC future)
_fusion = RRFFusion(k=60)

# HyDE generator (cross-lingual recall expansion via Gemma4). Disabled when
# ``hyde_enabled`` is false so the pipeline falls back to BM25+RRF alone.
# build_hyde_generator is the shared wiring source of truth — scripts/resume_run.py
# must derive the same generator from the same settings, or a resumed run silently
# drops HyDE expansion relative to the production start_report_run path.
_hyde_generator = build_hyde_generator(_llm_gw, settings)


def _compile_graph(*, checkpointer: object | None = None) -> CompiledStateGraph:
    """Compile the LangGraph report pipeline with optional checkpointing."""
    return build_report_graph(
        _llm_gw,
        _search_gw,
        _report_repo,
        relevance_scorer=_rerank_gw,
        article_content=_article_content_gw,
        fusion=_fusion,
        checkpointer=checkpointer,
        settings=settings,
        hyde_generator=_hyde_generator,
    )


async def health_endpoint(request: Request) -> JSONResponse:
    """Health check endpoint for Docker healthcheck."""
    return JSONResponse({"status": "ok", "service": "acolyte-orchestrator"})


# Shutdown budget for pipelines still inside the graph. compose/acolyte.yaml sets
# no stop_grace_period, so the whole teardown has to fit inside Docker's 10s
# default. The window is not there to let a 70-minute run finish — it is there so
# a pipeline one await away from complete_run lands its own terminal write
# instead of being cancelled in FinalizerNode's gap, between the version bump and
# the run's completion. Not settings-driven: it is a property of the container's
# stop grace, not a business knob.
_PIPELINE_DRAIN_GRACE_SECONDS = 2.0

# Deliberately distinct from ReconcileOrphanedRunsUsecase's
# 'orphaned_after_restart'. That code means "found this row already stale at
# boot"; this one means "we stopped it on purpose, and the row is accurate as of
# now" — which is what a scale-down needs, since no later startup may ever come
# to reconcile it.
_SHUTDOWN_FAILURE_CODE = "shutdown_interrupted"

# Mirrors the task name AcolyteConnectService.start_report_run assigns
# (f"acolyte-run-{run_id}"), the only handle a cancelled task carries back to
# its run row.
_RUN_TASK_NAME_PREFIX = "acolyte-run-"

# The statuses list_running_runs treats as unfinished — the only ones a shutdown
# is entitled to rewrite.
_UNFINISHED_RUN_STATUSES = frozenset({"pending", "running"})


async def _fail_interrupted_run(task: asyncio.Task[None]) -> None:
    """Mark the run behind a shutdown-cancelled pipeline task as failed."""
    try:
        run_id = UUID(task.get_name().removeprefix(_RUN_TASK_NAME_PREFIX))
    except ValueError:
        # The naming contract with start_report_run broke. Loud, but not fatal:
        # raising here would skip the pool close and leak connections, and the
        # next boot's ReconcileOrphanedRunsUsecase still catches the row.
        logger.exception("Interrupted pipeline task carries no run id", task_name=task.get_name())
        return

    # Both statements talk to the Postgres this teardown is about to let go of,
    # so neither may hold the rest of the shutdown hostage — the pool and the
    # HTTP client still have to close.
    try:
        # The cancellation can land after complete_run's UPDATE committed but
        # before the coroutine returned; check first so a settled run is logged
        # as such instead of hitting fail_run's active-status guard.
        run = await _job_queue.get_run(run_id)
        if run is not None and run.run_status not in _UNFINISHED_RUN_STATUSES:
            logger.info(
                "Interrupted pipeline had already settled its run",
                run_id=str(run_id),
                run_status=run.run_status,
            )
            return
        await _job_queue.fail_run(
            run_id,
            _SHUTDOWN_FAILURE_CODE,
            "Run was cancelled while the process was shutting down.",
        )
    except Exception as exc:
        logger.exception("Failed to mark interrupted run failed during shutdown", run_id=str(run_id), error=str(exc))


async def _drain_report_pipelines(service: AcolyteConnectService) -> None:
    """Settle in-flight pipelines before the pool and HTTP client go away.

    Nothing else awaits the background tasks start_report_run spawns. Closing
    the pool underneath one raises PoolClosed inside the pipeline, and its own
    crash handler then fails to write fail_run through that same dead pool — so
    the run row says 'running' forever, wedging has_active_run (the
    delete_report guard) and GetReport.active_run for its report. Every
    redeploy that lands mid-run does this.
    """
    # Snapshotted: the handler's done-callback mutates the set as tasks finish.
    in_flight = set(service._background_tasks)
    if not in_flight:
        return

    logger.info(
        "Draining in-flight report pipelines",
        count=len(in_flight),
        grace_seconds=_PIPELINE_DRAIN_GRACE_SECONDS,
    )
    _, unfinished = await asyncio.wait(in_flight, timeout=_PIPELINE_DRAIN_GRACE_SECONDS)
    for task in unfinished:
        task.cancel()
    # return_exceptions, because a pipeline can settle with something other than
    # CancelledError — _run_pipeline_locked raises outside its own except clause
    # on an unconfigured graph. Letting that escape here unwinds the lifespan
    # finally and skips the HTTP client and pool closes below it, leaking both
    # on every redeploy.
    await asyncio.gather(*unfinished, return_exceptions=True)
    for task in unfinished:
        logger.warning("Pipeline cancelled by shutdown", task_name=task.get_name())
        await _fail_interrupted_run(task)


async def _run_startup_backfill_gate(
    report_repo: PostgresReportGateway,
    app_settings: Settings,
) -> None:
    """Execute automated legacy report backfill and startup gate."""
    legacy_owner_id = app_settings.resolve_legacy_report_owner_id()
    legacy_mapping = app_settings.resolve_legacy_report_mapping()
    if legacy_owner_id is not None and legacy_mapping is not None:
        msg = "Cannot configure both ACOLYTE_LEGACY_REPORT_OWNER_ID and ACOLYTE_LEGACY_REPORT_MAPPING_FILE"
        raise RuntimeError(msg)
    backfilled = await BackfillReportOwnersUsecase(report_repo).execute(
        single_owner_id=legacy_owner_id,
        mapping=legacy_mapping,
    )
    if backfilled > 0:
        logger.info("Backfilled legacy report owners", count=backfilled)


def _install_checkpointed_graph(
    connect_service: AcolyteConnectService, run_state: LangGraphRunStateGateway, graph: CompiledStateGraph
) -> None:
    connect_service.set_graph(graph)
    run_state.set_graph(graph)
    logger.info("LangGraph checkpointing enabled")
    logger.info("section_rerun_enabled", source="latest successful run checkpoint")


def create_app() -> Starlette:  # noqa: PLR0915 — composition root wires pool, relay, TLS, graph
    """Create Starlette ASGI application instance."""
    initial_graph = None if settings.checkpoint_enabled else _compile_graph()
    run_state = LangGraphRunStateGateway(checkpointing_enabled=settings.checkpoint_enabled)
    connect_service = AcolyteConnectService(settings, _report_repo, _job_queue, initial_graph, llm=_llm_gw)
    connect_service.set_run_state(run_state)

    @asynccontextmanager
    async def lifespan(app: Starlette) -> AsyncGenerator[None]:
        """Application lifespan — open DB pool on startup, close on shutdown."""
        logger.info("Starting acolyte-orchestrator", host=settings.host, port=settings.port)
        await _pool.open()
        logger.info(
            "Database connection pool opened",
            dsn=_dsn.split("@")[-1],
            llm_url=settings.news_creator_url,
            model=settings.default_model,
        )
        reconciled = await ReconcileOrphanedRunsUsecase(_job_queue).execute()
        if reconciled:
            logger.warning("Reconciled orphaned runs left by a prior process", count=reconciled)
        await _run_startup_backfill_gate(_report_repo, settings)

        cert_watch_task: asyncio.Task[None] | None = None
        if _mtls_reloader is not None:
            cert_watch_task = asyncio.create_task(
                watch_cert_rotation(_mtls_reloader, interval_seconds=30.0),
                name="mtls-cert-rotation-watch",
            )
        # Cert lifecycle must finish (or explicitly disable) before :9443
        # consumes the leaf. Disabled is the dual-run default until compose
        # cutover sets PKI_ENROLLMENT=enabled.
        pki_handle = await start_enrollment("acolyte-orchestrator")
        _datahub_client_factory.open()
        inbound_tls_runtime = await start_inbound_tls_listener(
            app,
            resolve_inbound_tls_bind(plaintext_host=settings.host, plaintext_port=settings.port),
        )
        relay_task: asyncio.Task[None] | None = None
        if _relay is not None and _relay_config is not None:
            relay_task = asyncio.create_task(
                _relay.run_forever(_relay_config.interval_seconds),
                name="notification-outbox-relay",
            )

        async def _drain() -> None:
            # Periodic loops first — they hold no in-flight business state. The
            # pipelines then get their window while the checkpointer connection,
            # the pool and the HTTP client are all still usable.
            if inbound_tls_runtime is not None:
                await inbound_tls_runtime.aclose()
            if pki_handle is not None:
                await pki_handle.aclose()
            for task in (relay_task, cert_watch_task):
                if task is not None:
                    task.cancel()
                    with suppress(asyncio.CancelledError):
                        await task
            await _drain_report_pipelines(connect_service)

        try:
            # The drain sits *inside* the checkpointer scope on purpose. With
            # CHECKPOINT_ENABLED=true the graph runs durability="sync", so every
            # super-step writes through the connection pool create_checkpointer
            # owns; draining after that context exits would hand a pipeline its
            # grace window with nothing left to write the terminal checkpoint to.
            async with aclosing(_http_client):
                if settings.checkpoint_enabled:
                    async with create_checkpointer(_dsn) as checkpointer:
                        _install_checkpointed_graph(
                            connect_service, run_state, _compile_graph(checkpointer=checkpointer)
                        )
                        try:
                            yield
                        finally:
                            await _drain()
                else:
                    logger.warning(
                        "section_rerun_disabled",
                        reason="LangGraph checkpointing disabled (CHECKPOINT_ENABLED is false): no run state is kept",
                    )
                    try:
                        yield
                    finally:
                        await _drain()
        finally:
            await _pool.close()
            logger.info("Shutting down acolyte-orchestrator")
            _otel_handle.shutdown()

    asgi_app = AcolyteServiceASGIApplication(connect_service, interceptors=[_user_identity_interceptor])

    # PeerIdentityMiddleware sits on both listeners so handlers can
    # capture the peer CN. Wave 4 in-process mTLS injects the verified
    # client-cert CN into request.state; the sidecar header is honoured
    # only on the plaintext loopback dual-run path.
    # peer_identity_strict defaults False during rollout; set
    # PEER_IDENTITY_STRICT=true at cutover (no rebuild required).
    peer_identity_middleware = Middleware(
        PeerIdentityMiddleware,
        allowed=allowed_peers_from_env(),
        strict=settings.peer_identity_strict,
    )

    app = Starlette(
        lifespan=lifespan,
        middleware=[peer_identity_middleware],
        # /health plus the Connect mount, and nothing else. This listener
        # authenticates nobody, so every route added here is an unauthenticated
        # route — the relay's own signals go out as log fields for that reason.
        routes=[
            Route("/health", health_endpoint),
            Mount(asgi_app.path, app=asgi_app),
        ],
    )
    app.state.connect_service = connect_service

    return app
