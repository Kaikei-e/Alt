"""Translate usecase - business logic for article translation with chunking and Redis caching."""

from __future__ import annotations

import hashlib
import logging
import re
from collections.abc import AsyncGenerator, AsyncIterator
from contextlib import AsyncExitStack, aclosing
from dataclasses import dataclass
from typing import Protocol, runtime_checkable

from news_creator.config.config import NewsCreatorConfig
from news_creator.domain.models import (
    ALLOWED_TARGET_LANGUAGES,
    LLMGenerateResponse,
    StreamSignal,
    TranslationMetadata,
)
from news_creator.domain.output_guard import (
    StreamingOutputGuard,
    sanitize_output_markdown,
)
from news_creator.domain.prompts import (
    _THINKING_BLOCK_RE,
    TRANSLATE_PROMPT_TEMPLATE,
)
from news_creator.port.cache_port import CachePort
from news_creator.port.llm_provider_port import LLMProviderPort
from news_creator.usecase.control_token_filter import ControlTokenFilter
from news_creator.utils.html_cleaner import clean_html_content, sanitize_for_prompt

logger = logging.getLogger(__name__)


@runtime_checkable
class _SupportsAclose(Protocol):
    async def aclose(self) -> None: ...


_MIN_TRANSLATE_CONTENT_LENGTH = 10
_MAX_TRANSLATE_CONTENT_LENGTH = 60_000
_DEFAULT_CHUNK_MAX_CHARS = 2400
_TRANSLATE_CHUNK_NUM_PREDICT = 2400
_TRANSLATE_TEMPERATURE = 0.2
_CACHE_KEY_PREFIX = "translate:v1"
_NANOSECONDS_PER_MILLISECOND = 1_000_000

_LANGUAGE_LABELS: dict[str, str] = {
    "ja": "Japanese (日本語)",
    "en": "English",
}

_SENTENCE_SPLIT_RE = re.compile(r"(?<=[.!?。！？])\s+")


@dataclass
class _ChunkStreamMetrics:
    tokens_yielded: int = 0
    received_done: bool = False


def split_content_for_translation(
    content: str, *, max_chunk_chars: int = _DEFAULT_CHUNK_MAX_CHARS
) -> list[str]:
    """Split article text into chunks along paragraph (and if needed sentence) boundaries."""
    normalized = content.strip()
    if not normalized:
        return []
    if len(normalized) <= max_chunk_chars:
        return [normalized]

    paragraphs = [p.strip() for p in re.split(r"\n{2,}", normalized) if p.strip()]
    chunks: list[str] = []
    current_parts: list[str] = []
    current_len = 0

    for para in paragraphs:
        if len(para) > max_chunk_chars:
            if current_parts:
                chunks.append("\n\n".join(current_parts))
                current_parts = []
                current_len = 0
            chunks.extend(_split_oversized_paragraph(para, max_chunk_chars))
            continue

        added_len = len(para) + (2 if current_parts else 0)
        if current_parts and current_len + added_len > max_chunk_chars:
            chunks.append("\n\n".join(current_parts))
            current_parts = [para]
            current_len = len(para)
        else:
            current_parts.append(para)
            current_len += added_len

    if current_parts:
        chunks.append("\n\n".join(current_parts))

    return chunks


def _split_oversized_paragraph(paragraph: str, max_chunk_chars: int) -> list[str]:
    """Split a single long paragraph on sentence boundaries, falling back to hard cuts."""
    sentences = [s.strip() for s in _SENTENCE_SPLIT_RE.split(paragraph) if s.strip()]
    parts: list[str] = []
    buf: list[str] = []
    buf_len = 0

    for sentence in sentences:
        if len(sentence) > max_chunk_chars:
            if buf:
                parts.append(" ".join(buf))
                buf = []
                buf_len = 0
            for idx in range(0, len(sentence), max_chunk_chars):
                piece = sentence[idx : idx + max_chunk_chars].strip()
                if piece:
                    parts.append(piece)
            continue

        added = len(sentence) + (1 if buf else 0)
        if buf and buf_len + added > max_chunk_chars:
            parts.append(" ".join(buf))
            buf = [sentence]
            buf_len = len(sentence)
        else:
            buf.append(sentence)
            buf_len += added

    if buf:
        parts.append(" ".join(buf))

    return parts


def _build_cache_key(
    article_id: str, target_language: str, cleaned_content: str
) -> str:
    content_hash = hashlib.sha256(cleaned_content.encode("utf-8")).hexdigest()[:16]
    return f"{_CACHE_KEY_PREFIX}:{article_id}:{target_language}:{content_hash}"


