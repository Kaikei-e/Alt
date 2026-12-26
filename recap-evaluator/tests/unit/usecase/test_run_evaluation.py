"""Tests for RunEvaluationUsecase."""

from typing import Any
from unittest.mock import AsyncMock
from uuid import uuid4

import httpx
import pytest

from recap_evaluator.config import AlertThresholds, Settings
from recap_evaluator.domain.models import (
    AlertLevel,
    ClusterMetrics,
    EvaluationType,
    GenreEvaluationResult,
    PipelineMetrics,
    SummaryMetrics,
)
from recap_evaluator.evaluator.genre_evaluator import GenreEvaluator
from recap_evaluator.gateway.recap_worker_gateway import RecapWorkerGateway
from recap_evaluator.usecase.run_evaluation import RunEvaluationUsecase
from tests.fixtures.job_data import SAMPLE_JOB, SAMPLE_JOB_2


@pytest.fixture
def mock_genre_eval() -> AsyncMock:
    m = AsyncMock()
    m.fetch_latest_evaluation.return_value = GenreEvaluationResult(
        macro_f1=0.82, alert_level=AlertLevel.OK
    )
    return m


@pytest.fixture
def mock_cluster_eval() -> AsyncMock:
    m = AsyncMock()
    m.evaluate_batch.return_value = {
        "technology": ClusterMetrics(num_clusters=5, alert_level=AlertLevel.OK)
    }
    return m


@pytest.fixture
def mock_summary_eval() -> AsyncMock:
    m = AsyncMock()
    m.evaluate_batch.return_value = SummaryMetrics(
        sample_count=1,
        success_count=1,
        overall_quality_score=0.7,
        alert_level=AlertLevel.OK,
    )
    return m


@pytest.fixture
def mock_pipeline_eval() -> AsyncMock:
    m = AsyncMock()
    m.evaluate_batch.return_value = PipelineMetrics(success_rate=0.95, alert_level=AlertLevel.OK)
    return m


@pytest.fixture
def run_evaluation_uc(
    mock_genre_eval: AsyncMock,
    mock_cluster_eval: AsyncMock,
    mock_summary_eval: AsyncMock,
    mock_pipeline_eval: AsyncMock,
    mock_db: AsyncMock,
) -> RunEvaluationUsecase:
    return RunEvaluationUsecase(
        genre_evaluator=mock_genre_eval,
        cluster_evaluator=mock_cluster_eval,
        summary_evaluator=mock_summary_eval,
        pipeline_evaluator=mock_pipeline_eval,
        db=mock_db,
    )


