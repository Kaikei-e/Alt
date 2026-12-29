"""Tests for translate handler - REST/SSE endpoint /api/v1/translate."""

import importlib
from collections.abc import AsyncIterator
from http import HTTPStatus
from unittest.mock import AsyncMock, Mock

from fastapi import FastAPI
from fastapi.testclient import TestClient

import news_creator.handler.translate_handler as mod
from news_creator.domain.errors import PreemptedException, QueueFullError
from news_creator.domain.models import StreamSignal, TranslationMetadata
from news_creator.usecase.translate_usecase import TranslateUsecase


def _make_client(mock_usecase: Mock) -> TestClient:
    importlib.reload(mod)
    app = FastAPI()
    router = mod.create_translate_router(mock_usecase)
    app.include_router(router)
    return TestClient(app)


def _make_mock_usecase(
    return_value: tuple[str, TranslationMetadata] | None = None,
    side_effect: Exception | None = None,
) -> Mock:
    mock = Mock(spec=TranslateUsecase)
    if side_effect:
        mock.translate = AsyncMock(side_effect=side_effect)
    else:
        mock.translate = AsyncMock(
            return_value=return_value
            or (
                "テスト翻訳結果です。",
                TranslationMetadata(
                    model="gemma4-e4b-12k",
                    is_cached=False,
                    prompt_tokens=100,
                    completion_tokens=40,
                    total_duration_ms=420.0,
                ),
            )
        )
    return mock


def test_translate_returns_200_on_sync_success() -> None:
    mock_usecase = _make_mock_usecase()
    client = _make_client(mock_usecase)

    response = client.post(
        "/api/v1/translate",
        json={
            "article_id": "art-123",
            "content": "This is a test English article body.",
            "target_language": "ja",
            "stream": False,
        },
    )

    assert response.status_code == HTTPStatus.OK
    data = response.json()
    assert data["success"] is True
    assert data["article_id"] == "art-123"
    assert data["translation"] == "テスト翻訳結果です。"
    assert data["target_language"] == "ja"
    assert data["model"] == "gemma4-e4b-12k"
    assert data["is_cached"] is False


def test_translate_streams_sse_chunks() -> None:
    async def ok_stream(*_args: object, **_kwargs: object) -> AsyncIterator[str]:
        yield "こんにちは"
        yield "世界。"

    mock_usecase = _make_mock_usecase()
    mock_usecase.translate_stream = ok_stream
    client = _make_client(mock_usecase)

    response = client.post(
        "/api/v1/translate",
        json={
            "article_id": "art-stream",
            "content": "Hello world in English.",
            "target_language": "ja",
            "stream": True,
        },
    )

    assert response.status_code == HTTPStatus.OK
    assert response.headers["content-type"].startswith("text/event-stream")
    assert (
        "こんにちは" in response.text
        or "\\u3053\\u3093\\u306b\\u3061\\u306f" in response.text
    )


def test_translate_stream_reports_a_partial_translation_outside_the_text() -> None:
    mock_usecase = _make_mock_usecase()

    async def _partial_stream(*_args: object, **_kwargs: object) -> AsyncIterator[str]:
        yield "truncated"
        yield StreamSignal.TRUNCATED

    mock_usecase.translate_stream = _partial_stream
    client = _make_client(mock_usecase)

    response = client.post(
        "/api/v1/translate",
        json={
            "article_id": "art-123",
            "content": "This is a test English article body.",
            "target_language": "ja",
            "stream": True,
        },
    )

    assert response.status_code == HTTPStatus.OK
    assert response.text == 'data: "truncated"\n\nevent: truncated\ndata: ""\n\n'


def test_translate_returns_429_when_queue_full() -> None:
    mock_usecase = _make_mock_usecase(side_effect=QueueFullError("queue full"))
    client = _make_client(mock_usecase)

    response = client.post(
        "/api/v1/translate",
        json={
            "article_id": "art-429",
            "content": "Article content when queue is saturated.",
            "stream": False,
        },
    )

    assert response.status_code == HTTPStatus.TOO_MANY_REQUESTS
    assert response.headers.get("Retry-After") == "30"
    assert "queue full" in response.json()["error"]


def test_translate_rejects_short_content_with_400() -> None:
    mock_usecase = _make_mock_usecase()
    client = _make_client(mock_usecase)

    response = client.post(
        "/api/v1/translate",
        json={"article_id": "art-short", "content": "hi", "stream": False},
    )

    assert response.status_code == HTTPStatus.BAD_REQUEST


def test_translate_rejects_disallowed_target_language_with_422() -> None:
    mock_usecase = _make_mock_usecase()
    client = _make_client(mock_usecase)

    response = client.post(
        "/api/v1/translate",
        json={
            "article_id": "art-bad-lang",
            "content": "Valid English article content.",
            "target_language": "de",
            "stream": False,
        },
    )

    assert response.status_code == HTTPStatus.UNPROCESSABLE_ENTITY


def test_translate_errors_do_not_leak_internal_details() -> None:
    internal_detail = "internal-ollama-host:11435/upstream-path"
    mock_usecase = _make_mock_usecase(side_effect=RuntimeError(internal_detail))
    client = _make_client(mock_usecase)

    response = client.post(
        "/api/v1/translate",
        json={
            "article_id": "art-502",
            "content": "Article body that triggers upstream error.",
            "stream": False,
        },
    )

    assert response.status_code == HTTPStatus.BAD_GATEWAY
    assert response.json()["detail"] == "Upstream service error"
    assert internal_detail not in response.text


def test_translate_preempted_returns_502() -> None:
    mock_usecase = _make_mock_usecase(side_effect=PreemptedException("preempted"))
    client = _make_client(mock_usecase)

    response = client.post(
        "/api/v1/translate",
        json={
            "article_id": "art-preempt",
            "content": "Article body preempted by higher priority.",
            "stream": False,
        },
    )

    assert response.status_code == HTTPStatus.BAD_GATEWAY


def test_translate_stream_error_emits_safe_sse_error() -> None:
    internal_detail = "Ollama panic at /app/internal/runner.py:99"

    async def failing_stream(*_args: object, **_kwargs: object) -> AsyncIterator[str]:
        raise RuntimeError(internal_detail)
        yield ""  # pragma: no cover

    mock_usecase = _make_mock_usecase()
    mock_usecase.translate_stream = failing_stream
    client = _make_client(mock_usecase)

    response = client.post(
        "/api/v1/translate",
        json={
            "article_id": "art-stream-err",
            "content": "Article content triggering streaming error.",
            "stream": True,
        },
    )

    assert response.status_code == HTTPStatus.OK
    assert internal_detail not in response.text
    assert "translation generation failed" in response.text
