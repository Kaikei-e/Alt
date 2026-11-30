"""news-creator rerank gateway — RelevanceScorerPort over ``POST /v1/rerank``."""

from __future__ import annotations

import asyncio
import math
from typing import TYPE_CHECKING

import httpx

from acolyte.port.relevance_scorer import RelevanceScoringError

if TYPE_CHECKING:
    from acolyte.config.settings import Settings


class NewsCreatorRerankGateway:
    """Cross-encoder scoring in small sequential batches, one request at a time per process.

    The endpoint computes on a single CPU thread and keeps going after a client times
    out, so overlapping requests from concurrent runs would stack up on the server. The
    slot is taken before the request, which means the per-request timeout does not
    include the wait for it.
    """

    def __init__(
        self,
        http_client: httpx.AsyncClient,
        *,
        url: str,
        batch_size: int,
        timeout_s: float,
        max_concurrency: int,
    ) -> None:
        self._client = http_client
        self._endpoint = f"{url}/v1/rerank"
        self._batch_size = batch_size
        self._timeout = httpx.Timeout(timeout_s)
        self._slots = asyncio.Semaphore(max_concurrency)

    @classmethod
    def from_settings(cls, http_client: httpx.AsyncClient, settings: Settings) -> NewsCreatorRerankGateway:
        return cls(
            http_client,
            url=settings.rerank_url,
            batch_size=settings.rerank_batch_size,
            timeout_s=settings.rerank_timeout_s,
            max_concurrency=settings.rerank_max_concurrency,
        )

    async def score(self, query: str, candidates: list[str]) -> list[float]:
        scores: list[float] = []
        for start in range(0, len(candidates), self._batch_size):
            scores.extend(await self._score_batch(query, candidates[start : start + self._batch_size]))
        return scores

    async def _score_batch(self, query: str, batch: list[str]) -> list[float]:
        async with self._slots:
            try:
                response = await self._client.post(
                    self._endpoint, json={"query": query, "candidates": batch}, timeout=self._timeout
                )
                response.raise_for_status()
                results = response.json()["results"]
            except httpx.HTTPStatusError as exc:
                raise RelevanceScoringError.status(exc.response.status_code) from exc
            except (httpx.HTTPError, ValueError, KeyError, TypeError) as exc:
                raise RelevanceScoringError(exc) from exc
        if not isinstance(results, list):
            raise RelevanceScoringError.malformed(results)

        by_index: dict[int, float] = {}
        for item in results:
            try:
                index, score = item["index"], float(item["score"])
            except (KeyError, TypeError, ValueError) as exc:
                raise RelevanceScoringError.malformed(item) from exc
            if not isinstance(index, int) or not 0 <= index < len(batch) or index in by_index:
                raise RelevanceScoringError.bad_index(index, len(batch))
            if not math.isfinite(score) or not 0.0 <= score <= 1.0:
                raise RelevanceScoringError.bad_score(score)
            by_index[index] = score
        if len(by_index) != len(batch):
            raise RelevanceScoringError.count_mismatch(len(by_index), len(batch))
        return [by_index[i] for i in range(len(batch))]
