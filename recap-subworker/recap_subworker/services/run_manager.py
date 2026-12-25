"""Run orchestration service for recap-subworker."""

from __future__ import annotations

import asyncio
import functools
import hashlib
import json
from collections.abc import Callable
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from typing import Any
from uuid import UUID

import structlog
from sqlalchemy.exc import InterfaceError, OperationalError

from ..db.dao import (
    DiagnosticEntry,
    NewRun,
    PersistedCluster,
    PersistedEvidence,
    PersistedSentence,
    RunRecord,
    SubworkerDAO,
)
from ..domain.models import (
    ClassificationJobPayload,
    ClassificationResult,
    ClusterInfo,
    ClusterJobPayload,
    ClusterJobResponse,
    ClusterSentencePayload,
    EvidenceCluster,
    EvidenceConstraints,
    EvidenceRequest,
    EvidenceResponse,
)
from ..domain.value_objects import ClusterDiagnostics
from ..infra.config import Settings
from ..port.classification_runner import ClassificationRunnerPort
from ..port.classifier import ClassifierPort
from .pipeline import EvidencePipeline
from .pipeline_runner import PipelineTaskRunner

LOGGER = structlog.get_logger(__name__)


class ConcurrentRunError(Exception):
    """Raised when a job+genre pair already has a running run."""


class IdempotencyMismatchError(Exception):
    """Raised when an idempotency key was reused with different payload."""


DaoFactory = Callable[[Any], SubworkerDAO]
SessionFactory = Callable[[], Any]

ORPHANED_RUN_MESSAGE = "run orphaned by a subworker restart"
CANCELLED_RUN_MESSAGE = "run cancelled during shutdown"
_MIN_REPRESENTATIVE_TEXT_LENGTH = 20


