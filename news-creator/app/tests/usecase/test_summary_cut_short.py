"""Tests for summaries that a limit or a runaway model would leave broken."""

import logging
from collections.abc import AsyncIterator, Sequence
from contextlib import asynccontextmanager
from unittest.mock import AsyncMock, Mock

import pytest

from news_creator.domain.models import LLMGenerateResponse
from news_creator.usecase.summarize_usecase import SummarizeUsecase

_ARTICLE = "A" * 1_500
_FINISHED = "自治体は新しい案内所を開いた。来月から予約を受け付ける。"
_TOO_LONG = "".join(f"第{i}の項目では{i * 7}件の結果を示す。" for i in range(1, 160))


def _config(**overrides: int) -> Mock:
    values = {
        "max_repetition_retries": 2,
        "repetition_threshold": 0.3,
        "summary_num_predict": 500,
        "summary_temperature": 0.5,
        "llm_repeat_penalty": 1.15,
        "llm_num_ctx": 8192,
        "hierarchical_single_article_threshold": 20_000,
        "hierarchical_single_article_chunk_size": 6_000,
        "hierarchical_token_budget_percent": 75,
    }
    return Mock(**(values | overrides))


def _response(text: str, done_reason: str = "stop") -> LLMGenerateResponse:
    return LLMGenerateResponse(
        response=text, model="test-model", done=True, done_reason=done_reason
    )


async def _summarize(
    responses: Sequence[LLMGenerateResponse], **overrides: int
) -> tuple[str, AsyncMock]:
    @asynccontextmanager
    async def hold_slot(
        is_high_priority: bool = False,
    ) -> AsyncIterator[tuple[float, None, None]]:
        yield 0.0, None, None

    provider = Mock()
    provider.hold_slot = hold_slot
    provider.generate_raw = AsyncMock(side_effect=responses)
    usecase = SummarizeUsecase(config=_config(**overrides), llm_provider=provider)
    summary, _ = await usecase.generate_summary("art-1", _ARTICLE)
    return summary, provider.generate_raw


@pytest.mark.asyncio
async def test_summary_over_the_limit_ends_with_a_whole_sentence() -> None:
    summary, _ = await _summarize([_response(_TOO_LONG)])

    assert 1_950 < len(summary) <= 2_000
    assert summary.endswith("件の結果を示す。")
    assert _TOO_LONG.startswith(summary)


@pytest.mark.asyncio
async def test_hierarchical_summary_over_the_limit_ends_with_a_whole_sentence() -> None:
    summary, _ = await _summarize(
        [_response(_FINISHED), _response(_TOO_LONG)],
        hierarchical_single_article_threshold=1_000,
    )

    assert 1_950 < len(summary) <= 2_000
    assert summary.endswith("件の結果を示す。")


@pytest.mark.asyncio
async def test_summary_the_model_could_not_finish_drops_the_half_sentence(
    caplog: pytest.LogCaptureFixture,
) -> None:
    with caplog.at_level(logging.INFO):
        summary, _ = await _summarize(
            [_response(_FINISHED + "窓口では五か国", done_reason="length")]
        )

    assert summary == _FINISHED
    assert "done_reason=length" in caplog.text


@pytest.mark.asyncio
async def test_finished_summary_without_a_full_stop_is_left_alone() -> None:
    unpunctuated = _FINISHED + "問い合わせは窓口まで"
    summary, _ = await _summarize([_response(unpunctuated)])

    assert summary == unpunctuated


@pytest.mark.asyncio
async def test_unfinished_text_without_any_sentence_is_kept() -> None:
    words = "見出しだけが並び文にならない出力"
    summary, _ = await _summarize([_response(words, done_reason="length")])

    assert summary == words


@pytest.mark.asyncio
async def test_repeated_japanese_sentence_is_generated_again() -> None:
    runaway = "開発を続けていると発表した。" * 30
    summary, generate = await _summarize([_response(runaway), _response(_FINISHED)])

    assert summary == _FINISHED
    assert generate.await_count == 2
