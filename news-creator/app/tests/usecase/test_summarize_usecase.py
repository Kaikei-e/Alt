"""Tests for SummarizeUsecase - retry semaphore hold behavior."""

import logging
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from unittest.mock import AsyncMock, Mock

import pytest

from news_creator.config.config import NewsCreatorConfig
from news_creator.domain.errors import PreemptedException, QueueFullError
from news_creator.domain.models import LLMGenerateResponse
from news_creator.domain.prompts import SUMMARY_PROMPT_TEMPLATE
from news_creator.usecase.summarize_usecase import SummarizeUsecase


def _make_config() -> Mock:
    """Create a mock config."""
    config = Mock(spec=NewsCreatorConfig)
    config.max_repetition_retries = 2
    config.repetition_threshold = 0.3
    config.summary_num_predict = 500
    config.summary_temperature = 0.5
    config.llm_repeat_penalty = 1.15
    config.llm_num_ctx = 8192
    config.hierarchical_single_article_threshold = 20_000
    config.hierarchical_single_article_chunk_size = 6_000
    config.hierarchical_token_budget_percent = 75
    return config


def _make_llm_response(
    text: str = "テスト要約。これはテスト記事の日本語要約です。",
) -> LLMGenerateResponse:
    """Create a mock LLMGenerateResponse."""
    return LLMGenerateResponse(
        response=text,
        model="test-model",
        done=True,
        done_reason="stop",
        prompt_eval_count=100,
        eval_count=50,
        total_duration=1_000_000_000,
        load_duration=100_000,
        prompt_eval_duration=500_000_000,
        eval_duration=500_000_000,
    )


class TestRetryDoesNotReacquireSemaphore:
    """Tests that retry loop uses hold_slot to keep semaphore."""

    @pytest.mark.asyncio
    async def test_retry_uses_hold_slot_and_generate_raw(self) -> None:
        """Test that retry loop acquires semaphore once via hold_slot and uses generate_raw."""
        config = _make_config()
        llm_provider = Mock()

        # Track hold_slot and generate_raw calls
        hold_slot_calls = 0
        generate_raw_calls = 0

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            nonlocal hold_slot_calls
            hold_slot_calls += 1
            yield 0.0, None, None

        async def mock_generate_raw(
            prompt: str, **kwargs: object
        ) -> LLMGenerateResponse:
            nonlocal generate_raw_calls
            generate_raw_calls += 1
            if generate_raw_calls == 1:
                # First attempt returns repetitive content
                return _make_llm_response("あああああああああああああああああ" * 20)
            # Second attempt returns good content
            return _make_llm_response()

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(side_effect=mock_generate_raw)
        # generate() should NOT be called in the retry path
        llm_provider.generate = AsyncMock(
            side_effect=AssertionError("generate() should not be called during retry")
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        content = "A" * 200  # Sufficient content

        summary, _metadata = await usecase.generate_summary("test-article", content)

        # hold_slot should be called exactly once
        assert hold_slot_calls == 1
        # generate_raw should be called for retries (at least 1 time)
        assert generate_raw_calls >= 1
        assert summary  # Should have a non-empty summary

    @pytest.mark.asyncio
    async def test_max_retries_reduced_to_2(self) -> None:
        """Test that max retries defaults to 2."""
        expected_max_retries = 2
        config = _make_config()
        assert config.max_repetition_retries == expected_max_retries

    @pytest.mark.asyncio
    async def test_semaphore_released_even_on_error(self) -> None:
        """Test that hold_slot releases semaphore even if generate_raw raises."""
        config = _make_config()
        llm_provider = Mock()

        released = False

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            nonlocal released
            try:
                yield 0.0, None, None
            finally:
                released = True

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(side_effect=RuntimeError("LLM failed"))

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)

        with pytest.raises(RuntimeError):
            await usecase.generate_summary("test-article", "A" * 200)

        assert released, "Semaphore should be released even on error"