class TestRunEvaluationUsecase:
    async def test_execute_full_evaluation(
        self, run_evaluation_uc: RunEvaluationUsecase, mock_db: AsyncMock
    ) -> None:
        expected_jobs = [SAMPLE_JOB, SAMPLE_JOB_2]
        mock_db.fetch_recent_jobs.return_value = expected_jobs

        run = await run_evaluation_uc.execute(window_days=7)

        assert run.evaluation_type == EvaluationType.FULL
        assert len(run.job_ids) == len(expected_jobs)
        assert run.genre_metrics is not None
        assert run.summary_metrics is not None
        assert run.pipeline_metrics is not None
        assert run.overall_alert_level == AlertLevel.OK
        mock_db.save_evaluation_run.assert_called_once()

    async def test_execute_saves_metrics_structure(
        self, run_evaluation_uc: RunEvaluationUsecase, mock_db: AsyncMock
    ) -> None:
        mock_db.fetch_recent_jobs.return_value = [SAMPLE_JOB]

        await run_evaluation_uc.execute(window_days=7)

        call_kwargs = mock_db.save_evaluation_run.call_args
        metrics = call_kwargs.kwargs["metrics"]
        assert "overall_alert_level" in metrics
        assert "genre" in metrics
        assert "summary" in metrics
        assert "pipeline" in metrics

    async def test_execute_no_jobs_found(
        self,
        run_evaluation_uc: RunEvaluationUsecase,
        mock_db: AsyncMock,
        mock_genre_eval: AsyncMock,
        mock_summary_eval: AsyncMock,
    ) -> None:
        mock_db.fetch_recent_jobs.return_value = []

        run = await run_evaluation_uc.execute()

        assert run.job_ids == []
        assert run.cluster_metrics == {}
        mock_db.save_evaluation_run.assert_not_called()
        mock_genre_eval.fetch_latest_evaluation.assert_not_called()
        mock_summary_eval.evaluate_batch.assert_not_called()

    async def test_execute_propagates_critical_alert(
        self,
        mock_genre_eval: AsyncMock,
        mock_cluster_eval: AsyncMock,
        mock_summary_eval: AsyncMock,
        mock_pipeline_eval: AsyncMock,
        mock_db: AsyncMock,
    ) -> None:
        mock_pipeline_eval.evaluate_batch.return_value = PipelineMetrics(
            success_rate=0.5, alert_level=AlertLevel.CRITICAL
        )

        uc = RunEvaluationUsecase(
            mock_genre_eval,
            mock_cluster_eval,
            mock_summary_eval,
            mock_pipeline_eval,
            mock_db,
        )
        mock_db.fetch_recent_jobs.return_value = [SAMPLE_JOB]
        run = await uc.execute()

        assert run.overall_alert_level == AlertLevel.CRITICAL

    async def test_cluster_critical_propagates_to_overall(
        self,
        mock_genre_eval: AsyncMock,
        mock_cluster_eval: AsyncMock,
        mock_summary_eval: AsyncMock,
        mock_pipeline_eval: AsyncMock,
        mock_db: AsyncMock,
    ) -> None:
        mock_cluster_eval.evaluate_batch.return_value = {
            "technology": ClusterMetrics(silhouette_score=0.05, alert_level=AlertLevel.CRITICAL),
        }
        uc = RunEvaluationUsecase(
            mock_genre_eval,
            mock_cluster_eval,
            mock_summary_eval,
            mock_pipeline_eval,
            mock_db,
        )
        mock_db.fetch_recent_jobs.return_value = [SAMPLE_JOB]
        run = await uc.execute()

        assert run.overall_alert_level == AlertLevel.CRITICAL

    async def test_execute_exclude_dimensions(
        self, run_evaluation_uc: RunEvaluationUsecase, mock_db: AsyncMock
    ) -> None:
        mock_db.fetch_recent_jobs.return_value = [SAMPLE_JOB]

        run = await run_evaluation_uc.execute(
            include_genre=False,
            include_cluster=False,
            include_summary=False,
            include_pipeline=False,
        )

        assert run.genre_metrics is None
        assert run.summary_metrics is None
        assert run.pipeline_metrics is None


def _make_worker_settings() -> Settings:
    return Settings(
        recap_db_dsn="postgres://test:test@localhost:5432/test",
        ollama_url="http://localhost:11434",
        ollama_model="test-model",
        ollama_timeout=10,
        ollama_concurrency=2,
        recap_worker_url="http://recap-worker.test:8081",
        evaluation_window_days=7,
        geval_sample_size=5,
        enable_scheduler=False,
        evaluation_thread_pool_size=2,
        cors_allowed_origins=["http://localhost:3000"],
        log_level="DEBUG",
        log_format="console",
    )


def _make_worker_db() -> AsyncMock:
    db = AsyncMock()
    db.fetch_recent_jobs.return_value = [{"job_id": uuid4()}]
    db.save_evaluation_run.return_value = None
    return db


def _build_genre_usecase(
    transport: httpx.AsyncBaseTransport,
    db: AsyncMock,
) -> tuple[RunEvaluationUsecase, httpx.AsyncClient]:
    client = httpx.AsyncClient(transport=transport)
    gateway = RecapWorkerGateway(client=client, settings=_make_worker_settings())
    genre_eval = GenreEvaluator(
        recap_worker=gateway,
        db=db,
        thresholds=AlertThresholds(),
    )
    uc = RunEvaluationUsecase(
        genre_evaluator=genre_eval,
        cluster_evaluator=AsyncMock(),
        summary_evaluator=AsyncMock(),
        pipeline_evaluator=AsyncMock(),
        db=db,
    )
    return uc, client


