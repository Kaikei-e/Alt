"""Get metrics usecase — retrieves latest metrics and trends."""

from collections.abc import Callable
from datetime import datetime, timedelta
from typing import Any
from uuid import UUID

import structlog

from recap_evaluator.config import AlertThresholds
from recap_evaluator.domain.models import GenreEvaluationError
from recap_evaluator.evaluator.cluster_evaluator import ClusterEvaluator
from recap_evaluator.evaluator.genre_evaluator import GenreEvaluator
from recap_evaluator.evaluator.pipeline_evaluator import PipelineEvaluator
from recap_evaluator.port.database_port import DatabasePort

logger = structlog.get_logger()


def _avg_cluster_silhouette(metrics: dict[str, Any]) -> float | None:
    cluster = metrics.get("cluster")
    if not cluster:
        return None
    scores = [
        g["silhouette_score"] for g in cluster.values() if g.get("silhouette_score") is not None
    ]
    return sum(scores) / len(scores) if scores else None


_MIN_TREND_POINTS = 2

# Key metrics to extract from saved evaluation JSONB
_TREND_METRICS: dict[str, Callable[[dict[str, Any]], float | None]] = {
    "genre_macro_f1": lambda m: m.get("genre", {}).get("macro_f1"),
    "cluster_avg_silhouette": _avg_cluster_silhouette,
    "pipeline_success_rate": lambda m: m.get("pipeline", {}).get("success_rate"),
    "overall_quality_score": lambda m: m.get("summary", {}).get("overall_quality_score"),
}


class GetMetricsUsecase:
    """Retrieves latest metrics and evaluation history."""

    def __init__(
        self,
        genre_evaluator: GenreEvaluator,
        cluster_evaluator: ClusterEvaluator,
        pipeline_evaluator: PipelineEvaluator,
        db: DatabasePort,
        thresholds: AlertThresholds,
    ) -> None:
        self._genre = genre_evaluator
        self._cluster = cluster_evaluator
        self._pipeline = pipeline_evaluator
        self._db = db
        self._thresholds = thresholds

    async def get_latest(self) -> dict[str, Any]:
        """Get latest metrics summary across all dimensions."""
        result: dict = {}

        genre_result = None
        try:
            genre_result = await self._genre.fetch_latest_evaluation()
        except GenreEvaluationError as e:
            logger.warning("genre_evaluation_fetch_failed", error=str(e))
        if genre_result:
            result["genre_macro_f1"] = genre_result.macro_f1
            result["genre_alert_level"] = genre_result.alert_level.value

        window_days = 7
        jobs = await self._db.fetch_recent_jobs(days=window_days)
        if jobs:
            job_ids = [job["job_id"] for job in jobs]

            cluster_results = await self._cluster.evaluate_batch(job_ids[:5])
            if cluster_results:
                # silhouette_score is None when evaluate_job had no
                # embeddings to compute it from — exclude those genres
                # rather than averaging in a phantom 0.0 (always-critical).
                sil_values = [
                    m.silhouette_score
                    for m in cluster_results.values()
                    if m.silhouette_score is not None
                ]
                if sil_values:
                    avg_silhouette = sum(sil_values) / len(sil_values)
                    result["cluster_avg_silhouette"] = avg_silhouette
                    warn = self._thresholds.get_warn("clustering_silhouette")
                    critical = self._thresholds.get_critical("clustering_silhouette")
                    if critical is not None and avg_silhouette < critical:
                        result["cluster_alert_level"] = "critical"
                    elif warn is not None and avg_silhouette < warn:
                        result["cluster_alert_level"] = "warn"
                    else:
                        result["cluster_alert_level"] = "ok"

            pipeline_result = await self._pipeline.evaluate_batch(job_ids, window_days=window_days)
            result["pipeline_success_rate"] = pipeline_result.success_rate
            result["pipeline_alert_level"] = pipeline_result.alert_level.value

            result["last_evaluation_at"] = jobs[0]["kicked_at"]

        return result

    async def get_evaluation_by_id(self, evaluation_id: UUID) -> dict[str, Any] | None:
        """Get a specific evaluation by ID."""
        return await self._db.fetch_evaluation_by_id(evaluation_id)

    async def get_evaluation_history(
        self, evaluation_type: str | None = None, limit: int = 30
    ) -> list[dict[str, Any]]:
        """Get evaluation run history."""
        return await self._db.fetch_evaluation_history(evaluation_type=evaluation_type, limit=limit)

    async def get_trends(self, window_days: int = 30) -> list[dict[str, Any]]:
        """Get metric trends from saved evaluation history."""
        history = await self._db.fetch_evaluation_history(limit=window_days)

        if not history:
            return []

        # Build time-series for each key metric
        trends: list[dict[str, Any]] = []
        for metric_name, extractor in _TREND_METRICS.items():
            data_points: list[dict[str, Any]] = []
            for record in reversed(history):  # oldest first
                metrics = record.get("metrics")
                if not metrics or not isinstance(metrics, dict):
                    continue
                value = extractor(metrics)
                if value is not None:
                    data_points.append(
                        {
                            "timestamp": record["created_at"],
                            "value": value,
                        }
                    )

            if not data_points:
                continue

            current = data_points[-1]["value"]
            change_7d = self._compute_change(data_points, 7, current)
            change_30d = self._compute_change(data_points, 30, current)

            trends.append(
                {
                    "metric_name": metric_name,
                    "data_points": data_points,
                    "current_value": current,
                    "change_7d": change_7d,
                    "change_30d": change_30d,
                }
            )

        return trends

    @staticmethod
    def _compute_change(
        data_points: list[dict[str, Any]], days: int, current: float
    ) -> float | None:
        """Compute relative change over the given window."""
        if len(data_points) < _MIN_TREND_POINTS:
            return None

        now = data_points[-1]["timestamp"]
        if isinstance(now, str):
            return None

        cutoff = now - timedelta(days=days)
        # Find the oldest point within the window
        for point in data_points:
            ts = point["timestamp"]
            if isinstance(ts, datetime) and ts >= cutoff:
                old_value = point["value"]
                if old_value == 0:
                    return None
                return (current - old_value) / abs(old_value)
        return None
