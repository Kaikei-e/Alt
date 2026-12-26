"""Run evaluation usecase — orchestrates full/individual evaluation runs."""

from datetime import UTC, datetime
from uuid import UUID, uuid4

import structlog

from recap_evaluator.domain.models import (
    AlertLevel,
    EvaluationRun,
    EvaluationType,
    GenreEvaluationError,
)
from recap_evaluator.evaluator.cluster_evaluator import ClusterEvaluator
from recap_evaluator.evaluator.genre_evaluator import GenreEvaluator
from recap_evaluator.evaluator.pipeline_evaluator import PipelineEvaluator
from recap_evaluator.evaluator.summary_evaluator import SummaryEvaluator
from recap_evaluator.port.database_port import DatabasePort
from recap_evaluator.usecase.alert_resolver import AlertResolver

logger = structlog.get_logger()


class RunEvaluationUsecase:
    """Orchestrates evaluation across all dimensions."""

    def __init__(
        self,
        genre_evaluator: GenreEvaluator,
        cluster_evaluator: ClusterEvaluator,
        summary_evaluator: SummaryEvaluator,
        pipeline_evaluator: PipelineEvaluator,
        db: DatabasePort,
    ) -> None:
        self._genre = genre_evaluator
        self._cluster = cluster_evaluator
        self._summary = summary_evaluator
        self._pipeline = pipeline_evaluator
        self._db = db

    async def execute(  # noqa: PLR0913, PLR0917 — public usecase entrypoint with per-dimension toggles
        self,
        window_days: int = 14,
        include_genre: bool = True,
        include_cluster: bool = True,
        include_summary: bool = True,
        include_pipeline: bool = True,
        sample_per_job: int = 3,
    ) -> EvaluationRun:
        evaluation_id = uuid4()
        created_at = datetime.now(UTC)

        logger.info(
            "Starting full evaluation",
            evaluation_id=str(evaluation_id),
            window_days=window_days,
        )

        jobs = await self._db.fetch_recent_jobs(days=window_days)
        job_ids = [job["job_id"] for job in jobs]

        run = EvaluationRun(
            evaluation_id=evaluation_id,
            evaluation_type=EvaluationType.FULL,
            job_ids=job_ids,
            created_at=created_at,
            window_days=window_days,
        )

        # Empty-window check before any evaluator work (handler returns 404).
        if not job_ids:
            logger.info(
                "No jobs found in evaluation window",
                evaluation_id=str(evaluation_id),
                window_days=window_days,
            )
            return run

        alert_levels: list[AlertLevel] = []

        if include_genre:
            try:
                genre_result = await self._genre.fetch_latest_evaluation()
            except GenreEvaluationError as e:
                logger.exception("genre_evaluation_failed", error=str(e))
                run.unmeasured_dimensions["genre"] = str(e)
                alert_levels.append(AlertLevel.WARN)
            else:
                if genre_result:
                    run.genre_metrics = genre_result
                    alert_levels.append(genre_result.alert_level)
                else:
                    run.unmeasured_dimensions["genre"] = "no_result"
                    alert_levels.append(AlertLevel.WARN)

        if include_cluster:
            run.cluster_metrics = await self._cluster.evaluate_batch(job_ids)
            if run.cluster_metrics:
                cluster_alerts = [m.alert_level for m in run.cluster_metrics.values()]
                alert_levels.append(AlertResolver.resolve(cluster_alerts))
            else:
                run.unmeasured_dimensions["cluster"] = "no_result"
                alert_levels.append(AlertLevel.WARN)

        if include_summary:
            await self._evaluate_summary_dimension(run, alert_levels, job_ids, sample_per_job)

        if include_pipeline:
            run.pipeline_metrics = await self._pipeline.evaluate_batch(
                job_ids, window_days=window_days
            )
            if run.pipeline_metrics:
                alert_levels.append(run.pipeline_metrics.alert_level)

        run.overall_alert_level = AlertResolver.resolve(alert_levels)

        metrics = run.to_metrics_dict()
        await self._db.save_evaluation_run(
            evaluation_id=run.evaluation_id,
            evaluation_type=run.evaluation_type.value,
            job_ids=run.job_ids,
            metrics=metrics,
            created_at=run.created_at,
        )

        logger.info(
            "Full evaluation completed",
            evaluation_id=str(evaluation_id),
            overall_alert_level=run.overall_alert_level.value,
        )

        return run

    async def _evaluate_summary_dimension(
        self,
        run: EvaluationRun,
        alert_levels: list[AlertLevel],
        job_ids: list[UUID],
        sample_per_job: int,
    ) -> None:
        run.summary_metrics = await self._summary.evaluate_batch(
            job_ids, sample_per_job=sample_per_job
        )
        if not run.summary_metrics:
            run.unmeasured_dimensions["summary"] = "no_result"
            alert_levels.append(AlertLevel.WARN)
            return
        if run.summary_metrics.unmeasured_output_count > 0:
            run.unmeasured_dimensions["summary"] = (
                f"outputs_without_evidence:{run.summary_metrics.unmeasured_output_count}"
            )
            alert_levels.append(AlertLevel.WARN)
        elif run.summary_metrics.sample_count == 0:
            run.unmeasured_dimensions["summary"] = "no_result"
            alert_levels.append(AlertLevel.WARN)
        alert_levels.append(run.summary_metrics.alert_level)
