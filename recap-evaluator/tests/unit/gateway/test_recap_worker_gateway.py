"""Tests for RecapWorkerGateway error propagation."""

from __future__ import annotations

import httpx
import pytest

from recap_evaluator.config import Settings
from recap_evaluator.domain.models import GenreEvaluationError
from recap_evaluator.gateway.recap_worker_gateway import RecapWorkerGateway


def _make_settings() -> Settings:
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


class TestRecapWorkerGatewayErrors:
    async def test_methods_raise_on_http_503(self) -> None:
        def handler(request: httpx.Request) -> httpx.Response:
            return httpx.Response(503, text="down", request=request)

        async with httpx.AsyncClient(transport=httpx.MockTransport(handler)) as client:
            gw = RecapWorkerGateway(client=client, settings=_make_settings())
            with pytest.raises(GenreEvaluationError) as trigger_exc:
                await gw.trigger_genre_evaluation()
            assert isinstance(trigger_exc.value.__cause__, httpx.HTTPStatusError)
            with pytest.raises(GenreEvaluationError) as latest_exc:
                await gw.fetch_latest_genre_evaluation()
            assert isinstance(latest_exc.value.__cause__, httpx.HTTPStatusError)
            with pytest.raises(GenreEvaluationError) as by_id_exc:
                await gw.fetch_genre_evaluation_by_id("run-123")
            assert isinstance(by_id_exc.value.__cause__, httpx.HTTPStatusError)

    async def test_methods_raise_on_connect_error(self) -> None:
        def handler(request: httpx.Request) -> httpx.Response:
            msg = "connection refused"
            raise httpx.ConnectError(msg, request=request)

        async with httpx.AsyncClient(transport=httpx.MockTransport(handler)) as client:
            gw = RecapWorkerGateway(client=client, settings=_make_settings())
            with pytest.raises(GenreEvaluationError) as trigger_exc:
                await gw.trigger_genre_evaluation()
            assert isinstance(trigger_exc.value.__cause__, httpx.ConnectError)
            with pytest.raises(GenreEvaluationError) as latest_exc:
                await gw.fetch_latest_genre_evaluation()
            assert isinstance(latest_exc.value.__cause__, httpx.ConnectError)
            with pytest.raises(GenreEvaluationError) as by_id_exc:
                await gw.fetch_genre_evaluation_by_id("run-123")
            assert isinstance(by_id_exc.value.__cause__, httpx.ConnectError)

    async def test_get_methods_return_none_on_404(self) -> None:
        def handler(request: httpx.Request) -> httpx.Response:
            return httpx.Response(404, text="not found", request=request)

        async with httpx.AsyncClient(transport=httpx.MockTransport(handler)) as client:
            gw = RecapWorkerGateway(client=client, settings=_make_settings())
            assert await gw.fetch_latest_genre_evaluation() is None
            assert await gw.fetch_genre_evaluation_by_id("run-123") is None
