"""Tests for PostgresGateway."""

import json
from datetime import UTC, datetime
from unittest.mock import AsyncMock, MagicMock
from uuid import uuid4

import pytest

from recap_evaluator.gateway.postgres_gateway import (
    PostgresGateway,
    register_jsonb_codec,
)

EXPECTED_WINDOW_DAYS = 7
EXPECTED_STAGE_LOGS_FOR_JOB_1 = 2
EXPECTED_TOTAL_ARTICLES_FETCHED = 100


@pytest.fixture
def mock_pool() -> tuple[MagicMock, AsyncMock]:
    """Mock asyncpg pool — acquire() returns sync context manager wrapping async conn."""
    pool = MagicMock()
    conn = AsyncMock()
    cm = AsyncMock()
    cm.__aenter__.return_value = conn
    cm.__aexit__.return_value = False
    pool.acquire.return_value = cm
    return pool, conn


class TestPostgresGateway:
    def test_init_stores_pool(self) -> None:
        pool = AsyncMock()
        gw = PostgresGateway(pool)
        assert gw._pool is pool

    async def test_fetch_recent_jobs_uses_parameterized_query(
        self, mock_pool: tuple[MagicMock, AsyncMock]
    ) -> None:
        pool, conn = mock_pool
        conn.fetch.return_value = []
        gw = PostgresGateway(pool)

        result = await gw.fetch_recent_jobs(days=7, status="completed")

        conn.fetch.assert_called_once()
        call_args = conn.fetch.call_args
        # Verify parameterized query: days and status as separate params
        assert call_args[0][1] == EXPECTED_WINDOW_DAYS  # days parameter
        assert call_args[0][2] == "completed"  # status parameter
        # Verify no string interpolation in query
        assert "%s" not in call_args[0][0]
        assert "make_interval" in call_args[0][0]
        assert result == []

    async def test_fetch_job_articles_returns_full_html_without_left_truncation(
        self, mock_pool: tuple[MagicMock, AsyncMock]
    ) -> None:
        pool, conn = mock_pool
        conn.fetch.return_value = []
        gw = PostgresGateway(pool)

        await gw.fetch_job_articles(uuid4())

        query = conn.fetch.call_args[0][0]
        assert "fulltext_html" in query
        assert "LEFT(fulltext_html" not in query

    async def test_fetch_genre_evidence_articles_queries_latest_succeeded_run_by_rank(
        self, mock_pool: tuple[MagicMock, AsyncMock]
    ) -> None:
        pool, conn = mock_pool
        conn.fetch.return_value = [
            {
                "article_id": "art-1",
                "title": "Evidence 1",
                "fulltext_html": "<p>Body 1</p>",
            }
        ]
        gw = PostgresGateway(pool)
        job_id = uuid4()

        result = await gw.fetch_genre_evidence_articles(job_id, "ai", limit=5)

        conn.fetch.assert_called_once()
        query, *params = conn.fetch.call_args[0]
        assert params == [job_id, "ai", 5]
        assert "recap_subworker_runs" in query
        assert "status = 'succeeded'" in query
        assert "ORDER BY started_at DESC" in query
        assert "recap_subworker_clusters" in query
        assert "recap_cluster_evidence" in query
        assert "recap_job_articles" in query
        assert "ce.rank" in query
        assert "LIMIT $3" in query
        assert "LEFT(fulltext_html" not in query
        assert "published_at" not in query
        assert "source_url" not in query
        assert "lang_hint" not in query
        assert result == [
            {
                "article_id": "art-1",
                "title": "Evidence 1",
                "fulltext_html": "<p>Body 1</p>",
            }
        ]

    async def test_fetch_stage_logs_batch_groups_by_job_id(
        self, mock_pool: tuple[MagicMock, AsyncMock]
    ) -> None:
        pool, conn = mock_pool
        job_id_1 = uuid4()
        job_id_2 = uuid4()
        conn.fetch.return_value = [
            {
                "job_id": job_id_1,
                "stage": "preprocess",
                "status": "completed",
                "started_at": None,
                "finished_at": None,
                "message": None,
            },
            {
                "job_id": job_id_1,
                "stage": "classify",
                "status": "completed",
                "started_at": None,
                "finished_at": None,
                "message": None,
            },
            {
                "job_id": job_id_2,
                "stage": "preprocess",
                "status": "completed",
                "started_at": None,
                "finished_at": None,
                "message": None,
            },
        ]
        gw = PostgresGateway(pool)

        result = await gw.fetch_stage_logs_batch([job_id_1, job_id_2])

        assert len(result[job_id_1]) == EXPECTED_STAGE_LOGS_FOR_JOB_1
        assert len(result[job_id_2]) == 1
        query = conn.fetch.call_args[0][0]
        assert "ANY($1)" in query

    async def test_fetch_preprocess_metrics_batch(
        self, mock_pool: tuple[MagicMock, AsyncMock]
    ) -> None:
        pool, conn = mock_pool
        job_id = uuid4()
        conn.fetch.return_value = [
            {
                "job_id": job_id,
                "total_articles_fetched": 100,
                "articles_processed": 95,
                "articles_dropped_empty": 5,
                "total_characters": 500000,
                "avg_chars_per_article": 5263,
                "languages_detected": {},
            },
        ]
        gw = PostgresGateway(pool)

        result = await gw.fetch_preprocess_metrics_batch([job_id])

        assert job_id in result
        assert result[job_id]["total_articles_fetched"] == EXPECTED_TOTAL_ARTICLES_FETCHED

    async def test_fetch_evaluation_by_id_returns_none_when_not_found(
        self, mock_pool: tuple[MagicMock, AsyncMock]
    ) -> None:
        pool, conn = mock_pool
        conn.fetchrow.return_value = None
        gw = PostgresGateway(pool)

        result = await gw.fetch_evaluation_by_id(uuid4())

        assert result is None

    async def test_fetch_evaluation_by_id_returns_dict(
        self, mock_pool: tuple[MagicMock, AsyncMock]
    ) -> None:
        pool, conn = mock_pool
        eval_id = uuid4()
        conn.fetchrow.return_value = {
            "evaluation_id": eval_id,
            "evaluation_type": "full",
            "job_ids": [],
            "metrics": {},
            "created_at": datetime(2025, 1, 1, tzinfo=UTC),
        }
        gw = PostgresGateway(pool)

        result = await gw.fetch_evaluation_by_id(eval_id)

        assert result is not None
        assert result["evaluation_id"] == eval_id

    async def test_save_evaluation_run(self, mock_pool: tuple[MagicMock, AsyncMock]) -> None:
        pool, conn = mock_pool
        gw = PostgresGateway(pool)
        eval_id = uuid4()
        job_id = uuid4()
        created_at = datetime(2025, 1, 1, tzinfo=UTC)
        metrics = {"test": True}

        await gw.save_evaluation_run(
            evaluation_id=eval_id,
            evaluation_type="full",
            job_ids=[job_id],
            metrics=metrics,
            created_at=created_at,
        )

        conn.execute.assert_called_once()
        # Positional params must reach the query in the exact order the
        # $1..$5 placeholders expect — a swapped/dropped argument here would
        # silently write the wrong column (e.g. job_ids into metrics).
        query, *params = conn.execute.call_args[0]
        assert "INSERT INTO recap_evaluation_runs" in query
        assert params == [eval_id, "full", [job_id], metrics, created_at]


class TestRegisterJsonbCodec:
    """Without this codec, asyncpg cannot encode a Python dict to a JSONB
    column — every save_evaluation_run call raises `DataError`. This is
    passed as `init=` to asyncpg.create_pool (see main.py)."""

    async def test_registers_jsonb_and_json_codecs(self) -> None:
        conn = AsyncMock()

        await register_jsonb_codec(conn)

        registered_types = {
            call.args[0]: call.kwargs for call in conn.set_type_codec.call_args_list
        }
        assert set(registered_types) == {"jsonb", "json"}
        for kwargs in registered_types.values():
            assert kwargs["schema"] == "pg_catalog"
            assert kwargs["encoder"] is json.dumps
            assert kwargs["decoder"] is json.loads

    async def test_codec_encoder_and_decoder_round_trip_a_dict(self) -> None:
        conn = AsyncMock()
        await register_jsonb_codec(conn)

        _, jsonb_kwargs = conn.set_type_codec.call_args_list[0]
        encoder = jsonb_kwargs["encoder"]
        decoder = jsonb_kwargs["decoder"]

        payload = {"fallback_rate": 0.12, "nested": {"ok": True}}
        assert decoder(encoder(payload)) == payload