def _hash_payload(payload: dict[str, Any]) -> str:
    serialized = json.dumps(payload, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
    return hashlib.sha256(serialized.encode()).hexdigest()


def _should_reuse_idempotent_run(status: str) -> bool:
    """Only reuse runs that are still in-flight or already produced usable output."""
    return status != "failed"


def _is_connection_closed_error(exc: Exception) -> bool:
    """Detect an asyncpg "connection is closed" disconnect.

    Mirrors SQLAlchemy's own asyncpg dialect ``is_disconnect`` heuristic
    (there is no typed exception for this asyncpg condition), but scopes
    the check to InterfaceError/OperationalError so unrelated exceptions
    whose message happens to contain the substring are not misclassified.
    """
    if not isinstance(exc, InterfaceError | OperationalError):
        return False
    error_str = str(exc)
    return "connection is closed" in error_str or "underlying connection is closed" in error_str


@dataclass(slots=True)
class RunSubmission:
    job_id: UUID
    genre: str
    payload: ClusterJobPayload
    idempotency_key: str | None


@dataclass(slots=True)
class ClassificationRunSubmission:
    job_id: UUID
    payload: ClassificationJobPayload
    idempotency_key: str | None


class RunManager:
    """Coordinates run creation, idempotency checks, and background execution."""

    def __init__(  # noqa: PLR0913, PLR0917 - constructor injection of collaborators
        self,
        settings: Settings,
        session_factory: SessionFactory,
        dao_factory: DaoFactory = SubworkerDAO,
        pipeline: EvidencePipeline | None = None,
        pipeline_runner: PipelineTaskRunner | None = None,
        classifier: ClassifierPort
        | None = None,  # GenreClassifierService (deprecated, use classification_runner)
        classification_runner: ClassificationRunnerPort | None = None,
    ) -> None:
        self.settings = settings
        self._session_factory = session_factory
        self._dao_factory = dao_factory
        self._tasks: set[asyncio.Task] = set()
        self._pipeline = pipeline
        self._pipeline_runner = pipeline_runner
        self._classifier = classifier  # Kept for backward compatibility
        self._classification_runner = classification_runner
        self._background_slots = asyncio.Semaphore(settings.max_background_runs)
        self._orphan_sweep_lock = asyncio.Lock()
        self._orphan_sweep_done = False
        self._run_timeout: float = settings.run_execution_timeout_seconds
        self._queue_warning_threshold = settings.queue_warning_threshold
        # Dedicated pool for CPU-bound inprocess pipeline runs (pipeline_mode="inprocess")
        # so they don't monopolize asyncio's shared default executor.
        self._pipeline_executor = ThreadPoolExecutor(
            max_workers=settings.max_background_runs, thread_name_prefix="pipeline-inprocess"
        )

    async def _sweep_orphaned_runs(self) -> None:
        """Fail runs a previous process left behind, once per process.

        A row stuck in 'running' is reused forever by the idempotency
        lookup, so the submitter keeps polling a run that nobody will ever
        finish. Sweeping before this process inserts its first run is what
        makes the blanket status filter safe: every 'running' row visible
        at that point belongs to a predecessor.
        """
        if self._orphan_sweep_done:
            return
        async with self._orphan_sweep_lock:
            if self._orphan_sweep_done:
                return
            async with self._session_factory() as session:
                dao = self._dao_factory(session)
                swept = await dao.fail_orphaned_runs(ORPHANED_RUN_MESSAGE)
                await session.commit()
            self._orphan_sweep_done = True
            if swept:
                LOGGER.warning("run.orphans.swept", swept=swept)

    async def create_run(self, submission: RunSubmission) -> RunRecord:
        """Insert a new run or reuse an existing idempotent run."""

        await self._sweep_orphaned_runs()

        payload_dict = submission.payload.model_dump(mode="json")
        request_hash = _hash_payload(payload_dict)
        request_envelope = {
            "payload": payload_dict,
            "idempotency_key": submission.idempotency_key,
            "request_hash": request_hash,
        }

        async with self._session_factory() as session:
            dao = self._dao_factory(session)
            if submission.idempotency_key:
                existing = await dao.find_run_by_idempotency(
                    submission.job_id, submission.genre, submission.idempotency_key
                )
                if existing:
                    stored_hash = existing.request_payload.get("request_hash")
                    if stored_hash and stored_hash != request_hash:
                        await session.rollback()
                        msg = "request payload differs for idempotency key"
                        raise IdempotencyMismatchError(msg)
                    if _should_reuse_idempotent_run(existing.status):
                        await session.rollback()
                        return existing
                    LOGGER.info(
                        "run.idempotent_previous_failed",
                        run_id=existing.run_id,
                        job_id=str(submission.job_id),
                        genre=submission.genre,
                    )

            if await dao.has_running_run(submission.job_id, submission.genre):
                await session.rollback()
                msg = "run already in progress for job/genre"
                raise ConcurrentRunError(msg)

            run = NewRun(
                job_id=submission.job_id,
                genre=submission.genre,
                status="running",
                request_payload=request_envelope,
            )
            run_id = await dao.insert_run(run)
            await session.commit()

        record = RunRecord(
            run_id=run_id,
            job_id=submission.job_id,
            genre=submission.genre,
            status="running",
            cluster_count=0,
            request_payload=request_envelope,
            response_payload=None,
            error_message=None,
        )

        self._schedule_background(record)
        return record

    def _schedule_background(self, record: RunRecord) -> None:
        loop = asyncio.get_running_loop()
        queue_depth = len(self._tasks) + 1
        if queue_depth >= self._queue_warning_threshold:
            LOGGER.warning("run.queue.backlog", queue_depth=queue_depth)
        task = loop.create_task(self._guarded_process_run(record.run_id))
        self._tasks.add(task)
        task.add_done_callback(self._tasks.discard)

    async def _guarded_process_run(self, run_id: int) -> None:
        try:
            await self._process_run(run_id)
        except Exception:  # pragma: no cover - logged upstream
            LOGGER.exception("run.process.failed", run_id=run_id)

    async def _process_run(self, run_id: int) -> None:
        if self._pipeline is None and self._pipeline_runner is None:
            LOGGER.warning("pipeline unavailable; skipping run", run_id=run_id)
            return

        async with self._background_slots:
            LOGGER.info("run.process.started", run_id=run_id)
            try:
                await asyncio.wait_for(self._process_run_inner(run_id), timeout=self._run_timeout)
            except asyncio.CancelledError:
                # CancelledError is a BaseException, so the failure handler
                # below never sees a shutdown-cancelled run and the row would
                # stay 'running'. Re-raise to keep cancellation cooperative.
                await self._handle_failure(run_id, CANCELLED_RUN_MESSAGE)
                LOGGER.warning("run.process.cancelled", run_id=run_id)
                raise
            except TimeoutError:
                await self._handle_failure(run_id, f"pipeline timed out after {self._run_timeout}s")
                LOGGER.error(  # noqa: TRY400 - expected timeout; traceback not needed
                    "run.process.timeout", run_id=run_id, timeout_s=self._run_timeout
                )
            except Exception as exc:
                await self._handle_failure(run_id, str(exc))
                raise

    async def _process_run_inner(self, run_id: int) -> None:
        if self._pipeline is None and self._pipeline_runner is None:
            LOGGER.warning("pipeline unavailable; skipping run", run_id=run_id)
            return

        fetched = await self._fetch_and_build_pipeline_request(run_id)
        if fetched is None:
            return
        record, pipeline_request = fetched

        response = await self._execute_pipeline_with_failure_mark(run_id, pipeline_request)
        await self._persist_pipeline_results(run_id, record, response)

    async def _fetch_and_build_pipeline_request(
        self, run_id: int
    ) -> tuple[RunRecord, EvidenceRequest] | None:
        """Session 1: Fetch run record and build validated pipeline request."""
        try:
            async with self._session_factory() as session:
                dao = self._dao_factory(session)
                record = await dao.fetch_run(run_id)
                if not record:
                    await session.rollback()
                    return None
                payload_container = record.request_payload or {}
                payload_dict = payload_container.get("payload")
                if payload_dict is None:
                    await dao.mark_run_failure(run_id, "failed", "request payload missing")
                    await session.commit()
                    return None
                job_payload = ClusterJobPayload.model_validate(payload_dict)
                pipeline_request = self._build_pipeline_request(record, job_payload)
                return record, pipeline_request
        except Exception as exc:
            if _is_connection_closed_error(exc):
                LOGGER.warning(
                    "run.process.connection_closed",
                    run_id=run_id,
                    error=str(exc),
                    error_type=type(exc).__name__,
                    message="Connection was closed during record fetch",
                )
            raise

    async def _execute_pipeline_with_failure_mark(
        self, run_id: int, pipeline_request: EvidenceRequest
    ) -> EvidenceResponse:
        """Run pipeline outside DB session; mark run failed if execution raises."""
        try:
            LOGGER.info("run.pipeline.executing", run_id=run_id, stage="clustering")
            response = await self._execute_pipeline(pipeline_request)
            LOGGER.info("run.pipeline.completed", run_id=run_id, stage="clustering")
        except Exception as exc:
            try:
                async with self._session_factory() as session:
                    dao = self._dao_factory(session)
                    await dao.mark_run_failure(run_id, "failed", str(exc))
                    await session.commit()
            except Exception as db_exc:
                LOGGER.exception(
                    "run.process.failure_mark_failed",
                    run_id=run_id,
                    pipeline_error=str(exc),
                    db_error=str(db_exc),
                    message="Failed to mark run as failed after pipeline error",
                )
            raise
        else:
            return response

    async def _persist_pipeline_results(
        self, run_id: int, record: RunRecord, response: EvidenceResponse
    ) -> None:
        """Session 2: Persist clusters, diagnostics, metrics, and final run status."""
        try:
            async with self._session_factory() as session:
                dao = self._dao_factory(session)
                persisted_clusters = self._persisted_clusters_from_response(response)
                await dao.insert_clusters(run_id, persisted_clusters)
                diagnostics = self._build_diagnostics_entries(response)
                await dao.upsert_diagnostics(run_id, diagnostics)

                await self._persist_run_diagnostics_best_effort(dao, run_id, response)

                clustering_metrics = {
                    "dbcv_score": response.diagnostics.dbcv_score,
                    "silhouette_score": response.diagnostics.silhouette_score,
                    "noise_ratio": response.diagnostics.noise_ratio,
                    "num_clusters": len(response.clusters),
                    "cluster_sizes": [c.size for c in response.clusters],
                    "processing_time_ms": response.diagnostics.hdbscan_ms,  # Approximate
                }
                if hasattr(dao, "insert_system_metrics"):
                    await dao.insert_system_metrics(
                        metric_type="clustering",
                        metrics=clustering_metrics,
                        job_id=record.job_id,
                    )

                api_response = self._build_api_response(run_id, record, response)
                status = "partial" if response.diagnostics.partial else "succeeded"
                await dao.mark_run_success(
                    run_id,
                    api_response.cluster_count,
                    api_response.model_dump(mode="json"),
                    status,
                )
                await session.commit()
                LOGGER.info(
                    "run.process.completed",
                    run_id=run_id,
                    cluster_count=api_response.cluster_count,
                    status=status,
                )
        except Exception as exc:
            if _is_connection_closed_error(exc):
                LOGGER.warning(
                    "run.process.connection_closed",
                    run_id=run_id,
                    error=str(exc),
                    error_type=type(exc).__name__,
                    message="Connection was closed during result save",
                )
            raise

    async def _persist_run_diagnostics_best_effort(
        self, dao: SubworkerDAO, run_id: int, response: EvidenceResponse
    ) -> None:
        cluster_stats = self._compute_cluster_statistics(response)
        if not cluster_stats:
            return
        try:
            await dao.upsert_run_diagnostics(
                run_id=run_id,
                cluster_avg_similarity_mean=cluster_stats.get("mean"),
                cluster_avg_similarity_variance=cluster_stats.get("variance"),
                cluster_avg_similarity_p95=cluster_stats.get("p95"),
                cluster_avg_similarity_max=cluster_stats.get("max"),
                cluster_count=cluster_stats.get("cluster_count", 0),
            )
        except Exception as diag_exc:  # noqa: BLE001 - diagnostics persistence is best-effort; cluster results are already saved
            LOGGER.warning(
                "run.diagnostics.save_failed",
                run_id=run_id,
                error=str(diag_exc),
                error_type=type(diag_exc).__name__,
                message="Failed to save run diagnostics. Other data was saved successfully. "
                "If this is a missing table error, run: 'make recap-migrate'",
            )

    @staticmethod
    def _fallback_classification_run_record(
        run_id: int,
        job_id: UUID,
        request_payload: dict[str, Any],
    ) -> RunRecord:
        """Build a RunRecord from insert inputs when post-insert fetch fails."""
        return RunRecord(
            run_id=run_id,
            job_id=job_id,
            genre="classification",
            status="running",
            cluster_count=0,
            request_payload=request_payload,
            response_payload=None,
            error_message=None,
        )

    async def create_classification_run(self, submission: ClassificationRunSubmission) -> RunRecord:
        """Insert a new classification run or reuse an existing idempotent run."""

        await self._sweep_orphaned_runs()

        payload_dict = submission.payload.model_dump(mode="json")
        request_hash = _hash_payload(payload_dict)
        request_envelope = {
            "payload": payload_dict,
            "idempotency_key": submission.idempotency_key,
            "request_hash": request_hash,
            "type": "classification",  # Mark as classification run
        }

        async with self._session_factory() as session:
            dao = self._dao_factory(session)
            if submission.idempotency_key:
                existing = await dao.find_run_by_idempotency(
                    submission.job_id, "classification", submission.idempotency_key
                )
                if existing:
                    if existing.request_payload.get("request_hash") != request_hash:
                        msg = "idempotency key reused with different payload"
                        raise IdempotencyMismatchError(msg)
                    if _should_reuse_idempotent_run(existing.status):
                        LOGGER.info(
                            "classification.run.idempotent",
                            run_id=existing.run_id,
                            job_id=str(submission.job_id),
                        )
                        await session.rollback()
                        return existing
                    LOGGER.info(
                        "classification.run.retry_after_failed_idempotent",
                        run_id=existing.run_id,
                        job_id=str(submission.job_id),
                    )

            # Allow concurrent runs if they have different idempotency keys
            # This enables parallel processing of chunks from the same job
            if not submission.idempotency_key and await dao.has_running_run(
                submission.job_id, "classification"
            ):
                # If no idempotency key provided, check for any running run (backward compatibility)
                msg = f"classification run already in progress for job {submission.job_id}"
                raise ConcurrentRunError(msg)
            # If idempotency_key is provided, only check for runs with the same key (idempotency check)
            # Different keys are allowed to run concurrently

            new_run = NewRun(
                job_id=submission.job_id,
                genre="classification",  # Use fixed genre for classification
                status="running",
                request_payload=request_envelope,
            )
            run_id = await dao.insert_run(new_run)
            await session.commit()
            LOGGER.info(
                "classification.run.created",
                run_id=run_id,
                job_id=str(submission.job_id),
                text_count=len(submission.payload.texts),
            )

        # Try to fetch the record, but if it fails, construct it from the inserted data
        try:
            record = await self.get_run(run_id)
            if record is None:
                LOGGER.warning(
                    "classification.run.get_failed_fallback",
                    run_id=run_id,
                    job_id=str(submission.job_id),
                    message="Failed to fetch run after insert, constructing from inserted data",
                )
                record = self._fallback_classification_run_record(
                    run_id, submission.job_id, request_envelope
                )
        except Exception as exc:  # noqa: BLE001 - post-insert fetch failure falls back to in-memory RunRecord
            # If get_run fails (e.g., database connection error), construct record from inserted data
            LOGGER.warning(
                "classification.run.get_failed_fallback",
                run_id=run_id,
                job_id=str(submission.job_id),
                error_type=type(exc).__name__,
                error=str(exc),
                message="Failed to fetch run after insert, constructing from inserted data",
            )
            record = self._fallback_classification_run_record(
                run_id, submission.job_id, request_envelope
            )

        task = asyncio.create_task(self._guarded_process_classification_run(run_id))
        self._tasks.add(task)
        task.add_done_callback(self._tasks.discard)
        return record

    async def _guarded_process_classification_run(self, run_id: int) -> None:
        try:
            await self._process_classification_run(run_id)
        except Exception:  # pragma: no cover - logged upstream
            LOGGER.exception("classification.run.process.failed", run_id=run_id)

    async def _process_classification_run(self, run_id: int) -> None:
        if self._classification_runner is None and self._classifier is None:
            LOGGER.warning("classifier unavailable; skipping run", run_id=run_id)
            return

        async with self._background_slots:
            LOGGER.info("classification.run.process.started", run_id=run_id)
            try:
                await asyncio.wait_for(
                    self._process_classification_run_inner(run_id), timeout=self._run_timeout
                )
            except asyncio.CancelledError:
                # CancelledError is a BaseException, so the failure handler
                # below never sees a shutdown-cancelled run and the row would
                # stay 'running'. Re-raise to keep cancellation cooperative.
                await self._handle_failure(run_id, CANCELLED_RUN_MESSAGE)
                LOGGER.warning("classification.run.process.cancelled", run_id=run_id)
                raise
            except TimeoutError:
                await self._handle_failure(
                    run_id, f"classification timed out after {self._run_timeout}s"
                )
                LOGGER.error(  # noqa: TRY400 - expected timeout; traceback not needed
                    "classification.run.process.timeout",
                    run_id=run_id,
                    timeout_s=self._run_timeout,
                )
            except Exception as exc:
                await self._handle_failure(run_id, str(exc))
                raise

    async def _process_classification_run_inner(self, run_id: int) -> None:
        if self._classification_runner is None and self._classifier is None:
            LOGGER.warning("classifier unavailable; skipping run", run_id=run_id)
            return

        classification_payload = await self._fetch_classification_payload(run_id)
        if classification_payload is None:
            return

        result_count, response_payload = await self._execute_classification_with_failure_mark(
            run_id, classification_payload.texts
        )
        await self._persist_classification_results(run_id, result_count, response_payload)

    async def _fetch_classification_payload(self, run_id: int) -> ClassificationJobPayload | None:
        """Session 1: Fetch run record and validate classification payload."""
        try:
            async with self._session_factory() as session:
                dao = self._dao_factory(session)
                record = await dao.fetch_run(run_id)
                if not record:
                    await session.rollback()
                    return None
                payload_container = record.request_payload or {}
                payload_dict = payload_container.get("payload")
                if payload_dict is None:
                    await dao.mark_run_failure(run_id, "failed", "request payload missing")
                    await session.commit()
                    return None
                return ClassificationJobPayload.model_validate(payload_dict)
        except Exception as exc:
            if _is_connection_closed_error(exc):
                LOGGER.warning(
                    "classification.run.connection_closed",
                    run_id=run_id,
                    error=str(exc),
                    error_type=type(exc).__name__,
                    message="Connection was closed during record fetch",
                )
            raise

    async def _infer_classification(self, texts: list[str]) -> list[dict[str, Any]]:
        if self._classification_runner is not None:
            return await self._classification_runner.predict_batch(texts)
        if self._classifier is None:
            msg = "Either classification_runner or classifier must be set"
            raise RuntimeError(msg)
        classifier = self._classifier
        loop = asyncio.get_running_loop()
        return await loop.run_in_executor(None, functools.partial(classifier.predict_batch, texts))

    async def _execute_classification_with_failure_mark(
        self, run_id: int, texts: list[str]
    ) -> tuple[int, dict[str, Any]]:
        """Run classification inference outside DB session; mark failed on error."""
        try:
            LOGGER.info(
                "classification.run.executing",
                run_id=run_id,
                text_count=len(texts),
            )
            results = await self._infer_classification(texts)
            LOGGER.info("classification.run.completed_inference", run_id=run_id)

            classification_results = [
                ClassificationResult(
                    top_genre=r["top_genre"],
                    confidence=r["confidence"],
                    scores=r["scores"],
                )
                for r in results
            ]
            response_payload = {
                "results": [r.model_dump() for r in classification_results],
            }
        except Exception as exc:
            try:
                async with self._session_factory() as session:
                    dao = self._dao_factory(session)
                    await dao.mark_run_failure(run_id, "failed", str(exc))
                    await session.commit()
            except Exception as db_exc:
                LOGGER.exception(
                    "classification.run.failure_mark_failed",
                    run_id=run_id,
                    classification_error=str(exc),
                    db_error=str(db_exc),
                    message="Failed to mark run as failed after classification error",
                )
            raise
        else:
            return len(classification_results), response_payload

    async def _persist_classification_results(
        self, run_id: int, result_count: int, response_payload: dict[str, Any]
    ) -> None:
        """Session 2: Save classification results and mark run succeeded."""
        try:
            async with self._session_factory() as session:
                dao = self._dao_factory(session)
                await dao.mark_run_success(
                    run_id,
                    result_count,
                    response_payload,
                    "succeeded",
                )
                await session.commit()
                LOGGER.info(
                    "classification.run.completed",
                    run_id=run_id,
                    result_count=result_count,
                )
        except Exception as exc:
            if _is_connection_closed_error(exc):
                LOGGER.warning(
                    "classification.run.connection_closed",
                    run_id=run_id,
                    error=str(exc),
                    error_type=type(exc).__name__,
                    message="Connection was closed during result save",
                )
            raise

    async def get_run(self, run_id: int) -> RunRecord | None:
        async with self._session_factory() as session:
            dao = self._dao_factory(session)
            record = await dao.fetch_run(run_id)
            await session.rollback()
            return record

    async def _execute_pipeline(self, request: EvidenceRequest) -> EvidenceResponse:
        if self._pipeline_runner is not None:
            return await self._pipeline_runner.run(request)
        loop = asyncio.get_running_loop()
        if self._pipeline is None:
            msg = "Pipeline must be initialized when pipeline_runner is None"
            raise RuntimeError(msg)
        return await loop.run_in_executor(self._pipeline_executor, self._pipeline.run, request)

    def _build_pipeline_request(
        self, record: RunRecord, payload: ClusterJobPayload
    ) -> EvidenceRequest:
        constraints = EvidenceConstraints(
            max_sentences_per_cluster=payload.params.max_sentences_per_cluster,
            max_total_sentences=min(
                payload.params.max_sentences_total, self.settings.max_total_sentences
            ),
            max_tokens_budget=self.settings.max_tokens_budget,
            dedup_threshold=self.settings.dedup_threshold,
            mmr_lambda=payload.params.mmr_lambda,
            hdbscan_min_cluster_size=payload.params.hdbscan_min_cluster_size
            or self.settings.default_hdbscan_min_cluster_size,
            hdbscan_min_samples=self.settings.default_hdbscan_min_samples,
            umap_n_components=payload.params.umap_n_components
            or self.settings.default_umap_n_components,
        )
        return EvidenceRequest(
            job_id=str(record.job_id),
            genre=record.genre,
            documents=payload.documents,
            constraints=constraints,
            metadata=payload.metadata,
        )

    def _persisted_clusters_from_response(
        self, response: EvidenceResponse
    ) -> list[PersistedCluster]:
        persisted: list[PersistedCluster] = []
        for cluster in response.clusters:
            sentences: list[PersistedSentence] = []
            evidence_rows: list[PersistedEvidence] = []
            for idx, sentence in enumerate(cluster.representatives):
                sentences.append(
                    PersistedSentence(
                        article_id=sentence.source.source_id,
                        paragraph_idx=sentence.source.paragraph_idx,
                        sentence_id=idx,
                        sentence_text=sentence.text,
                        lang=sentence.lang or "unknown",
                        score=max(0.0, 1.0 - idx * 0.05),
                    )
                )
                evidence_rows.append(
                    PersistedEvidence(
                        article_id=sentence.source.source_id,
                        title=None,
                        source_url=str(sentence.source.url) if sentence.source.url else None,
                        published_at=None,
                        lang=sentence.lang,
                        rank=idx,
                    )
                )
            stats: dict[str, Any] = {}
            if cluster.stats.avg_sim is not None:
                stats["avg_sim"] = cluster.stats.avg_sim
            if cluster.stats.token_count is not None:
                stats["token_count"] = cluster.stats.token_count
            persisted.append(
                PersistedCluster(
                    cluster_id=cluster.cluster_id,
                    size=cluster.size,
                    label=cluster.label.top_terms[0] if cluster.label.top_terms else None,
                    top_terms=cluster.label.top_terms,
                    stats=stats,
                    sentences=sentences,
                    evidence=evidence_rows,
                )
            )
        return persisted

    def _build_api_response(
        self,
        run_id: int,
        record: RunRecord,
        response: EvidenceResponse,
    ) -> ClusterJobResponse:
        clusters = [self._convert_cluster_to_api(cluster) for cluster in response.clusters]
        diagnostics = self._serialize_diagnostics(response)
        status = "partial" if response.diagnostics.partial else "succeeded"
        return ClusterJobResponse(
            run_id=run_id,
            job_id=str(record.job_id),
            genre=record.genre,
            status=status,
            cluster_count=len(clusters),
            clusters=clusters,
            diagnostics=diagnostics,
        )

    def _convert_cluster_to_api(self, cluster: EvidenceCluster) -> ClusterInfo:
        stats: dict[str, Any] = {}
        if cluster.stats.avg_sim is not None:
            stats["avg_sim"] = cluster.stats.avg_sim
        if cluster.stats.token_count is not None:
            stats["token_count"] = cluster.stats.token_count

        representatives = []
        for idx, sentence in enumerate(cluster.representatives):
            # Defensive filter: skip sentences shorter than 20 characters to prevent ValidationError
            # This should rarely trigger if upstream filters work correctly, but ensures fail-open behavior
            if not sentence.text or len(sentence.text) < _MIN_REPRESENTATIVE_TEXT_LENGTH:
                continue
            representatives.append(
                ClusterSentencePayload(
                    article_id=sentence.source.source_id,
                    paragraph_idx=sentence.source.paragraph_idx,
                    sentence_text=sentence.text,
                    lang=sentence.lang,
                    score=max(0.0, 1.0 - idx * 0.05),
                )
            )

        return ClusterInfo(
            cluster_id=cluster.cluster_id,
            size=cluster.size,
            label=cluster.label.top_terms[0] if cluster.label.top_terms else None,
            top_terms=cluster.label.top_terms,
            stats=stats,
            representatives=representatives,
        )

    def _serialize_diagnostics(self, response: EvidenceResponse) -> dict[str, Any]:
        diag = response.diagnostics
        vo = ClusterDiagnostics(
            dedup_pairs=diag.dedup_pairs,
            umap_used=diag.umap_used,
            partial=diag.partial,
            total_sentences=diag.total_sentences,
            embedding_ms=diag.embedding_ms,
            hdbscan_ms=diag.hdbscan_ms,
            noise_ratio=diag.noise_ratio,
            hdbscan=diag.hdbscan.model_dump() if diag.hdbscan is not None else None,
            dbcv_score=diag.dbcv_score,
            silhouette_score=diag.silhouette_score,
        )
        return vo.model_dump(mode="json", exclude_none=True)

    def _build_diagnostics_entries(self, response: EvidenceResponse) -> list[DiagnosticEntry]:
        diag = response.diagnostics
        entries: list[DiagnosticEntry] = []
        mapping = {
            "dedup_pairs": diag.dedup_pairs,
            "umap_used": diag.umap_used,
            "partial": diag.partial,
            "total_sentences": diag.total_sentences,
            "embedding_ms": diag.embedding_ms,
            "hdbscan_ms": diag.hdbscan_ms,
            "noise_ratio": diag.noise_ratio,
            "dbcv_score": diag.dbcv_score,
            "silhouette_score": diag.silhouette_score,
        }
        for key, value in mapping.items():
            if value is None:
                continue
            entries.append(DiagnosticEntry(metric=key, value=value))
        if diag.hdbscan is not None:
            entries.append(
                DiagnosticEntry(
                    metric="hdbscan_min_cluster_size", value=diag.hdbscan.min_cluster_size
                )
            )
            entries.append(
                DiagnosticEntry(metric="hdbscan_min_samples", value=diag.hdbscan.min_samples)
            )
        return entries

    def _compute_cluster_statistics(self, response: EvidenceResponse) -> dict[str, Any] | None:
        """Compute run-level statistics from cluster avg_sim values.

        Collects avg_sim from all clusters, filters out None values, and computes:
        - mean: average of all cluster avg_sim values
        - variance: population variance of cluster avg_sim values
        - p95: 95th percentile of cluster avg_sim values
        - max: maximum cluster avg_sim value
        - cluster_count: total number of clusters

        Returns:
            Dictionary with statistics, or None if no valid avg_sim values found.
        """
        sims: list[float] = [
            cluster.stats.avg_sim
            for cluster in response.clusters
            if cluster.stats.avg_sim is not None
        ]

        if not sims:
            return None

        cluster_count = len(sims)

        # Mean
        mean = sum(sims) / cluster_count

        # Population variance: sum((x - mean)^2) / n
        variance = sum((x - mean) ** 2 for x in sims) / cluster_count

        # Percentile calculation (p95)
        sorted_sims = sorted(sims)
        p95_idx = int(0.95 * (cluster_count - 1))
        if p95_idx >= cluster_count:
            p95_idx = cluster_count - 1
        p95 = sorted_sims[p95_idx]

        # Max
        max_sim = max(sims)

        return {
            "mean": mean,
            "variance": variance,
            "p95": p95,
            "max": max_sim,
            "cluster_count": cluster_count,
        }

    async def _handle_failure(self, run_id: int, message: str) -> None:
        async with self._session_factory() as session:
            dao = self._dao_factory(session)
            updated = await dao.mark_run_failure(run_id, "failed", message)
            await session.commit()
        if not updated:
            LOGGER.warning(
                "run.failure.skipped_not_running",
                run_id=run_id,
                error=message,
            )

    async def shutdown(self) -> None:
        """Cancel all pending tasks and wait for them to complete.

        This prevents memory leaks from orphaned asyncio tasks.
        """
        if not self._tasks:
            self._pipeline_executor.shutdown(wait=False, cancel_futures=True)
            return

        LOGGER.info("shutting down RunManager", pending_tasks=len(self._tasks))

        # Cancel all pending tasks
        for task in list(self._tasks):
            if not task.done():
                task.cancel()

        # Wait for tasks to complete (with timeout to prevent hanging)
        if self._tasks:
            try:
                await asyncio.wait_for(
                    asyncio.gather(*self._tasks, return_exceptions=True),  # pyrefly: ignore[bad-argument-type]
                    timeout=30.0,
                )
            except TimeoutError:
                LOGGER.warning(
                    "some tasks did not complete within timeout during shutdown",
                    pending_count=len([t for t in self._tasks if not t.done()]),
                )

        self._tasks.clear()
        self._pipeline_executor.shutdown(wait=False, cancel_futures=True)
        LOGGER.info("RunManager shutdown complete")


__all__ = [
    "ConcurrentRunError",
    "IdempotencyMismatchError",
    "RunManager",
    "RunSubmission",
]
