"""Consumer contract tests for recap-evaluator → recap-worker.

The real gateway and evaluator make each request and read each answer, so the
pact holds the fields recap-evaluator uses and nothing else.

Run with:
    cd recap-evaluator && uv run pytest tests/contract/ -v --no-cov
"""

from pathlib import Path
from types import SimpleNamespace
from typing import Any
from unittest.mock import AsyncMock

import httpx
from pact import Pact

from recap_evaluator.config import AlertThresholds
from recap_evaluator.domain.models import AlertLevel, GenreEvaluationResult
from recap_evaluator.evaluator.genre_evaluator import GenreEvaluator
from recap_evaluator.gateway.recap_worker_gateway import RecapWorkerGateway

PACT_DIR = Path(__file__).resolve().parent.parent.parent.parent / "pacts"
RUN_ID = "5f0c1f52-6f0b-4c43-9a55-0c2f3f1f7a11"
MACRO_F1 = 0.82
TOTAL_ITEMS = 88
STORED_EVALUATION: dict[str, Any] = {
    "run": {
        "total_items": TOTAL_ITEMS,
        "macro_precision": 0.85,
        "macro_recall": 0.8,
        "macro_f1": MACRO_F1,
        "micro_precision": 0.88,
        "micro_recall": 0.83,
        "micro_f1": 0.855,
        "weighted_f1": 0.84,
    },
    "metrics": [
        {
            "genre": "technology",
            "tp": 50,
            "fp": 5,
            "fn_count": 3,
            "precision": 0.91,
            "recall": 0.94,
            "f1_score": 0.92,
        }
    ],
}


def _new_pact() -> Pact:
    return Pact("recap-evaluator", "recap-worker")


def _evaluator(client: httpx.AsyncClient, url: str) -> GenreEvaluator:
    gateway = RecapWorkerGateway(client, SimpleNamespace(recap_worker_url=url))  # type: ignore[arg-type]
    return GenreEvaluator(gateway, AsyncMock(), AlertThresholds())


def _assert_stored_evaluation(result: GenreEvaluationResult | None) -> None:
    assert result is not None
    assert result.macro_f1 == MACRO_F1
    assert result.alert_level is AlertLevel.OK
    assert result.total_samples == TOTAL_ITEMS
    assert [m.genre for m in result.per_genre_metrics] == ["technology"]


async def test_trigger_genre_evaluation() -> None:
    """Verify contract for POST /v1/evaluation/genres."""
    pact = _new_pact()
    (
        pact.upon_receiving("a trigger genre evaluation request")
        .given("the recap-worker is ready for evaluation")
        .with_request("POST", "/v1/evaluation/genres")
        .with_body({}, "application/json")
        .will_respond_with(200)
        .with_body({"run_id": RUN_ID}, "application/json")
    )

    with pact.serve() as srv:
        async with httpx.AsyncClient() as client:
            answer = await _evaluator(client, str(srv.url)).trigger_evaluation()
        assert answer == {"run_id": RUN_ID}

    pact.write_file(str(PACT_DIR))


async def test_fetch_latest_genre_evaluation() -> None:
    """Verify contract for GET /v1/evaluation/genres/latest."""
    pact = _new_pact()
    (
        pact.upon_receiving("a request for the latest genre evaluation")
        .given("a completed genre evaluation exists")
        .with_request("GET", "/v1/evaluation/genres/latest")
        .will_respond_with(200)
        .with_body(STORED_EVALUATION, "application/json")
    )

    with pact.serve() as srv:
        async with httpx.AsyncClient() as client:
            _assert_stored_evaluation(
                await _evaluator(client, str(srv.url)).fetch_latest_evaluation()
            )

    pact.write_file(str(PACT_DIR))


async def test_fetch_genre_evaluation_by_id() -> None:
    """Verify contract for GET /v1/evaluation/genres/{run_id}."""
    pact = _new_pact()
    (
        pact.upon_receiving("a request for a genre evaluation by run_id")
        .given("a completed genre evaluation exists")
        .with_request("GET", f"/v1/evaluation/genres/{RUN_ID}")
        .will_respond_with(200)
        .with_body(STORED_EVALUATION, "application/json")
    )

    with pact.serve() as srv:
        async with httpx.AsyncClient() as client:
            _assert_stored_evaluation(
                await _evaluator(client, str(srv.url)).fetch_evaluation_by_id(RUN_ID)
            )

    pact.write_file(str(PACT_DIR))