class TestRunEvaluationGenreErrors:
    async def test_healthy_low_f1_saves_critical(self) -> None:
        def handler(request: httpx.Request) -> httpx.Response:
            assert request.url.path == "/v1/evaluation/genres/latest"
            return httpx.Response(
                200,
                json={
                    "run": {
                        "macro_precision": 0.2,
                        "macro_recall": 0.2,
                        "macro_f1": 0.2,
                        "micro_precision": 0.2,
                        "micro_recall": 0.2,
                        "micro_f1": 0.2,
                        "weighted_f1": 0.2,
                        "total_items": 10,
                    },
                    "metrics": [],
                },
            )

        db = _make_worker_db()
        uc, client = _build_genre_usecase(httpx.MockTransport(handler), db)
        async with client:
            run = await uc.execute(
                window_days=7,
                include_genre=True,
                include_cluster=False,
                include_summary=False,
                include_pipeline=False,
            )

        assert run.genre_metrics is not None
        assert run.overall_alert_level == AlertLevel.CRITICAL
        saved_metrics: dict[str, Any] = db.save_evaluation_run.call_args.kwargs["metrics"]
        assert saved_metrics["overall_alert_level"] == "critical"
        assert "unmeasured_dimensions" not in saved_metrics

    async def test_recap_worker_connect_error_saves_warn_with_reason(self) -> None:
        def handler(request: httpx.Request) -> httpx.Response:
            msg = "connection refused"
            raise httpx.ConnectError(msg, request=request)

        db = _make_worker_db()
        uc, client = _build_genre_usecase(httpx.MockTransport(handler), db)
        async with client:
            run = await uc.execute(
                window_days=7,
                include_genre=True,
                include_cluster=False,
                include_summary=False,
                include_pipeline=False,
            )

        saved_metrics: dict[str, Any] = db.save_evaluation_run.call_args.kwargs["metrics"]
        assert run.overall_alert_level == AlertLevel.WARN
        assert saved_metrics["overall_alert_level"] == "warn"
        assert "genre" in saved_metrics["unmeasured_dimensions"]

    async def test_recap_worker_503_saves_warn_with_reason(self) -> None:
        def handler(request: httpx.Request) -> httpx.Response:
            return httpx.Response(503, text="service unavailable", request=request)

        db = _make_worker_db()
        uc, client = _build_genre_usecase(httpx.MockTransport(handler), db)
        async with client:
            run = await uc.execute(
                window_days=7,
                include_genre=True,
                include_cluster=False,
                include_summary=False,
                include_pipeline=False,
            )

        saved_metrics: dict[str, Any] = db.save_evaluation_run.call_args.kwargs["metrics"]
        assert run.overall_alert_level == AlertLevel.WARN
        assert saved_metrics["overall_alert_level"] == "warn"
        assert "genre" in saved_metrics["unmeasured_dimensions"]

    async def test_recap_worker_404_saves_warn_with_no_result_reason(self) -> None:
        def handler(request: httpx.Request) -> httpx.Response:
            return httpx.Response(404, text="not found", request=request)

        db = _make_worker_db()
        uc, client = _build_genre_usecase(httpx.MockTransport(handler), db)
        async with client:
            run = await uc.execute(
                window_days=7,
                include_genre=True,
                include_cluster=False,
                include_summary=False,
                include_pipeline=False,
            )

        saved_metrics: dict[str, Any] = db.save_evaluation_run.call_args.kwargs["metrics"]
        assert run.overall_alert_level == AlertLevel.WARN
        assert saved_metrics["overall_alert_level"] == "warn"
        assert saved_metrics["unmeasured_dimensions"]["genre"] == "no_result"

    async def test_outputs_without_evidence_record_unmeasured_summary_and_warn(self) -> None:
        db = _make_worker_db()
        summary_eval = AsyncMock()
        summary_eval.evaluate_batch.return_value = SummaryMetrics(
            sample_count=0,
            success_count=0,
            unmeasured_output_count=3,
            alert_level=AlertLevel.WARN,
        )
        uc = RunEvaluationUsecase(
            genre_evaluator=AsyncMock(),
            cluster_evaluator=AsyncMock(),
            summary_evaluator=summary_eval,
            pipeline_evaluator=AsyncMock(),
            db=db,
        )

        run = await uc.execute(
            window_days=7,
            include_genre=False,
            include_cluster=False,
            include_summary=True,
            include_pipeline=False,
        )

        saved_metrics: dict[str, Any] = db.save_evaluation_run.call_args.kwargs["metrics"]
        assert run.overall_alert_level == AlertLevel.WARN
        assert saved_metrics["overall_alert_level"] == "warn"
        assert saved_metrics["unmeasured_dimensions"]["summary"] == "outputs_without_evidence:3"

    async def test_partial_missing_evidence_records_count_and_prevents_ok(self) -> None:
        db = _make_worker_db()
        summary_eval = AsyncMock()
        summary_eval.evaluate_batch.return_value = SummaryMetrics(
            sample_count=2,
            success_count=2,
            overall_quality_score=0.8,
            unmeasured_output_count=1,
            alert_level=AlertLevel.OK,
        )
        uc = RunEvaluationUsecase(
            genre_evaluator=AsyncMock(),
            cluster_evaluator=AsyncMock(),
            summary_evaluator=summary_eval,
            pipeline_evaluator=AsyncMock(),
            db=db,
        )

        run = await uc.execute(
            window_days=7,
            include_genre=False,
            include_cluster=False,
            include_summary=True,
            include_pipeline=False,
        )

        saved_metrics: dict[str, Any] = db.save_evaluation_run.call_args.kwargs["metrics"]
        assert run.overall_alert_level == AlertLevel.WARN
        assert saved_metrics["overall_alert_level"] == "warn"
        assert saved_metrics["unmeasured_dimensions"]["summary"] == "outputs_without_evidence:1"


