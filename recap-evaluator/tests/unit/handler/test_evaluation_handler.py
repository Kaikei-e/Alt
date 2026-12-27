"""Tests for evaluation handler."""

from datetime import UTC, datetime
from http import HTTPStatus
from unittest.mock import AsyncMock
from uuid import uuid4

import pytest
from fastapi import FastAPI
from fastapi.testclient import TestClient

from recap_evaluator.domain.models import (
    AlertLevel,
    EvaluationRun,
    EvaluationType,
    GenreEvaluationError,
    GenreEvaluationResult,
    SummaryMetrics,
)
from recap_evaluator.handler.evaluation_handler import router


@pytest.fixture
def app() -> FastAPI:
    app = FastAPI()
    app.include_router(router)

    # Mock usecases on app.state
    app.state.run_evaluation = AsyncMock()
    app.state.get_metrics = AsyncMock()
    app.state.genre_evaluator = AsyncMock()
    app.state.cluster_evaluator = AsyncMock()
    app.state.summary_evaluator = AsyncMock()
    app.state.db = AsyncMock()

    return app


@pytest.fixture
def client(app: FastAPI) -> TestClient:
    return TestClient(app)


class TestRunFullEvaluation:
    def test_returns_evaluation_run(self, client: TestClient, app: FastAPI) -> None:
        eval_id = uuid4()
        app.state.run_evaluation.execute.return_value = EvaluationRun(
            evaluation_id=eval_id,
            evaluation_type=EvaluationType.FULL,
            job_ids=[uuid4()],
            created_at=datetime(2025, 1, 1, tzinfo=UTC),
            window_days=7,
            overall_alert_level=AlertLevel.OK,
        )

        resp = client.post("/api/v1/evaluations/run", json={"window_days": 7})

        assert resp.status_code == HTTPStatus.OK
        data = resp.json()
        assert data["evaluation_type"] == "full"
        assert data["overall_alert_level"] == "ok"

    def test_returns_404_when_no_jobs(self, client: TestClient, app: FastAPI) -> None:
        app.state.run_evaluation.execute.return_value = EvaluationRun(
            evaluation_id=uuid4(),
            evaluation_type=EvaluationType.FULL,
            job_ids=[],
            created_at=datetime(2025, 1, 1, tzinfo=UTC),
            window_days=7,
        )

        resp = client.post("/api/v1/evaluations/run", json={"window_days": 7})

        assert resp.status_code == HTTPStatus.NOT_FOUND

    @pytest.mark.parametrize("invalid_days", [0, -5, 91, 365])
    def test_rejects_out_of_range_window_days(self, client: TestClient, invalid_days: int) -> None:
        for endpoint in (
            "/api/v1/evaluations/run",
            "/api/v1/evaluations/cluster",
            "/api/v1/evaluations/summary",
        ):
            resp = client.post(endpoint, json={"window_days": invalid_days})
            assert resp.status_code == HTTPStatus.UNPROCESSABLE_ENTITY


class TestGetEvaluation:
    def test_returns_evaluation_by_id(self, client: TestClient, app: FastAPI) -> None:
        eval_id = uuid4()
        app.state.get_metrics.get_evaluation_by_id.return_value = {
            "evaluation_id": eval_id,
            "evaluation_type": "full",
            "job_ids": [uuid4()],
            "created_at": datetime(2025, 1, 1, tzinfo=UTC),
            "metrics": {"window_days": 7, "overall_alert_level": "ok"},
        }

        resp = client.get(f"/api/v1/evaluations/{eval_id}")

        assert resp.status_code == HTTPStatus.OK

    def test_returns_404_when_not_found(self, client: TestClient, app: FastAPI) -> None:
        app.state.get_metrics.get_evaluation_by_id.return_value = None

        resp = client.get(f"/api/v1/evaluations/{uuid4()}")

        assert resp.status_code == HTTPStatus.NOT_FOUND


class TestListEvaluations:
    def test_returns_empty_list(self, client: TestClient, app: FastAPI) -> None:
        app.state.get_metrics.get_evaluation_history.return_value = []

        resp = client.get("/api/v1/evaluations")

        assert resp.status_code == HTTPStatus.OK
        data = resp.json()
        assert data["total"] == 0
        assert data["evaluations"] == []

    def test_includes_unmeasured_dimensions_from_stored_metrics(
        self, client: TestClient, app: FastAPI
    ) -> None:
        app.state.get_metrics.get_evaluation_history.return_value = [
            {
                "evaluation_id": uuid4(),
                "evaluation_type": "full",
                "job_ids": [uuid4()],
                "created_at": datetime(2025, 1, 1, tzinfo=UTC),
                "metrics": {
                    "window_days": 7,
                    "overall_alert_level": "warn",
                    "unmeasured_dimensions": {"genre": "HTTP 503"},
                },
            }
        ]

        resp = client.get("/api/v1/evaluations")

        assert resp.status_code == HTTPStatus.OK
        assert resp.json()["evaluations"][0]["unmeasured_dimensions"] == {"genre": "HTTP 503"}


