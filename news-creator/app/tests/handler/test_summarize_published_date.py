"""The published date a caller sends must reach the summary prompt on every path."""

from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from http import HTTPStatus
from unittest.mock import AsyncMock, Mock

import pytest
from fastapi import FastAPI
from fastapi.testclient import TestClient

from news_creator.config.config import NewsCreatorConfig
from news_creator.domain.models import LLMGenerateResponse
from news_creator.handler.summarize_handler import create_summarize_router
from news_creator.usecase.summarize_usecase import SummarizeUsecase

_SUMMARY = "市議会は図書館の新設を承認した。"
_HIERARCHICAL_THRESHOLD = 5_000


def _response(text: str = _SUMMARY) -> LLMGenerateResponse:
    return LLMGenerateResponse(response=text, model="test-model", done=True)


class _FakeLLM:
    """Records the prompt of every generation."""

    def __init__(self) -> None:
        self.prompts: list[str] = []
        self.generate = AsyncMock(side_effect=self._stream)
        self.generate_raw = AsyncMock(side_effect=self._generate_raw)

    async def _generate_raw(self, prompt: str, **_: object) -> LLMGenerateResponse:
        self.prompts.append(prompt)
        return _response()

    async def _stream(
        self, prompt: str, **_: object
    ) -> AsyncIterator[LLMGenerateResponse]:
        self.prompts.append(prompt)

        async def chunks() -> AsyncIterator[LLMGenerateResponse]:
            yield _response()

        return chunks()

    @asynccontextmanager
    async def hold_slot(
        self, *, is_high_priority: bool = False
    ) -> AsyncIterator[tuple[float, None, None]]:
        del is_high_priority
        yield 0.0, None, None


def _summarize(body: dict[str, object]) -> str:
    """Post one summarize request and return the prompt that wrote the summary."""
    config = Mock(spec=NewsCreatorConfig)
    config.max_repetition_retries = 0
    config.repetition_threshold = 0.3
    config.summary_num_predict = 500
    config.summary_temperature = 0.5
    config.llm_repeat_penalty = 1.15
    config.llm_num_ctx = 8192
    config.hierarchical_single_article_threshold = _HIERARCHICAL_THRESHOLD
    config.hierarchical_single_article_chunk_size = 3_000
    config.hierarchical_token_budget_percent = 75
    llm = _FakeLLM()
    app = FastAPI()
    app.include_router(
        create_summarize_router(SummarizeUsecase(config=config, llm_provider=llm))
    )

    response = TestClient(app).post(
        "/api/v1/summarize", json={"article_id": "art-1", **body}
    )

    assert response.status_code == HTTPStatus.OK, response.text
    return llm.prompts[-1]


_PATHS = pytest.mark.parametrize(
    "path",
    [
        pytest.param({"content": "The council approved it. " * 6}, id="short"),
        pytest.param({"content": "The council approved it. " * 60}, id="normal"),
        pytest.param(
            {"content": "The council approved it. " * 60, "stream": True}, id="stream"
        ),
        pytest.param(
            {"content": "x" * (_HIERARCHICAL_THRESHOLD + 1)}, id="hierarchical"
        ),
    ],
)


@_PATHS
def test_prompt_carries_the_published_date_in_japan_time(
    path: dict[str, object],
) -> None:
    prompt = _summarize({**path, "published_at": "2026-03-25T16:30:00Z"})

    assert prompt.count("Published: 2026-03-26\n") == 1
    assert "Current Date" not in prompt


@_PATHS
def test_prompt_has_no_date_line_when_the_date_is_unknown(
    path: dict[str, object],
) -> None:
    prompt = _summarize(path)

    assert "Published: " not in prompt
    assert "Current Date" not in prompt
    assert "None" not in prompt


def test_date_line_follows_the_static_instructions() -> None:
    """Two articles must share the prompt up to the date, so the prefix stays cached."""
    body = "The council approved it. " * 60
    first = _summarize({"content": body, "published_at": "2026-03-25T00:00:00Z"})
    second = _summarize({"content": body, "published_at": "2026-04-01T00:00:00Z"})

    shared = first[: first.index("Published: 2026-03-25")]
    assert second.startswith(shared)
    assert "ARTICLE TO SUMMARIZE:" in shared
