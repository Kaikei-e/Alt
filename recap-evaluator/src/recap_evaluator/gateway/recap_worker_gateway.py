"""Recap-Worker API gateway — implements RecapWorkerPort."""

from typing import Any

import httpx
import structlog

from recap_evaluator.config import Settings
from recap_evaluator.domain.models import GenreEvaluationError

logger = structlog.get_logger()

_NOT_FOUND_STATUS = 404


class RecapWorkerGateway:
    """HTTP client for recap-worker API."""

    def __init__(self, client: httpx.AsyncClient, settings: Settings) -> None:
        self._client = client
        self._base_url = settings.recap_worker_url

    async def trigger_genre_evaluation(self) -> dict[str, Any] | None:
        try:
            response = await self._client.post(
                f"{self._base_url}/v1/evaluation/genres",
                json={},  # recap-worker answers 415 to a request without a JSON body
            )
            response.raise_for_status()
            return response.json()
        except httpx.HTTPStatusError as e:
            logger.exception(
                "Failed to trigger genre evaluation",
                status_code=e.response.status_code,
            )
            msg = f"HTTP {e.response.status_code}"
            raise GenreEvaluationError(msg) from e
        except (httpx.RequestError, ValueError) as e:
            logger.exception("Genre evaluation request failed")
            msg = f"{type(e).__name__}: {e}"
            raise GenreEvaluationError(msg) from e

    async def fetch_latest_genre_evaluation(self) -> dict[str, Any] | None:
        try:
            response = await self._client.get(
                f"{self._base_url}/v1/evaluation/genres/latest",
            )
            if response.status_code == _NOT_FOUND_STATUS:
                logger.info("No latest genre evaluation found")
                return None
            response.raise_for_status()
            return response.json()
        except httpx.HTTPStatusError as e:
            logger.exception(
                "Failed to fetch genre evaluation",
                status_code=e.response.status_code,
            )
            msg = f"HTTP {e.response.status_code}"
            raise GenreEvaluationError(msg) from e
        except (httpx.RequestError, ValueError) as e:
            logger.exception("Genre evaluation fetch failed")
            msg = f"{type(e).__name__}: {e}"
            raise GenreEvaluationError(msg) from e

    async def fetch_genre_evaluation_by_id(self, run_id: str) -> dict[str, Any] | None:
        try:
            response = await self._client.get(
                f"{self._base_url}/v1/evaluation/genres/{run_id}",
            )
            if response.status_code == _NOT_FOUND_STATUS:
                logger.info("Genre evaluation not found", run_id=run_id)
                return None
            response.raise_for_status()
            return response.json()
        except httpx.HTTPStatusError as e:
            logger.exception(
                "Failed to fetch genre evaluation",
                run_id=run_id,
                status_code=e.response.status_code,
            )
            msg = f"HTTP {e.response.status_code}"
            raise GenreEvaluationError(msg) from e
        except (httpx.RequestError, ValueError) as e:
            logger.exception("Genre evaluation fetch failed", run_id=run_id)
            msg = f"{type(e).__name__}: {e}"
            raise GenreEvaluationError(msg) from e