class TestRunEvaluationUnmeasuredDimensions:
    async def test_empty_cluster_metrics_records_unmeasured_and_warns(
        self,
        run_evaluation_uc: RunEvaluationUsecase,
        mock_cluster_eval: AsyncMock,
        mock_db: AsyncMock,
    ) -> None:
        mock_db.fetch_recent_jobs.return_value = [SAMPLE_JOB]
        mock_cluster_eval.evaluate_batch.return_value = {}

        run = await run_evaluation_uc.execute(window_days=7)

        saved_metrics: dict[str, Any] = mock_db.save_evaluation_run.call_args.kwargs["metrics"]
        assert run.overall_alert_level == AlertLevel.WARN
        assert saved_metrics["overall_alert_level"] == "warn"
        assert saved_metrics["unmeasured_dimensions"]["cluster"] == "no_result"

    async def test_zero_sample_summary_records_unmeasured_and_warns(
        self,
        run_evaluation_uc: RunEvaluationUsecase,
        mock_summary_eval: AsyncMock,
        mock_db: AsyncMock,
    ) -> None:
        mock_db.fetch_recent_jobs.return_value = [SAMPLE_JOB]
        mock_summary_eval.evaluate_batch.return_value = SummaryMetrics(
            sample_count=0,
            success_count=0,
            unmeasured_output_count=0,
            alert_level=AlertLevel.OK,
        )

        run = await run_evaluation_uc.execute(window_days=7)

        saved_metrics: dict[str, Any] = mock_db.save_evaluation_run.call_args.kwargs["metrics"]
        assert run.overall_alert_level == AlertLevel.WARN
        assert saved_metrics["overall_alert_level"] == "warn"
        assert saved_metrics["unmeasured_dimensions"]["summary"] == "no_result"

    @pytest.mark.parametrize(
        "disabled_flag",
        ["include_genre", "include_cluster", "include_summary", "include_pipeline"],
    )
    async def test_caller_disabled_dimension_still_ends_ok(
        self,
        run_evaluation_uc: RunEvaluationUsecase,
        mock_cluster_eval: AsyncMock,
        mock_db: AsyncMock,
        disabled_flag: str,
    ) -> None:
        mock_db.fetch_recent_jobs.return_value = [SAMPLE_JOB]
        if disabled_flag == "include_cluster":
            mock_cluster_eval.evaluate_batch.return_value = {}

        flags = {
            "include_genre": True,
            "include_cluster": True,
            "include_summary": True,
            "include_pipeline": True,
        }
        flags[disabled_flag] = False

        run = await run_evaluation_uc.execute(window_days=7, **flags)

        saved_metrics: dict[str, Any] = mock_db.save_evaluation_run.call_args.kwargs["metrics"]
        assert run.overall_alert_level == AlertLevel.OK
        assert saved_metrics["overall_alert_level"] == "ok"
        assert "unmeasured_dimensions" not in saved_metrics
