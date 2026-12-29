"""The summarize endpoint over the real usecase and a recording model."""

from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from unittest.mock import AsyncMock, Mock

from fastapi import FastAPI
from fastapi.testclient import TestClient
from httpx import Response

from news_creator.config.config import NewsCreatorConfig
from news_creator.domain.models import LLMGenerateResponse
from news_creator.handler.summarize_handler import create_summarize_router
from news_creator.usecase.summarize_usecase import SummarizeUsecase

HIERARCHICAL_THRESHOLD = 5_000


class RecordingLLM:
    """Answers every generation with one text and records the prompts."""

    def __init__(self, answer: str) -> None:
        self.prompts: list[str] = []
        self.generate = AsyncMock(side_effect=self._stream)
        self.generate_raw = AsyncMock(side_effect=self._generate_raw)
        self._answer = LLMGenerateResponse(
            response=answer, model="test-model", done=True
        )

    async def _generate_raw(self, prompt: str, **_: object) -> LLMGenerateResponse:
        self.prompts.append(prompt)
        return self._answer

    async def _stream(
        self, prompt: str, **_: object
    ) -> AsyncIterator[LLMGenerateResponse]:
        self.prompts.append(prompt)

        async def chunks() -> AsyncIterator[LLMGenerateResponse]:
            yield self._answer

        return chunks()

    @asynccontextmanager
    async def hold_slot(
        self, *, is_high_priority: bool = False
    ) -> AsyncIterator[tuple[float, None, None]]:
        del is_high_priority
        yield 0.0, None, None


def post_summarize(llm: RecordingLLM, body: dict[str, object]) -> Response:
    """Post one summarize request for an article the fake model answers."""
    config = Mock(spec=NewsCreatorConfig)
    config.max_repetition_retries = 0
    config.repetition_threshold = 0.3
    config.summary_num_predict = 500
    config.summary_temperature = 0.5
    config.llm_repeat_penalty = 1.15
    config.llm_num_ctx = 8192
    config.hierarchical_single_article_threshold = HIERARCHICAL_THRESHOLD
    config.hierarchical_single_article_chunk_size = 3_000
    config.hierarchical_token_budget_percent = 75
    app = FastAPI()
    app.include_router(
        create_summarize_router(SummarizeUsecase(config=config, llm_provider=llm))
    )
    return TestClient(app).post(
        "/api/v1/summarize", json={"article_id": "art-1", **body}
    )