class TestGenreEvaluationEndpoint:
    def test_returns_503_when_fetch_raises_upstream_error(
        self, client: TestClient, app: FastAPI
    ) -> None:
        app.state.genre_evaluator.fetch_latest_evaluation.side_effect = GenreEvaluationError(
            "HTTP 503"
        )

        resp = client.post("/api/v1/evaluations/genre", json={"trigger_new": False})

        assert resp.status_code == HTTPStatus.SERVICE_UNAVAILABLE

    def test_returns_503_when_trigger_raises_upstream_error(
        self, client: TestClient, app: FastAPI
    ) -> None:
        app.state.genre_evaluator.trigger_evaluation.side_effect = GenreEvaluationError(
            "ConnectError: refused"
        )

        resp = client.post("/api/v1/evaluations/genre", json={"trigger_new": True})

        assert resp.status_code == HTTPStatus.SERVICE_UNAVAILABLE

    def test_returns_genre_evaluation_when_upstream_answers(
        self, client: TestClient, app: FastAPI
    ) -> None:
        app.state.genre_evaluator.fetch_latest_evaluation.return_value = GenreEvaluationResult(
            macro_f1=0.82,
            total_samples=20,
            alert_level=AlertLevel.OK,
        )

        resp = client.post("/api/v1/evaluations/genre", json={"trigger_new": False})

        assert resp.status_code == HTTPStatus.OK
        assert resp.json()["macro_f1"] == pytest.approx(0.82)
        assert resp.json()["alert_level"] == "ok"


class TestUnmeasuredResponseFields:
    def test_run_endpoint_returns_unmeasured_dimensions_and_count(
        self, client: TestClient, app: FastAPI
    ) -> None:
        expected_unmeasured_count = 3
        app.state.run_evaluation.execute.return_value = EvaluationRun(
            evaluation_id=uuid4(),
            evaluation_type=EvaluationType.FULL,
            job_ids=[uuid4()],
            created_at=datetime(2025, 1, 1, tzinfo=UTC),
            window_days=7,
            overall_alert_level=AlertLevel.WARN,
            summary_metrics=SummaryMetrics(
                sample_count=1,
                success_count=1,
                unmeasured_output_count=expected_unmeasured_count,
                alert_level=AlertLevel.WARN,
            ),
            unmeasured_dimensions={
                "genre": "HTTP 503",
                "summary": "outputs_without_evidence:3",
            },
        )

        resp = client.post("/api/v1/evaluations/run", json={"window_days": 7})

        assert resp.status_code == HTTPStatus.OK
        data = resp.json()
        assert data["unmeasured_dimensions"] == {
            "genre": "HTTP 503",
            "summary": "outputs_without_evidence:3",
        }
        assert data["summary_metrics"]["unmeasured_output_count"] == expected_unmeasured_count

    def test_run_endpoint_returns_empty_unmeasured_fields_when_measured(
        self, client: TestClient, app: FastAPI
    ) -> None:
        app.state.run_evaluation.execute.return_value = EvaluationRun(
            evaluation_id=uuid4(),
            evaluation_type=EvaluationType.FULL,
            job_ids=[uuid4()],
            created_at=datetime(2025, 1, 1, tzinfo=UTC),
            window_days=7,
            overall_alert_level=AlertLevel.OK,
            summary_metrics=SummaryMetrics(
                sample_count=1,
                success_count=1,
                unmeasured_output_count=0,
                alert_level=AlertLevel.OK,
            ),
        )

        resp = client.post("/api/v1/evaluations/run", json={"window_days": 7})

        assert resp.status_code == HTTPStatus.OK
        data = resp.json()
        assert data["unmeasured_dimensions"] == {}
        assert data["summary_metrics"]["unmeasured_output_count"] == 0

    def test_get_evaluation_returns_unmeasured_dimensions(
        self, client: TestClient, app: FastAPI
    ) -> None:
        eval_id = uuid4()
        app.state.get_metrics.get_evaluation_by_id.return_value = {
            "evaluation_id": eval_id,
            "evaluation_type": "full",
            "job_ids": [uuid4()],
            "created_at": datetime(2025, 1, 1, tzinfo=UTC),
            "metrics": {
                "window_days": 7,
                "overall_alert_level": "warn",
                "unmeasured_dimensions": {"cluster": "no_result"},
            },
        }

        resp = client.get(f"/api/v1/evaluations/{eval_id}")

        assert resp.status_code == HTTPStatus.OK
        assert resp.json()["unmeasured_dimensions"] == {"cluster": "no_result"}

    def test_summary_endpoint_returns_unmeasured_output_count(
        self, client: TestClient, app: FastAPI
    ) -> None:
        expected_unmeasured_count = 2
        app.state.db.fetch_recent_jobs.return_value = [{"job_id": uuid4()}]
        app.state.summary_evaluator.evaluate_batch.return_value = SummaryMetrics(
            sample_count=0,
            success_count=0,
            unmeasured_output_count=expected_unmeasured_count,
            alert_level=AlertLevel.WARN,
        )

        resp = client.post("/api/v1/evaluations/summary", json={"window_days": 7})

        assert resp.status_code == HTTPStatus.OK
        assert resp.json()["unmeasured_output_count"] == expected_unmeasured_count