def _validate_and_prepare(
    article_id: str, content: str, target_language: str
) -> tuple[str, str, bool]:
    if not article_id or not article_id.strip():
        msg = "article_id cannot be empty"
        raise ValueError(msg)
    if target_language not in ALLOWED_TARGET_LANGUAGES:
        msg = f"Unsupported target_language: {target_language}"
        raise ValueError(msg)
    if not content or not content.strip():
        msg = "content cannot be empty"
        raise ValueError(msg)

    cleaned_content, _ = clean_html_content(content, article_id)
    cleaned_content = cleaned_content.strip()
    if len(cleaned_content) < _MIN_TRANSLATE_CONTENT_LENGTH:
        msg = (
            f"Content is too short for translation. "
            f"Length: {len(cleaned_content)}, minimum required: {_MIN_TRANSLATE_CONTENT_LENGTH}."
        )
        raise ValueError(msg)

    is_truncated = len(cleaned_content) > _MAX_TRANSLATE_CONTENT_LENGTH
    if is_truncated:
        logger.warning(
            "Article is too long, translating only its first part",
            extra={
                "article_id": article_id,
                "content_length": len(cleaned_content),
                "max_length": _MAX_TRANSLATE_CONTENT_LENGTH,
            },
        )
    return (
        cleaned_content[:_MAX_TRANSLATE_CONTENT_LENGTH],
        _LANGUAGE_LABELS[target_language],
        is_truncated,
    )


def _ensure_stream_iterator(
    result: LLMGenerateResponse | AsyncIterator[LLMGenerateResponse],
) -> AsyncIterator[LLMGenerateResponse]:
    if isinstance(result, LLMGenerateResponse):
        msg = "Expected AsyncIterator for streaming translation"
        raise TypeError(msg)
    return result