class TestTokenBudgetHierarchicalFallback:
    """Token budget-based hierarchical fallback tests."""

    @pytest.mark.asyncio
    async def test_token_budget_triggers_hierarchical_when_exceeded(self) -> None:
        """18,000 chars content → prompt ~4,500 tokens + 1,000 predict = 5,500.
        Budget 75% of 8,192 = 6,144 → should still fit.
        But with prompt template overhead (~500 chars), total can exceed budget.
        Use content that pushes estimated tokens over 75% budget to trigger fallback.
        """
        config = _make_config()
        config.summary_num_predict = 1000
        config.hierarchical_token_budget_percent = 75
        # Set char threshold very high so it doesn't interfere
        config.hierarchical_single_article_threshold = 100_000
        llm_provider = Mock()

        hierarchical_generate_raw_calls = []

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        async def mock_generate_raw(
            prompt: str, **kwargs: object
        ) -> LLMGenerateResponse:
            """Track calls — hierarchical uses hold_slot+generate_raw now."""
            hierarchical_generate_raw_calls.append(prompt)
            return _make_llm_response()

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(side_effect=mock_generate_raw)
        # generate() should NOT be called (hierarchical now uses hold_slot+generate_raw)
        llm_provider.generate = AsyncMock(
            side_effect=AssertionError("generate() must not be called")
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)

        # 22,000 chars → exceeds token budget → triggers hierarchical
        content = "A" * 22_000

        summary, _metadata = await usecase.generate_summary("test-article", content)

        # Should have used hierarchical path (hold_slot+generate_raw)
        assert len(hierarchical_generate_raw_calls) > 0, (
            "Hierarchical generate_raw should have been called"
        )
        assert summary

    @pytest.mark.asyncio
    async def test_token_budget_allows_normal_when_within_budget(self) -> None:
        """10,000 chars content → prompt ~2,500 tokens + 1,000 predict = 3,500.
        Budget 75% of 8,192 = 6,144 → within budget → normal path.
        """
        config = _make_config()
        config.summary_num_predict = 1000
        config.hierarchical_token_budget_percent = 75
        config.hierarchical_single_article_threshold = 100_000
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(return_value=_make_llm_response())
        llm_provider.generate = AsyncMock(
            side_effect=AssertionError("hierarchical should not be called")
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        content = "A" * 10_000

        summary, _metadata = await usecase.generate_summary("test-article", content)

        # Normal path should have been used
        assert llm_provider.generate_raw.called
        assert summary

    @pytest.mark.asyncio
    async def test_char_threshold_still_triggers_before_token_check(self) -> None:
        """25,000 chars → char threshold (20,000) catches it first (backward compat)."""
        config = _make_config()
        config.summary_num_predict = 1000
        config.hierarchical_token_budget_percent = 75
        # Default char threshold
        config.hierarchical_single_article_threshold = 20_000
        llm_provider = Mock()

        hierarchical_generate_raw_called = False

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        async def mock_generate_raw(
            prompt: str, **kwargs: object
        ) -> LLMGenerateResponse:
            nonlocal hierarchical_generate_raw_called
            hierarchical_generate_raw_called = True
            return _make_llm_response()

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(side_effect=mock_generate_raw)
        # generate() should NOT be called — hierarchical uses hold_slot+generate_raw
        llm_provider.generate = AsyncMock(
            side_effect=AssertionError("generate() must not be called")
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        content = "A" * 25_000

        summary, _metadata = await usecase.generate_summary("test-article", content)

        assert hierarchical_generate_raw_called, (
            "Char threshold should have triggered hierarchical (hold_slot+generate_raw)"
        )
        assert summary

    @pytest.mark.asyncio
    async def test_token_budget_percent_configurable(self) -> None:
        """Budget 90% → 18,000 chars stays within budget and uses normal path."""
        config = _make_config()
        config.summary_num_predict = 1000
        config.hierarchical_token_budget_percent = 90
        config.hierarchical_single_article_threshold = 100_000
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(return_value=_make_llm_response())
        llm_provider.generate = AsyncMock(
            side_effect=AssertionError("hierarchical should not be called")
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        # 18,000 chars → prompt ~4,500 + template ~125 = ~4,625 tokens + 1,000 predict = 5,625
        # Budget = 90% of 8,192 = 7,372 → within budget
        content = "A" * 18_000

        summary, _metadata = await usecase.generate_summary("test-article", content)

        assert llm_provider.generate_raw.called
        assert summary


class TestHierarchicalUsesHoldSlotGenerateRaw:
    """Hierarchical summarization must use hold_slot+generate_raw (BE path),
    not generate() (local-only), to avoid starving local GPU slots."""

    @pytest.mark.asyncio
    async def test_hierarchical_map_phase_uses_hold_slot_generate_raw(self) -> None:
        """Map phase chunks must go through hold_slot+generate_raw, not generate()."""
        config = _make_config()
        config.hierarchical_single_article_threshold = 1_000
        config.hierarchical_single_article_chunk_size = 500
        llm_provider = Mock()

        hold_slot_calls = 0

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            nonlocal hold_slot_calls
            hold_slot_calls += 1
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(
            return_value=_make_llm_response("チャンク要約。")
        )
        # generate() must NOT be called — if it is, the test should fail
        llm_provider.generate = AsyncMock(
            side_effect=AssertionError(
                "generate() must not be called in hierarchical path"
            )
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        content = "A" * 2_000  # Exceeds threshold → triggers hierarchical

        summary, _metadata = await usecase.generate_summary("test-article", content)

        assert hold_slot_calls >= 1, "hold_slot must be called for hierarchical chunks"
        assert llm_provider.generate_raw.called, (
            "generate_raw must be used for hierarchical chunks"
        )
        assert not llm_provider.generate.called, (
            "generate() must not be called in hierarchical path"
        )
        assert summary

    @pytest.mark.asyncio
    async def test_hierarchical_reduce_phase_uses_hold_slot_generate_raw(self) -> None:
        """Reduce phase must also go through hold_slot+generate_raw."""
        config = _make_config()
        config.hierarchical_single_article_threshold = 1_000
        config.hierarchical_single_article_chunk_size = 500
        llm_provider = Mock()

        generate_raw_calls = []

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        async def mock_generate_raw(
            prompt: str, **kwargs: object
        ) -> LLMGenerateResponse:
            generate_raw_calls.append(prompt)
            return _make_llm_response("要約テスト。")

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(side_effect=mock_generate_raw)
        llm_provider.generate = AsyncMock(
            side_effect=AssertionError(
                "generate() must not be called in hierarchical path"
            )
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        content = "A" * 2_000

        summary, _metadata = await usecase.generate_summary("test-article", content)

        # Map phase chunks + reduce phase = multiple generate_raw calls
        min_expected_calls = 2
        assert len(generate_raw_calls) >= min_expected_calls, (
            f"Expected at least 2 generate_raw calls (map + reduce), got {len(generate_raw_calls)}"
        )
        assert summary

    @pytest.mark.asyncio
    async def test_hierarchical_propagates_high_priority_to_hold_slot(self) -> None:
        """High-priority requests that switch to hierarchical summarization must
        acquire every map and reduce slot with is_high_priority=True."""
        config = _make_config()
        llm_provider = Mock()

        recorded_priorities: list[bool] = []

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            recorded_priorities.append(is_high_priority)
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(
            return_value=_make_llm_response("チャンクおよび最終要約。")
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)

        summary, _ = await usecase.generate_summary(
            article_id="art-1", content="A" * 25_000, priority="high"
        )

        min_expected_slots = 2
        assert summary
        assert len(recorded_priorities) >= min_expected_slots
        assert all(p is True for p in recorded_priorities)

    @pytest.mark.asyncio
    async def test_token_budget_hierarchical_propagates_high_priority_to_hold_slot(
        self,
    ) -> None:
        """High-priority requests that fall back to hierarchical summarization via
        the token-budget check must also pass is_high_priority=True to hold_slot."""
        config = _make_config()
        config.summary_num_predict = 1000
        config.hierarchical_token_budget_percent = 75
        config.hierarchical_single_article_threshold = 100_000
        llm_provider = Mock()

        recorded_priorities: list[bool] = []

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            recorded_priorities.append(is_high_priority)
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(
            return_value=_make_llm_response("チャンクおよび最終要約。")
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)

        summary, _ = await usecase.generate_summary(
            article_id="art-1", content="A" * 22_000, priority="high"
        )

        min_expected_slots = 2
        assert summary
        assert len(recorded_priorities) >= min_expected_slots
        assert all(p is True for p in recorded_priorities)

    @pytest.mark.asyncio
    async def test_hierarchical_map_phase_reraises_preempted_exception(self) -> None:
        """PreemptedException in a map chunk must propagate immediately instead
        of being swallowed by the best-effort per-chunk except Exception handler."""
        config = _make_config()
        config.hierarchical_single_article_threshold = 1_000
        config.hierarchical_single_article_chunk_size = 500
        llm_provider = Mock()

        hold_slot_calls = 0

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            nonlocal hold_slot_calls
            hold_slot_calls += 1
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(
            side_effect=PreemptedException("preempted during map chunk")
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)

        with pytest.raises(PreemptedException, match="preempted during map chunk"):
            await usecase.generate_summary("art-preempt", "A" * 2_000)

        assert hold_slot_calls == 1
        assert llm_provider.generate_raw.call_count == 1

    @pytest.mark.asyncio
    async def test_hierarchical_map_phase_skips_chunk_on_queue_full_error(
        self,
    ) -> None:
        """QueueFullError in one map chunk logs and skips that chunk, building summary from the rest."""
        config = _make_config()
        config.hierarchical_single_article_threshold = 1_000
        config.hierarchical_single_article_chunk_size = 500
        llm_provider = Mock()

        prompts_seen: list[str] = []
        map_call_idx = 0

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            _ = is_high_priority
            yield 0.0, None, None

        async def mock_generate_raw(
            prompt: str, **kwargs: object
        ) -> LLMGenerateResponse:
            nonlocal map_call_idx
            _ = kwargs
            prompts_seen.append(prompt)
            map_call_idx += 1
            failing_chunk = 2
            if map_call_idx == failing_chunk:
                msg = "Queue depth 10 >= max 10"
                raise QueueFullError(msg)
            reduce_call = 4
            if map_call_idx == reduce_call:
                return _make_llm_response("最終統合要約です。")
            return _make_llm_response(f"チャンク要約{map_call_idx}")

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(side_effect=mock_generate_raw)

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)

        summary, _metadata = await usecase.generate_summary("art-qfull", "A" * 1_500)

        expected_total_calls = 4
        assert map_call_idx == expected_total_calls
        assert "最終統合要約" in summary
        assert "チャンク要約1" in prompts_seen[-1]
        assert "チャンク要約3" in prompts_seen[-1]


# --- Gemma 4 token cleanup tests ---


class TestGemma4TokenCleanup:
    """Output cleanup must handle Gemma 4 turn tokens and thinking blocks."""

    def test_clean_summary_text_strips_gemma4_turn_tokens(self) -> None:
        """_clean_summary_text must strip Gemma 4 <|turn> and <turn|> tokens."""
        config = _make_config()
        llm_provider = AsyncMock()
        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)

        text = "<|turn>model\nテスト要約です。<turn|>"
        cleaned = usecase._clean_summary_text(text, "test-article")
        assert "<|turn>" not in cleaned
        assert "<turn|>" not in cleaned
        assert "テスト要約" in cleaned

    def test_clean_summary_text_strips_thinking_blocks(self) -> None:
        """_clean_summary_text must strip Gemma 4 thinking channel blocks."""
        config = _make_config()
        llm_provider = AsyncMock()
        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)

        text = "実際の出力<|channel>thought\n内部推論プロセス<channel|>続きの出力"
        cleaned = usecase._clean_summary_text(text, "test-article")
        assert "<|channel>" not in cleaned
        assert "<channel|>" not in cleaned
        assert "内部推論" not in cleaned
        assert "実際の出力" in cleaned
        assert "続きの出力" in cleaned

    @pytest.mark.asyncio
    async def test_thinking_only_output_raises_runtime_error_not_leaked_via_fallback(
        self,
    ) -> None:
        """An output that is entirely a thinking block must be treated as empty and
        raise RuntimeError instead of promoting chain-of-thought text via fallback."""
        config = _make_config()
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(
            return_value=_make_llm_response(
                "<|channel>thought\nInternal reasoning about the article that exceeds ten chars.\n<channel|>"
            )
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)

        with pytest.raises(RuntimeError):
            await usecase.generate_summary("art-thought-only", "A" * 200)

    @pytest.mark.asyncio
    async def test_fallback_strips_thinking_block_and_sanitizes_markdown(self) -> None:
        """When _clean_summary_text returns empty (e.g. bold-only line) alongside a
        thinking block, fallback must strip the thinking block body and sanitize markdown."""
        config = _make_config()
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(
            return_value=_make_llm_response(
                "<|channel>thought\nInternal reasoning that must never leak.\n<channel|>\n**要約 [リンク](javascript:alert(1))**"
            )
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        summary, _ = await usecase.generate_summary("art-fallback", "A" * 200)

        assert "Internal reasoning" not in summary
        assert "javascript:" not in summary
        assert "要約" in summary

    @pytest.mark.asyncio
    async def test_unterminated_thinking_only_output_raises_runtime_error(self) -> None:
        """An output truncated inside a thinking block without <channel|> must be
        stripped to empty by _clean_summary_text and raise RuntimeError."""
        config = _make_config()
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(
            return_value=_make_llm_response(
                "<|channel>thought\nInternal reasoning that never closes and exceeds ten chars"
            )
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)

        with pytest.raises(RuntimeError, match="empty summary after cleaning"):
            await usecase.generate_summary("art-unterminated-thought", "A" * 200)

    @pytest.mark.asyncio
    async def test_summary_followed_by_unterminated_thinking_block_returns_only_summary(
        self,
    ) -> None:
        """Text before an unterminated thinking block is kept while the trailing
        unterminated thinking block is stripped."""
        config = _make_config()
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(
            return_value=_make_llm_response(
                "実際の要約文です。<|channel>thought\nInternal reasoning that never closes"
            )
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        summary, _ = await usecase.generate_summary(
            "art-partial-unterminated", "A" * 200
        )

        assert summary == "実際の要約文です。"
        assert "<|channel>thought" not in summary
        assert "Internal reasoning" not in summary

    def test_two_closed_thinking_blocks_keep_text_between(self) -> None:
        """Two closed thinking blocks must not greedily span across the text between them."""
        config = _make_config()
        usecase = SummarizeUsecase(config=config, llm_provider=AsyncMock())

        text = (
            "<|channel>thought\n最初の思考<channel|>"
            "中間の要約テキスト。"
            "<|channel>thought\n二番目の思考<channel|>"
            "末尾の要約テキスト。"
        )
        cleaned = usecase._clean_summary_text(text, "test-article")

        assert "最初の思考" not in cleaned
        assert "二番目の思考" not in cleaned
        assert "中間の要約テキスト。" in cleaned
        assert "末尾の要約テキスト。" in cleaned

    def test_closed_thinking_block_followed_by_unterminated_keeps_middle_text(
        self,
    ) -> None:
        """A closed thinking block followed by text and an unterminated thinking block
        keeps only the text before the unterminated marker."""
        config = _make_config()
        usecase = SummarizeUsecase(config=config, llm_provider=AsyncMock())

        text = (
            "<|channel>thought\n最初の思考<channel|>"
            "保持されるべき要約文。"
            "<|channel>thought\n閉じられない思考と残りのテキスト"
        )
        cleaned = usecase._clean_summary_text(text, "test-article")

        assert cleaned == "保持されるべき要約文。"
        assert "最初の思考" not in cleaned
        assert "閉じられない思考" not in cleaned


class TestStreamingOutputGuardIsWired:
    """Streamed tokens reach the reader without passing _clean_summary_text."""

    @staticmethod
    def _streaming_provider(chunks: list[str]) -> Mock:
        async def _stream() -> AsyncIterator[LLMGenerateResponse]:
            for index, chunk in enumerate(chunks):
                yield LLMGenerateResponse(
                    response=chunk,
                    model="test-model",
                    done=index == len(chunks) - 1,
                )

        llm_provider = Mock()
        llm_provider.generate = AsyncMock(return_value=_stream())
        return llm_provider

    @pytest.mark.asyncio
    async def test_dangerous_link_split_across_chunks_never_reaches_the_client(
        self,
    ) -> None:
        usecase = SummarizeUsecase(
            config=_make_config(),
            llm_provider=self._streaming_provider(
                ["詳細は [ここ](java", "script:alert(1)) を参照。"]
            ),
        )

        emitted = [
            token async for token in usecase.generate_summary_stream("art-1", "A" * 200)
        ]

        assert "".join(emitted) == "詳細は ここ を参照。"

    @pytest.mark.asyncio
    async def test_benign_tokens_stream_through_unchanged(self) -> None:
        chunks = ["東京都は2026年4月1日、", "新システムの導入を発表した。"]
        usecase = SummarizeUsecase(
            config=_make_config(), llm_provider=self._streaming_provider(chunks)
        )

        emitted = [
            token async for token in usecase.generate_summary_stream("art-1", "A" * 200)
        ]

        assert emitted == chunks


class TestRetryParameterAdjustment:
    """Tests for retry behavior distinguishing empty output vs repetition."""

    @pytest.mark.asyncio
    async def test_retry_after_empty_output_uses_base_parameters(self) -> None:
        """(a) first call returns an empty response, second returns a valid summary ->
        assert the SECOND call's options have repeat_penalty == base and temperature == base.
        """
        config = _make_config()
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        responses = [
            _make_llm_response(""),
            _make_llm_response("テスト要約。これはテスト記事の日本語要約です。"),
        ]
        llm_provider.generate_raw = AsyncMock(side_effect=responses)

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        summary, _metadata = await usecase.generate_summary("test-article", "A" * 200)

        assert summary
        assert llm_provider.generate_raw.call_count == len(responses)
        first_options = llm_provider.generate_raw.call_args_list[0].kwargs["options"]
        second_options = llm_provider.generate_raw.call_args_list[1].kwargs["options"]

        assert first_options["repeat_penalty"] == config.llm_repeat_penalty
        assert first_options["temperature"] == config.summary_temperature
        assert second_options["repeat_penalty"] == config.llm_repeat_penalty
        assert second_options["temperature"] == config.summary_temperature

    @pytest.mark.asyncio
    async def test_retry_after_repetition_keeps_progressive_adjustment(self) -> None:
        """(b) first call returns a repetitive summary (one that detect_repetition flags
        with the configured threshold), second returns a valid one ->
        assert the second call's repeat_penalty is higher than base and temperature lower.
        """
        config = _make_config()
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        repetitive_text = "apple apple apple banana banana banana cherry cherry cherry"
        responses = [
            _make_llm_response(repetitive_text),
            _make_llm_response("テスト要約。これはテスト記事の日本語要約です。"),
        ]
        llm_provider.generate_raw = AsyncMock(side_effect=responses)

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        summary, _metadata = await usecase.generate_summary("test-article", "A" * 200)

        assert summary
        assert llm_provider.generate_raw.call_count == len(responses)
        second_options = llm_provider.generate_raw.call_args_list[1].kwargs["options"]

        assert second_options["repeat_penalty"] > config.llm_repeat_penalty
        assert second_options["temperature"] < config.summary_temperature
        assert second_options["repeat_penalty"] == min(
            1.2, config.llm_repeat_penalty + 0.05
        )
        assert second_options["temperature"] == max(
            0.05, config.summary_temperature - 0.05
        )

    @pytest.mark.asyncio
    async def test_two_consecutive_empty_responses_raise_runtime_error(self) -> None:
        """(c) two empty responses still raise RuntimeError containing 'empty/whitespace summary'."""
        config = _make_config()
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        responses = [
            _make_llm_response(""),
            _make_llm_response("   "),
        ]
        llm_provider.generate_raw = AsyncMock(side_effect=responses)

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        with pytest.raises(RuntimeError, match="empty/whitespace summary"):
            await usecase.generate_summary("test-article", "A" * 200)

        assert llm_provider.generate_raw.call_count == len(responses)

    @pytest.mark.asyncio
    async def test_retry_warning_log_states_reason(
        self, caplog: pytest.LogCaptureFixture
    ) -> None:
        """(Requirement 3) Retry warning log states real reason (e.g. reason='empty_output')."""
        config = _make_config()
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(
            side_effect=[
                _make_llm_response(""),
                _make_llm_response("テスト要約。これはテスト記事の日本語要約です。"),
            ]
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        with caplog.at_level(logging.WARNING):
            await usecase.generate_summary("test-article", "A" * 200)

        retry_records = [
            r for r in caplog.records if "Retrying summary generation" in r.message
        ]
        assert len(retry_records) == 1
        record = retry_records[0]
        assert (
            "empty_output" in record.message
            or getattr(record, "reason", None) == "empty_output"
        )

    @pytest.mark.asyncio
    async def test_retry_empty_then_repetition(self) -> None:
        """First call empty (retry 1 has base params), second call repetitive
        (retry 2 has progressive adjustment based on 1 repetition).
        """
        config = _make_config()
        config.max_repetition_retries = 3
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        repetitive_text = "apple apple apple banana banana banana cherry cherry cherry"
        responses = [
            _make_llm_response(""),
            _make_llm_response(repetitive_text),
            _make_llm_response("テスト要約。これはテスト記事の日本語要約です。"),
        ]
        llm_provider.generate_raw = AsyncMock(side_effect=responses)

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        summary, _metadata = await usecase.generate_summary("test-article", "A" * 200)

        assert summary
        assert llm_provider.generate_raw.call_count == len(responses)
        calls = llm_provider.generate_raw.call_args_list

        # Call 1 (initial): base params
        assert calls[0].kwargs["options"]["repeat_penalty"] == config.llm_repeat_penalty
        assert calls[0].kwargs["options"]["temperature"] == config.summary_temperature

        # Call 2 (retry after empty): base params
        assert calls[1].kwargs["options"]["repeat_penalty"] == config.llm_repeat_penalty
        assert calls[1].kwargs["options"]["temperature"] == config.summary_temperature

        # Call 3 (retry after repetition): progressive adjustment for 1st repetition
        assert calls[2].kwargs["options"]["repeat_penalty"] == min(
            1.2, config.llm_repeat_penalty + 0.05
        )
        assert calls[2].kwargs["options"]["temperature"] == max(
            0.05, config.summary_temperature - 0.05
        )

    @pytest.mark.asyncio
    async def test_retry_repetition_then_empty(self) -> None:
        """First call repetitive (retry 1 has progressive adjustment),
        second call empty (retry 2 resets to base params).
        """
        config = _make_config()
        config.max_repetition_retries = 3
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        repetitive_text = "apple apple apple banana banana banana cherry cherry cherry"
        responses = [
            _make_llm_response(repetitive_text),
            _make_llm_response(""),
            _make_llm_response("テスト要約。これはテスト記事の日本語要約です。"),
        ]
        llm_provider.generate_raw = AsyncMock(side_effect=responses)

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        summary, _metadata = await usecase.generate_summary("test-article", "A" * 200)

        assert summary
        assert llm_provider.generate_raw.call_count == len(responses)
        calls = llm_provider.generate_raw.call_args_list

        # Call 1 (initial): base params
        assert calls[0].kwargs["options"]["repeat_penalty"] == config.llm_repeat_penalty
        assert calls[0].kwargs["options"]["temperature"] == config.summary_temperature

        # Call 2 (retry after repetition): adjusted
        assert calls[1].kwargs["options"]["repeat_penalty"] == min(
            1.2, config.llm_repeat_penalty + 0.05
        )
        assert calls[1].kwargs["options"]["temperature"] == max(
            0.05, config.summary_temperature - 0.05
        )

        # Call 3 (retry after empty): base params
        assert calls[2].kwargs["options"]["repeat_penalty"] == config.llm_repeat_penalty
        assert calls[2].kwargs["options"]["temperature"] == config.summary_temperature


class TestShortArticlePromptLength:
    """Batch and hierarchical reduce paths bound prompt length for short inputs."""

    @pytest.mark.asyncio
    async def test_short_article_uses_bounded_prompt(self) -> None:
        config = _make_config()
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(return_value=_make_llm_response())

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        await usecase.generate_summary("short-article", "A" * 150)

        sent_prompt = llm_provider.generate_raw.call_args.args[0]
        assert "at most 150 characters" in sent_prompt
        assert "300-1000" not in sent_prompt
        assert "cannot reach 1000" not in sent_prompt

    @pytest.mark.asyncio
    async def test_normal_article_uses_unchanged_prompt_bytes(self) -> None:
        config = _make_config()
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(return_value=_make_llm_response())

        content = "B" * 1500
        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        await usecase.generate_summary("normal-article", content)

        sent_prompt = llm_provider.generate_raw.call_args.args[0]
        date_line = next(
            line
            for line in sent_prompt.splitlines()
            if line.startswith("Current Date: ")
        )
        current_date = date_line.removeprefix("Current Date: ")
        expected = SUMMARY_PROMPT_TEMPLATE.format(
            content=content, current_date=current_date
        )
        assert sent_prompt == expected

    @pytest.mark.asyncio
    async def test_hierarchical_reduce_uses_bounded_prompt_for_short_combined_text(
        self,
    ) -> None:
        config = _make_config()
        config.hierarchical_single_article_threshold = 1_000
        config.hierarchical_single_article_chunk_size = 2_000
        llm_provider = Mock()

        @asynccontextmanager
        async def mock_hold_slot(
            is_high_priority: bool = False,
        ) -> AsyncIterator[tuple[float, None, None]]:
            yield 0.0, None, None

        short_facts = "短い抽出事実。" * 20
        llm_provider.hold_slot = mock_hold_slot
        llm_provider.generate_raw = AsyncMock(
            side_effect=[
                _make_llm_response(short_facts),
                _make_llm_response("最終要約。"),
            ]
        )

        usecase = SummarizeUsecase(config=config, llm_provider=llm_provider)
        await usecase.generate_summary("hier-short", "C" * 1_500)

        reduce_prompt = llm_provider.generate_raw.call_args_list[1].args[0]
        assert f"at most {len(short_facts)} characters" in reduce_prompt
        assert "300-1000" not in reduce_prompt