class TranslateUsecase:
    """Usecase for translating article bodies with paragraph chunking and Redis caching."""

    def __init__(
        self,
        config: NewsCreatorConfig,
        llm_provider: LLMProviderPort,
        cache: CachePort,
        *,
        chunk_max_chars: int = _DEFAULT_CHUNK_MAX_CHARS,
    ) -> None:
        self.config = config
        self.llm_provider = llm_provider
        self.cache = cache
        self.chunk_max_chars = chunk_max_chars

    def _build_prompt(self, chunk_text: str, language_label: str) -> str:
        safe_content = sanitize_for_prompt(chunk_text)
        return TRANSLATE_PROMPT_TEMPLATE.format(
            target_language_label=language_label,
            content=safe_content,
        )

    async def translate(
        self,
        article_id: str,
        content: str,
        target_language: str = "ja",
        *,
        priority: str = "high",
        force_refresh: bool = False,
    ) -> tuple[str, TranslationMetadata]:
        """Translate article content synchronously (used for non-streaming / contract calls)."""
        prepared, language_label, _ = _validate_and_prepare(
            article_id, content, target_language
        )
        cache_key = _build_cache_key(article_id, target_language, prepared)

        if not force_refresh:
            cached = await self.cache.get(cache_key)
            if cached and cached.strip():
                logger.info(
                    "Returning cached translation",
                    extra={
                        "article_id": article_id,
                        "target_language": target_language,
                        "cached_length": len(cached),
                    },
                )
                return cached, TranslationMetadata(
                    model=self.config.model_name,
                    is_cached=True,
                )

        chunks = split_content_for_translation(
            prepared, max_chunk_chars=self.chunk_max_chars
        )
        translated_parts: list[str] = []
        total_prompt_tokens = 0
        total_completion_tokens = 0
        total_duration_ns = 0
        model_used = self.config.model_name

        for chunk in chunks:
            prompt = self._build_prompt(chunk, language_label)
            raw_result = await self.llm_provider.generate(
                prompt,
                num_predict=_TRANSLATE_CHUNK_NUM_PREDICT,
                stream=False,
                options={
                    "temperature": _TRANSLATE_TEMPERATURE,
                    "repeat_penalty": self.config.llm_repeat_penalty,
                },
                priority=priority,
            )
            if not isinstance(raw_result, LLMGenerateResponse):
                msg = "Expected LLMGenerateResponse for non-streaming translation"
                raise TypeError(msg)

            cleaned = _THINKING_BLOCK_RE.sub("", raw_result.response or "")
            cleaned = sanitize_output_markdown(cleaned).strip()
            if not cleaned:
                msg = f"LLM returned empty/whitespace translation for article {article_id}"
                raise RuntimeError(msg)

            translated_parts.append(cleaned)
            model_used = raw_result.model or model_used
            if raw_result.prompt_eval_count:
                total_prompt_tokens += raw_result.prompt_eval_count
            if raw_result.eval_count:
                total_completion_tokens += raw_result.eval_count
            if raw_result.total_duration:
                total_duration_ns += raw_result.total_duration

        full_translation = "\n\n".join(translated_parts)
        await self.cache.set(cache_key, full_translation)

        return full_translation, TranslationMetadata(
            model=model_used,
            is_cached=False,
            prompt_tokens=total_prompt_tokens or None,
            completion_tokens=total_completion_tokens or None,
            total_duration_ms=(
                round(total_duration_ns / _NANOSECONDS_PER_MILLISECOND, 2)
                if total_duration_ns
                else None
            ),
        )

    async def translate_stream(
        self,
        article_id: str,
        content: str,
        target_language: str = "ja",
        *,
        priority: str = "high",
        force_refresh: bool = False,
    ) -> AsyncGenerator[str]:
        """Translate article content with real-time token streaming and Redis caching.

        The last item is ``StreamSignal.TRUNCATED`` when only the first part of the
        article was translated.
        """
        prepared, language_label, is_truncated = _validate_and_prepare(
            article_id, content, target_language
        )
        cache_key = _build_cache_key(article_id, target_language, prepared)

        if not force_refresh:
            cached = await self.cache.get(cache_key)
            if cached and cached.strip():
                logger.info(
                    "Streaming cached translation",
                    extra={
                        "article_id": article_id,
                        "target_language": target_language,
                        "cached_length": len(cached),
                    },
                )
                yield cached
                if is_truncated:
                    yield StreamSignal.TRUNCATED
                return

        chunks = split_content_for_translation(
            prepared, max_chunk_chars=self.chunk_max_chars
        )
        logger.info(
            "Starting streaming translation",
            extra={
                "article_id": article_id,
                "target_language": target_language,
                "chunk_count": len(chunks),
                "content_length": len(prepared),
            },
        )

        accumulated: list[str] = []

        for chunk_idx, chunk_text in enumerate(chunks):
            if chunk_idx > 0:
                accumulated.append("\n\n")
                yield "\n\n"

            prompt = self._build_prompt(chunk_text, language_label)
            async for piece in self._stream_single_chunk(
                article_id=article_id,
                chunk_idx=chunk_idx,
                prompt=prompt,
                priority=priority,
            ):
                accumulated.append(piece)
                yield piece

        full_translation = "".join(accumulated).strip()
        if not full_translation:
            msg = f"LLM returned empty/whitespace translation for article {article_id}"
            raise RuntimeError(msg)

        await self.cache.set(cache_key, full_translation)
        if is_truncated:
            yield StreamSignal.TRUNCATED

    async def _stream_single_chunk(
        self,
        *,
        article_id: str,
        chunk_idx: int,
        prompt: str,
        priority: str,
    ) -> AsyncGenerator[str]:
        result = await self.llm_provider.generate(
            prompt,
            num_predict=_TRANSLATE_CHUNK_NUM_PREDICT,
            stream=True,
            options={
                "temperature": _TRANSLATE_TEMPERATURE,
                "repeat_penalty": self.config.llm_repeat_penalty,
            },
            priority=priority,
        )
        stream_gen = _ensure_stream_iterator(result)

        token_filter = ControlTokenFilter()
        output_guard = StreamingOutputGuard()
        metrics = _ChunkStreamMetrics()

        async with AsyncExitStack() as stack:
            if isinstance(stream_gen, _SupportsAclose):
                await stack.enter_async_context(aclosing(stream_gen))

            async for item in stream_gen:
                if item.done:
                    metrics.received_done = True
                token = item.response
                if token:
                    filtered = output_guard.push(token_filter.push(token))
                    if filtered:
                        metrics.tokens_yielded += 1
                        yield filtered

            remaining = output_guard.push(token_filter.flush()) + output_guard.flush()
            if remaining:
                metrics.tokens_yielded += 1
                yield remaining

        if metrics.tokens_yielded > 0 and not metrics.received_done:
            msg = (
                f"Streaming translation for article {article_id} chunk {chunk_idx} "
                f"ended before done=true; response is truncated"
            )
            raise RuntimeError(msg)
