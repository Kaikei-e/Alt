"""Unit tests for LlamaCppStreamDriver streaming generate and chat paths.

Pins the ADR-001066 contract for llama-server OpenAI-compatible endpoints
(/v1/completions SSE, /v1/chat/completions sync and SSE) while preserving
the Ollama-shaped method signatures and yielded/returned payloads expected
by OllamaGateway and the inbound /api/chat handler.
"""

from __future__ import annotations

import json
from http import HTTPStatus
from pathlib import Path
from typing import Any, Self
from unittest.mock import AsyncMock, MagicMock, patch

import aiohttp
import pytest

from news_creator.config.config import NewsCreatorConfig
from news_creator.driver.llamacpp_driver import ContextLengthExceededError
from news_creator.driver.llamacpp_stream_driver import LlamaCppStreamDriver

pytestmark = pytest.mark.usefixtures("dummy_redis_password_file")

TEST_BASE_URL = "http://localhost:11435"
TEST_MODEL = "gemma4-e4b-q4km"
FORBIDDEN_OLLAMA_KEYS = frozenset(
    {
        "num_ctx",
        "num_batch",
        "num_gpu",
        "num_keep",
        "keep_alive",
        "raw",
        "options",
        "num_predict",
    }
)
CONTEXT_OVERFLOW_BODY = json.dumps(
    {
        "error": {
            "code": 400,
            "message": "request (10000 tokens) exceeds the available context size (8192 tokens)",
            "type": "exceed_context_size_error",
            "n_prompt_tokens": 10000,
            "n_ctx": 8192,
        }
    }
)
INVALID_REQUEST_400_BODY = json.dumps(
    {
        "error": {
            "code": 400,
            "message": "malformed request payload",
            "type": "invalid_request_error",
        }
    }
)


def _sse_data(obj: dict[str, Any]) -> bytes:
    return f"data: {json.dumps(obj)}\n".encode()


class _StreamContent:
    """Mock aiohttp StreamReader supporting both readline() and async iteration.

    Supporting both interfaces lets the driver use either line-reading pattern
    without coupling tests to aiohttp StreamReader internals.
    """

    def __init__(self, items: list[bytes | Exception]) -> None:
        self._items = list(items)
        self._index = 0

    async def readline(self) -> bytes:
        if self._index >= len(self._items):
            return b""
        item = self._items[self._index]
        self._index += 1
        if isinstance(item, Exception):
            raise item
        return item

    def __aiter__(self) -> Self:
        return self

    async def __anext__(self) -> bytes:
        line = await self.readline()
        if not line:
            raise StopAsyncIteration
        return line


def _make_mock_session(
    *,
    stream_items: list[bytes | Exception] | None = None,
    json_body: dict[str, Any] | None = None,
    status: int = HTTPStatus.OK,
    text_body: str | None = None,
) -> tuple[MagicMock, dict[str, Any]]:
    """Create a mock aiohttp session capturing POST URL, JSON body, and kwargs."""
    captured: dict[str, Any] = {}

    resolved_text = (
        text_body
        if text_body is not None
        else (json.dumps(json_body) if json_body is not None else "")
    )

    mock_resp = AsyncMock()
    mock_resp.status = status
    mock_resp.text = AsyncMock(return_value=resolved_text)
    if json_body is not None:
        mock_resp.json = AsyncMock(return_value=json_body)
    elif resolved_text:
        try:
            parsed = json.loads(resolved_text)
            mock_resp.json = AsyncMock(return_value=parsed)
        except json.JSONDecodeError:
            mock_resp.json = AsyncMock(
                side_effect=aiohttp.ContentTypeError(
                    request_info=MagicMock(), history=()
                )
            )
    mock_resp.content = _StreamContent(stream_items or [])

    ctx = AsyncMock()
    ctx.__aenter__ = AsyncMock(return_value=mock_resp)
    ctx.__aexit__ = AsyncMock(return_value=False)

    session = MagicMock()
    session.closed = False

    def _post(
        url: str, json: dict[str, Any] | None = None, **kwargs: object
    ) -> AsyncMock:
        captured["url"] = url
        captured["json"] = json
        captured["kwargs"] = kwargs
        return ctx

    session.post = _post
    return session, captured


@pytest.fixture
def config() -> NewsCreatorConfig:
    """Create a NewsCreatorConfig with deterministic test defaults."""
    with patch.dict(
        "os.environ",
        {
            "LLM_SERVICE_URL": TEST_BASE_URL,
            "LLM_MODEL": TEST_MODEL,
        },
    ):
        return NewsCreatorConfig()


@pytest.fixture
def driver(config: NewsCreatorConfig) -> LlamaCppStreamDriver:
    return LlamaCppStreamDriver(config)


class TestLifecycle:
    """Session initialization, streaming timeout, auth header, and cleanup."""

    @pytest.mark.asyncio
    async def test_initialize_and_cleanup_lifecycle(
        self, config: NewsCreatorConfig
    ) -> None:
        """initialize() opens a streaming-safe ClientSession and cleanup() closes it."""
        drv = LlamaCppStreamDriver(config)
        await drv.initialize()
        try:
            assert drv.session is not None
            assert not drv.session.closed
            assert drv.session.timeout.total is None
            assert drv.session.timeout.sock_read is None
            assert drv.session.timeout.connect is not None
            assert drv.session.timeout.connect > 0
        finally:
            await drv.cleanup()
        assert drv.session.closed

    @pytest.mark.asyncio
    async def test_initialize_sets_bearer_authorization_header(
        self, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
    ) -> None:
        """Configured inference service credential is sent as a Bearer header."""
        expected_bearer = "test-inference-value-abc123"
        cred_file = tmp_path / "inference_cred.txt"
        cred_file.write_text(f"{expected_bearer}\n", encoding="utf-8")

        monkeypatch.delenv("INFERENCE_AUTH", raising=False)
        monkeypatch.setenv("INFERENCE_SERVICE_TOKEN_FILE", str(cred_file))
        monkeypatch.setenv("LLM_SERVICE_URL", TEST_BASE_URL)
        monkeypatch.setenv("LLM_MODEL", TEST_MODEL)

        cfg = NewsCreatorConfig()
        drv = LlamaCppStreamDriver(cfg)
        await drv.initialize()
        try:
            assert drv.session is not None
            assert (
                drv.session.headers.get("Authorization") == f"Bearer {expected_bearer}"
            )
        finally:
            await drv.cleanup()


class TestGenerateStreamHappyPath:
    """Streaming generate via POST /v1/completions with SSE decoding."""

    @pytest.mark.asyncio
    async def test_posts_verbatim_gemma_prompt_and_yields_ollama_chunks(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """Verbatim Gemma-4 prompt reaches /v1/completions; SSE maps to Ollama chunks."""
        expected_prompt_tokens = 42
        expected_completion_tokens = 7
        expected_prompt_ns = 12_500_000
        expected_eval_ns = 85_000_000
        expected_total_ns = expected_prompt_ns + expected_eval_ns

        sse_lines: list[bytes | Exception] = [
            b": keep-alive\n",
            b"\n",
            _sse_data(
                {
                    "id": "cmpl-1",
                    "model": TEST_MODEL,
                    "choices": [{"index": 0, "text": "Hello", "finish_reason": None}],
                }
            ),
            b"\n",
            _sse_data(
                {
                    "id": "cmpl-1",
                    "model": TEST_MODEL,
                    "choices": [{"index": 0, "text": " world", "finish_reason": None}],
                }
            ),
            b"\n",
            _sse_data(
                {
                    "id": "cmpl-1",
                    "model": TEST_MODEL,
                    "choices": [{"index": 0, "text": "", "finish_reason": "stop"}],
                    "usage": {
                        "prompt_tokens": expected_prompt_tokens,
                        "completion_tokens": expected_completion_tokens,
                        "total_tokens": expected_prompt_tokens
                        + expected_completion_tokens,
                    },
                    "timings": {"prompt_ms": 12.5, "predicted_ms": 85.0},
                }
            ),
            b"\n",
            b"data: [DONE]\n",
            b"\n",
        ]
        session, captured = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        raw_prompt = (
            "<|turn>system\nSummarize concisely.<turn|>\n"
            "<|turn>user\nArticle body text.<turn|>\n"
            "<|turn>model\n"
        )
        payload = {
            "model": TEST_MODEL,
            "prompt": raw_prompt,
            "stream": True,
            "raw": True,
        }

        chunks = [chunk async for chunk in driver.generate_stream(payload)]

        assert captured["url"] == f"{TEST_BASE_URL}/v1/completions"
        assert captured["kwargs"].get("allow_redirects") is False
        sent = captured["json"]
        assert sent["prompt"] == raw_prompt
        assert sent["stream"] is True
        assert sent["stream_options"] == {"include_usage": True}
        assert sent["model"] == TEST_MODEL
        assert "raw" not in sent

        assert "".join(c["response"] for c in chunks) == "Hello world"
        done_chunks = [c for c in chunks if c.get("done") is True]
        assert len(done_chunks) == 1
        assert chunks[-1] is done_chunks[0]
        assert all(c["done"] is False for c in chunks[:-1])

        final = chunks[-1]
        assert final["model"] == TEST_MODEL
        assert final["done_reason"] == "stop"
        assert final["prompt_eval_count"] == expected_prompt_tokens
        assert final["eval_count"] == expected_completion_tokens
        assert final["prompt_eval_duration"] == expected_prompt_ns
        assert final["eval_duration"] == expected_eval_ns
        assert final["total_duration"] == expected_total_ns

    @pytest.mark.asyncio
    async def test_handles_separate_trailing_usage_chunk_before_done(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """OpenAI stream_options.include_usage emits usage in a choices=[] chunk before [DONE]."""
        expected_prompt_tokens = 128
        expected_completion_tokens = 64

        sse_lines: list[bytes | Exception] = [
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [{"index": 0, "text": "Part 1", "finish_reason": None}],
                }
            ),
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {"index": 0, "text": " Part 2", "finish_reason": "length"}
                    ],
                }
            ),
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [],
                    "usage": {
                        "prompt_tokens": expected_prompt_tokens,
                        "completion_tokens": expected_completion_tokens,
                        "total_tokens": expected_prompt_tokens
                        + expected_completion_tokens,
                    },
                }
            ),
            b"data: [DONE]\n",
        ]
        session, _ = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        payload = {
            "model": TEST_MODEL,
            "prompt": "<|turn>user\nHello<turn|>\n<|turn>model\n",
            "stream": True,
        }

        chunks = [chunk async for chunk in driver.generate_stream(payload)]

        assert "".join(c["response"] for c in chunks) == "Part 1 Part 2"
        done_chunks = [c for c in chunks if c.get("done") is True]
        assert len(done_chunks) == 1
        final = chunks[-1]
        assert final["done"] is True
        assert final["done_reason"] == "length"
        assert final["prompt_eval_count"] == expected_prompt_tokens
        assert final["eval_count"] == expected_completion_tokens

    @pytest.mark.asyncio
    async def test_maps_sampling_options_and_strips_ollama_runner_params(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """Sampling options map to OpenAI/llama.cpp fields; runner params are dropped."""
        expected_max_tokens = 512
        expected_temperature = 0.25
        expected_top_p = 0.9
        expected_top_k = 30
        expected_repeat_penalty = 1.12
        expected_stop = ["<turn|>", "\n\n"]
        expected_seed = 42

        sse_lines: list[bytes | Exception] = [
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [{"index": 0, "text": "ok", "finish_reason": "stop"}],
                }
            ),
            b"data: [DONE]\n",
        ]
        session, captured = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        payload = {
            "model": TEST_MODEL,
            "prompt": "<|turn>user\nHi<turn|>\n<|turn>model\n",
            "stream": True,
            "raw": True,
            "keep_alive": "24h",
            "options": {
                "num_predict": expected_max_tokens,
                "temperature": expected_temperature,
                "top_p": expected_top_p,
                "top_k": expected_top_k,
                "repeat_penalty": expected_repeat_penalty,
                "stop": expected_stop,
                "seed": expected_seed,
                "num_ctx": 8192,
                "num_batch": 1024,
                "num_gpu": 99,
                "num_keep": 0,
            },
        }

        _ = [chunk async for chunk in driver.generate_stream(payload)]

        sent = captured["json"]
        assert sent["max_tokens"] == expected_max_tokens
        assert sent["temperature"] == expected_temperature
        assert sent["top_p"] == expected_top_p
        assert sent["top_k"] == expected_top_k
        assert sent["repeat_penalty"] == expected_repeat_penalty
        assert sent["stop"] == expected_stop
        assert sent["seed"] == expected_seed
        assert FORBIDDEN_OLLAMA_KEYS.isdisjoint(sent.keys())

    @pytest.mark.asyncio
    async def test_maps_format_json_schema_to_llamacpp_json_schema(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """JSON schema format on /v1/completions uses llama.cpp's json_schema field."""
        schema = {
            "type": "object",
            "properties": {"summary": {"type": "string"}},
            "required": ["summary"],
        }
        sse_lines: list[bytes | Exception] = [
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {
                            "index": 0,
                            "text": '{"summary":"ok"}',
                            "finish_reason": "stop",
                        }
                    ],
                }
            ),
            b"data: [DONE]\n",
        ]
        session, captured = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        payload = {
            "model": TEST_MODEL,
            "prompt": "<|turn>user\nSummarize<turn|>\n<|turn>model\n",
            "stream": True,
            "format": schema,
        }

        _ = [chunk async for chunk in driver.generate_stream(payload)]

        sent = captured["json"]
        assert sent["json_schema"] == schema
        assert "format" not in sent

    @pytest.mark.asyncio
    async def test_skips_malformed_sse_json_line_and_completes(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """A corrupted SSE data line is skipped if the stream still finishes cleanly."""
        sse_lines: list[bytes | Exception] = [
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [{"index": 0, "text": "First", "finish_reason": None}],
                }
            ),
            b"data: {malformed-json\n",
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {"index": 0, "text": " Second", "finish_reason": "stop"}
                    ],
                }
            ),
            b"data: [DONE]\n",
        ]
        session, _ = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        payload = {
            "model": TEST_MODEL,
            "prompt": "<|turn>user\nTest<turn|>\n<|turn>model\n",
            "stream": True,
        }

        chunks = [chunk async for chunk in driver.generate_stream(payload)]

        assert "".join(c["response"] for c in chunks) == "First Second"
        assert chunks[-1]["done"] is True
        assert chunks[-1]["done_reason"] == "stop"


class TestGenerateStreamIncompleteAndErrors:
    """Validation, truncated SSE streams, HTTP errors, and context overflow."""

    @pytest.mark.asyncio
    async def test_raises_value_error_on_empty_prompt(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """Missing or empty prompt raises ValueError."""

        async def _consume() -> None:
            async for _ in driver.generate_stream({"prompt": "", "stream": True}):
                pass

        with pytest.raises(ValueError, match="prompt"):
            await _consume()

    @pytest.mark.asyncio
    async def test_raises_value_error_when_stream_false(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """Non-streaming payload raises ValueError on stream driver."""

        async def _consume() -> None:
            async for _ in driver.generate_stream({"prompt": "hi", "stream": False}):
                pass

        with pytest.raises(ValueError, match="stream"):
            await _consume()

    @pytest.mark.asyncio
    async def test_raises_runtime_error_on_eof_without_finish_reason_or_done(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """EOF after partial data without finish_reason or [DONE] raises RuntimeError."""
        sse_lines: list[bytes | Exception] = [
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {"index": 0, "text": "partial 1", "finish_reason": None}
                    ],
                }
            ),
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {"index": 0, "text": "partial 2", "finish_reason": None}
                    ],
                }
            ),
        ]
        session, _ = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        yielded: list[dict[str, Any]] = []

        async def _consume() -> None:
            async for chunk in driver.generate_stream(
                {"model": TEST_MODEL, "prompt": "hi", "stream": True}
            ):
                assert isinstance(chunk, dict)
                yielded.append(chunk)

        with pytest.raises(RuntimeError):
            await _consume()

        assert "".join(c["response"] for c in yielded) == "partial 1partial 2"

    @pytest.mark.asyncio
    async def test_raises_runtime_error_when_done_arrives_without_finish_reason(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """[DONE] sentinel without any prior finish_reason is treated as truncated."""
        sse_lines: list[bytes | Exception] = [
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [{"index": 0, "text": "cut off", "finish_reason": None}],
                }
            ),
            b"data: [DONE]\n",
        ]
        session, _ = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        async def _consume() -> None:
            async for _ in driver.generate_stream(
                {"model": TEST_MODEL, "prompt": "hi", "stream": True}
            ):
                pass

        with pytest.raises(RuntimeError):
            await _consume()

    @pytest.mark.asyncio
    async def test_raises_runtime_error_when_eof_after_finish_reason_without_done(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """EOF without data: [DONE] after finish_reason raises RuntimeError."""
        sse_lines: list[bytes | Exception] = [
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {"index": 0, "text": "almost", "finish_reason": "stop"}
                    ],
                }
            ),
        ]
        session, _ = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        async def _consume() -> None:
            async for _ in driver.generate_stream(
                {"model": TEST_MODEL, "prompt": "hi", "stream": True}
            ):
                pass

        with pytest.raises(RuntimeError):
            await _consume()

    @pytest.mark.asyncio
    async def test_raises_runtime_error_on_mid_stream_connection_drop(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """Mid-stream connection drop after partial data raises RuntimeError."""
        sse_lines: list[bytes | Exception] = [
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [{"index": 0, "text": "partial", "finish_reason": None}],
                }
            ),
            aiohttp.ClientConnectionError("peer reset connection"),
        ]
        session, _ = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        yielded: list[dict[str, Any]] = []

        async def _consume() -> None:
            async for chunk in driver.generate_stream(
                {"model": TEST_MODEL, "prompt": "hi", "stream": True}
            ):
                assert isinstance(chunk, dict)
                yielded.append(chunk)

        with pytest.raises(RuntimeError):
            await _consume()

        assert len(yielded) == 1

    @pytest.mark.asyncio
    async def test_propagates_connection_error_before_any_data(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """Connection error before any SSE data propagates ClientConnectionError."""
        sse_lines: list[bytes | Exception] = [
            aiohttp.ClientConnectionError("connection refused before data"),
        ]
        session, _ = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        async def _consume() -> None:
            async for _ in driver.generate_stream(
                {"model": TEST_MODEL, "prompt": "hi", "stream": True}
            ):
                pass

        with pytest.raises(
            aiohttp.ClientConnectionError, match="connection refused before data"
        ):
            await _consume()

    @pytest.mark.asyncio
    async def test_raises_runtime_error_on_http_500(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """Non-200 server errors raise RuntimeError."""
        session, _ = _make_mock_session(
            status=HTTPStatus.INTERNAL_SERVER_ERROR,
            text_body="internal server failure",
        )
        driver.session = session

        async def _consume() -> None:
            async for _ in driver.generate_stream(
                {"model": TEST_MODEL, "prompt": "hi", "stream": True}
            ):
                pass

        with pytest.raises(RuntimeError, match="500"):
            await _consume()

    @pytest.mark.asyncio
    async def test_raises_context_length_exceeded_on_http_400(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """HTTP 400 exceed_context_size_error raises ContextLengthExceededError."""
        session, _ = _make_mock_session(
            status=HTTPStatus.BAD_REQUEST,
            text_body=CONTEXT_OVERFLOW_BODY,
        )
        driver.session = session

        yielded: list[dict[str, Any]] = []

        async def _consume() -> None:
            async for chunk in driver.generate_stream(
                {"model": TEST_MODEL, "prompt": "x" * 100, "stream": True}
            ):
                assert isinstance(chunk, dict)
                yielded.append(chunk)

        with pytest.raises(ContextLengthExceededError):
            await _consume()

        assert yielded == []

    @pytest.mark.asyncio
    async def test_raises_generic_runtime_error_on_non_overflow_http_400(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """HTTP 400 with another error type raises RuntimeError, not ContextLengthExceededError."""
        session, _ = _make_mock_session(
            status=HTTPStatus.BAD_REQUEST,
            text_body=INVALID_REQUEST_400_BODY,
        )
        driver.session = session

        async def _consume() -> None:
            async for _ in driver.generate_stream(
                {"model": TEST_MODEL, "prompt": "hi", "stream": True}
            ):
                pass

        with pytest.raises(RuntimeError) as exc_info:
            await _consume()

        assert not isinstance(exc_info.value, ContextLengthExceededError)


class TestChatGenerate:
    """Non-streaming chat via POST /v1/chat/completions."""

    @pytest.mark.asyncio
    async def test_posts_to_v1_chat_completions_and_maps_response(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """Messages reach /v1/chat/completions; response maps to Ollama /api/chat shape."""
        expected_prompt_tokens = 120
        expected_completion_tokens = 35
        expected_prompt_ns = 45_000_000
        expected_eval_ns = 210_500_000
        expected_total_ns = expected_prompt_ns + expected_eval_ns

        upstream_body = {
            "id": "chatcmpl-1",
            "model": TEST_MODEL,
            "choices": [
                {
                    "index": 0,
                    "message": {
                        "role": "assistant",
                        "content": "Here is the answer.",
                    },
                    "finish_reason": "stop",
                }
            ],
            "usage": {
                "prompt_tokens": expected_prompt_tokens,
                "completion_tokens": expected_completion_tokens,
                "total_tokens": expected_prompt_tokens + expected_completion_tokens,
            },
            "timings": {"prompt_ms": 45.0, "predicted_ms": 210.5},
        }
        session, captured = _make_mock_session(json_body=upstream_body)
        driver.session = session

        messages = [
            {"role": "system", "content": "Be helpful."},
            {"role": "user", "content": "What happened today?"},
        ]
        result = await driver.chat_generate(
            {"model": TEST_MODEL, "messages": messages, "stream": False}
        )

        assert captured["url"] == f"{TEST_BASE_URL}/v1/chat/completions"
        assert captured["kwargs"].get("allow_redirects") is False
        sent = captured["json"]
        assert sent["model"] == TEST_MODEL
        assert sent["messages"] == messages
        assert sent["stream"] is False
        assert "prompt" not in sent
        assert "raw" not in sent
        assert "tools" not in sent

        assert result["model"] == TEST_MODEL
        assert result["message"]["role"] == "assistant"
        assert result["message"]["content"] == "Here is the answer."
        assert not result["message"].get("thinking")
        assert result["done"] is True
        assert result["done_reason"] == "stop"
        assert result["prompt_eval_count"] == expected_prompt_tokens
        assert result["eval_count"] == expected_completion_tokens
        assert result["prompt_eval_duration"] == expected_prompt_ns
        assert result["eval_duration"] == expected_eval_ns
        assert result["total_duration"] == expected_total_ns

    @pytest.mark.asyncio
    @pytest.mark.parametrize(
        "think_fields",
        [
            pytest.param({}, id="absent"),
            pytest.param({"think": None}, id="none"),
        ],
    )
    async def test_omits_thinking_fields_when_think_absent_or_none(
        self, driver: LlamaCppStreamDriver, think_fields: dict[str, Any]
    ) -> None:
        """Non-streaming chat without think (or think=None) omits thinking fields."""
        upstream_body = {
            "model": TEST_MODEL,
            "choices": [
                {
                    "index": 0,
                    "message": {"role": "assistant", "content": "ok"},
                    "finish_reason": "stop",
                }
            ],
        }
        session, captured = _make_mock_session(json_body=upstream_body)
        driver.session = session

        payload: dict[str, Any] = {
            "model": TEST_MODEL,
            "messages": [{"role": "user", "content": "hi"}],
            **think_fields,
        }
        await driver.chat_generate(payload)

        sent = captured["json"]
        assert "chat_template_kwargs" not in sent
        assert "thinking_budget_tokens" not in sent
        assert "think" not in sent

    @pytest.mark.asyncio
    @pytest.mark.parametrize("think_value", [False, True])
    async def test_maps_think_bool_to_chat_template_kwargs(
        self, driver: LlamaCppStreamDriver, think_value: bool
    ) -> None:
        """Explicit think=False/True maps to chat_template_kwargs.enable_thinking."""
        upstream_body = {
            "model": TEST_MODEL,
            "choices": [
                {
                    "index": 0,
                    "message": {"role": "assistant", "content": "ok"},
                    "finish_reason": "stop",
                }
            ],
        }
        session, captured = _make_mock_session(json_body=upstream_body)
        driver.session = session

        await driver.chat_generate(
            {
                "model": TEST_MODEL,
                "messages": [{"role": "user", "content": "hi"}],
                "think": think_value,
            }
        )

        assert captured["json"]["chat_template_kwargs"] == {
            "enable_thinking": think_value
        }
        assert "think" not in captured["json"]
        # Gemma 4 grammars on llama.cpp still open a thought channel unless the
        # reasoning budget is zero, so disabling thinking must also zero it.
        if think_value:
            assert "thinking_budget_tokens" not in captured["json"]
        else:
            assert captured["json"]["thinking_budget_tokens"] == 0

    @pytest.mark.asyncio
    @pytest.mark.parametrize(
        "think_fields",
        [
            pytest.param({}, id="absent"),
            pytest.param({"think": None}, id="none"),
        ],
    )
    async def test_maps_format_json_schema_without_forcing_thinking_off(
        self, driver: LlamaCppStreamDriver, think_fields: dict[str, Any]
    ) -> None:
        """JSON schema format maps to response_format without forcing thinking off."""
        schema = {
            "type": "object",
            "properties": {"intent": {"type": "string"}},
            "required": ["intent"],
        }
        upstream_body = {
            "model": TEST_MODEL,
            "choices": [
                {
                    "index": 0,
                    "message": {"role": "assistant", "content": '{"intent":"summary"}'},
                    "finish_reason": "stop",
                }
            ],
        }
        session, captured = _make_mock_session(json_body=upstream_body)
        driver.session = session

        payload: dict[str, Any] = {
            "model": TEST_MODEL,
            "messages": [{"role": "user", "content": "classify"}],
            "format": schema,
            **think_fields,
        }

        await driver.chat_generate(payload)

        sent = captured["json"]
        assert "format" not in sent
        assert "think" not in sent
        response_format = sent["response_format"]
        assert response_format["type"] == "json_schema"
        assert isinstance(response_format["json_schema"]["name"], str)
        assert response_format["json_schema"]["name"]
        assert response_format["json_schema"]["schema"] == schema
        assert "chat_template_kwargs" not in sent
        assert "thinking_budget_tokens" not in sent

    @pytest.mark.asyncio
    @pytest.mark.parametrize("think_value", [False, True])
    async def test_maps_format_json_schema_and_respects_explicit_think(
        self, driver: LlamaCppStreamDriver, think_value: bool
    ) -> None:
        """JSON schema format forwards explicit think=True/False like plain chat."""
        schema = {
            "type": "object",
            "properties": {"intent": {"type": "string"}},
            "required": ["intent"],
        }
        upstream_body = {
            "model": TEST_MODEL,
            "choices": [
                {
                    "index": 0,
                    "message": {"role": "assistant", "content": '{"intent":"summary"}'},
                    "finish_reason": "stop",
                }
            ],
        }
        session, captured = _make_mock_session(json_body=upstream_body)
        driver.session = session

        await driver.chat_generate(
            {
                "model": TEST_MODEL,
                "messages": [{"role": "user", "content": "classify"}],
                "format": schema,
                "think": think_value,
            }
        )

        sent = captured["json"]
        assert "format" not in sent
        assert "think" not in sent
        assert sent["response_format"]["type"] == "json_schema"
        assert sent["response_format"]["json_schema"]["schema"] == schema
        assert sent["chat_template_kwargs"] == {"enable_thinking": think_value}
        if think_value:
            assert "thinking_budget_tokens" not in sent
        else:
            assert sent["thinking_budget_tokens"] == 0

    @pytest.mark.asyncio
    async def test_maps_format_json_object_without_forcing_thinking_off(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """String format='json' maps to json_object without forcing thinking off."""
        upstream_body = {
            "model": TEST_MODEL,
            "choices": [
                {
                    "index": 0,
                    "message": {"role": "assistant", "content": '{"ok":true}'},
                    "finish_reason": "stop",
                }
            ],
        }
        session, captured = _make_mock_session(json_body=upstream_body)
        driver.session = session

        await driver.chat_generate(
            {
                "model": TEST_MODEL,
                "messages": [{"role": "user", "content": "return json"}],
                "format": "json",
            }
        )

        sent = captured["json"]
        assert "format" not in sent
        assert sent["response_format"] == {"type": "json_object"}
        assert "chat_template_kwargs" not in sent
        assert "thinking_budget_tokens" not in sent

    @pytest.mark.asyncio
    async def test_maps_reasoning_content_to_message_thinking(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """choices[0].message.reasoning_content maps to message.thinking."""
        upstream_body = {
            "model": TEST_MODEL,
            "choices": [
                {
                    "index": 0,
                    "message": {
                        "role": "assistant",
                        "content": "Final answer.",
                        "reasoning_content": "Let me analyze the constraints first.",
                    },
                    "finish_reason": "stop",
                }
            ],
            "usage": {"prompt_tokens": 20, "completion_tokens": 15, "total_tokens": 35},
        }
        session, _ = _make_mock_session(json_body=upstream_body)
        driver.session = session

        result = await driver.chat_generate(
            {
                "model": TEST_MODEL,
                "messages": [{"role": "user", "content": "Explain"}],
                "think": True,
            }
        )

        assert result["message"]["content"] == "Final answer."
        assert result["message"]["thinking"] == "Let me analyze the constraints first."

    @pytest.mark.asyncio
    async def test_sends_an_earlier_tool_turn_in_the_openai_shape(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """llama-server rejects a tool call without a type or arguments."""
        session, captured = _make_mock_session(
            json_body={
                "model": TEST_MODEL,
                "choices": [
                    {
                        "index": 0,
                        "message": {"role": "assistant", "content": "ok"},
                        "finish_reason": "stop",
                    }
                ],
            }
        )
        driver.session = session
        user = {"role": "user", "content": "What changed?"}
        tool = {
            "role": "tool",
            "name": "search",
            "tool_call_id": "search|query=x",
            "content": "one article",
        }
        calls = [
            {"function": {"name": "search", "arguments": {"query": "図書館"}}},
            {"function": {"name": "latest"}},
        ]

        await driver.chat_generate(
            {
                "model": TEST_MODEL,
                "messages": [
                    user,
                    {"role": "assistant", "content": "", "tool_calls": calls},
                    tool,
                ],
            }
        )

        sent = captured["json"]["messages"]
        assert sent[0] == user
        assert sent[2] == tool
        assert sent[1]["tool_calls"] == [
            {
                "type": "function",
                "function": {"name": "search", "arguments": '{"query": "図書館"}'},
            },
            {"type": "function", "function": {"name": "latest", "arguments": "{}"}},
        ]

    @pytest.mark.asyncio
    async def test_forwards_tools_and_decodes_tool_call_arguments_to_dict(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """tools pass through and OpenAI JSON-string tool_calls.arguments decode to dicts."""
        tools = [
            {
                "type": "function",
                "function": {
                    "name": "search_articles",
                    "description": "Search news articles",
                    "parameters": {
                        "type": "object",
                        "properties": {
                            "query": {"type": "string"},
                            "limit": {"type": "integer"},
                        },
                        "required": ["query"],
                    },
                },
            }
        ]
        upstream_body = {
            "model": TEST_MODEL,
            "choices": [
                {
                    "index": 0,
                    "message": {
                        "role": "assistant",
                        "content": None,
                        "tool_calls": [
                            {
                                "id": "call_1",
                                "type": "function",
                                "function": {
                                    "name": "search_articles",
                                    "arguments": '{"query": "semiconductor", "limit": 5}',
                                },
                            }
                        ],
                    },
                    "finish_reason": "tool_calls",
                }
            ],
            "usage": {"prompt_tokens": 80, "completion_tokens": 18, "total_tokens": 98},
        }
        session, captured = _make_mock_session(json_body=upstream_body)
        driver.session = session

        result = await driver.chat_generate(
            {
                "model": TEST_MODEL,
                "messages": [{"role": "user", "content": "Find semiconductor news"}],
                "tools": tools,
            }
        )

        assert captured["json"]["tools"] == tools
        assert result["message"]["role"] == "assistant"
        assert result["message"]["content"] == ""
        tool_calls = result["message"]["tool_calls"]
        assert len(tool_calls) == 1
        assert tool_calls[0]["function"]["name"] == "search_articles"
        assert tool_calls[0]["function"]["arguments"] == {
            "query": "semiconductor",
            "limit": 5,
        }
        assert result["done"] is True
        assert result["done_reason"] == "tool_calls"

    @pytest.mark.asyncio
    async def test_merges_config_defaults_and_strips_ollama_runner_params(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """Config defaults merge with caller overrides; runner params and keep_alive are stripped."""
        base_opts = driver.config.get_llm_options()
        caller_num_predict = 2048
        caller_temperature = 0.15
        caller_seed = 7

        upstream_body = {
            "model": TEST_MODEL,
            "choices": [
                {
                    "index": 0,
                    "message": {"role": "assistant", "content": "ok"},
                    "finish_reason": "stop",
                }
            ],
        }
        session, captured = _make_mock_session(json_body=upstream_body)
        driver.session = session

        await driver.chat_generate(
            {
                "model": TEST_MODEL,
                "messages": [{"role": "user", "content": "hi"}],
                "keep_alive": "24h",
                "options": {
                    "num_predict": caller_num_predict,
                    "temperature": caller_temperature,
                    "seed": caller_seed,
                    "num_ctx": 65536,
                    "num_batch": 2048,
                    "num_gpu": 0,
                    "num_keep": 10,
                },
            }
        )

        sent = captured["json"]
        assert sent["max_tokens"] == caller_num_predict
        assert sent["temperature"] == caller_temperature
        assert sent["seed"] == caller_seed
        assert sent["top_p"] == base_opts["top_p"]
        assert sent["top_k"] == base_opts["top_k"]
        assert sent["repeat_penalty"] == base_opts["repeat_penalty"]
        assert sent["stop"] == base_opts["stop"]
        assert FORBIDDEN_OLLAMA_KEYS.isdisjoint(sent.keys())

    @pytest.mark.asyncio
    async def test_raises_value_error_when_messages_missing_or_empty(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """Empty messages list raises ValueError."""
        with pytest.raises(ValueError, match="messages"):
            await driver.chat_generate({"model": TEST_MODEL, "messages": []})

    @pytest.mark.asyncio
    async def test_raises_context_length_exceeded_on_http_400(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """HTTP 400 exceed_context_size_error raises ContextLengthExceededError."""
        session, _ = _make_mock_session(
            status=HTTPStatus.BAD_REQUEST,
            text_body=CONTEXT_OVERFLOW_BODY,
        )
        driver.session = session

        with pytest.raises(ContextLengthExceededError):
            await driver.chat_generate(
                {
                    "model": TEST_MODEL,
                    "messages": [{"role": "user", "content": "very long"}],
                }
            )

    @pytest.mark.asyncio
    async def test_raises_runtime_error_on_http_500(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """HTTP 500 raises RuntimeError."""
        session, _ = _make_mock_session(
            status=HTTPStatus.INTERNAL_SERVER_ERROR,
            text_body="upstream crashed",
        )
        driver.session = session

        with pytest.raises(RuntimeError, match="500"):
            await driver.chat_generate(
                {
                    "model": TEST_MODEL,
                    "messages": [{"role": "user", "content": "hi"}],
                }
            )


class TestChatStream:
    """Streaming chat via POST /v1/chat/completions with SSE decoding."""

    @pytest.mark.asyncio
    async def test_streams_sse_content_and_forces_thinking_off(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """chat_stream posts to /v1/chat/completions, forces thinking off, and yields Ollama chunks."""
        expected_prompt_tokens = 30
        expected_completion_tokens = 5
        expected_prompt_ns = 10_000_000
        expected_eval_ns = 50_000_000
        expected_total_ns = expected_prompt_ns + expected_eval_ns

        sse_lines: list[bytes | Exception] = [
            _sse_data(
                {
                    "id": "chatcmpl-1",
                    "model": TEST_MODEL,
                    "choices": [
                        {
                            "index": 0,
                            "delta": {"role": "assistant", "content": "Hello"},
                            "finish_reason": None,
                        }
                    ],
                }
            ),
            b"\n",
            _sse_data(
                {
                    "id": "chatcmpl-1",
                    "model": TEST_MODEL,
                    "choices": [
                        {
                            "index": 0,
                            "delta": {"content": " world"},
                            "finish_reason": None,
                        }
                    ],
                }
            ),
            b"\n",
            _sse_data(
                {
                    "id": "chatcmpl-1",
                    "model": TEST_MODEL,
                    "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
                }
            ),
            b"\n",
            _sse_data(
                {
                    "id": "chatcmpl-1",
                    "model": TEST_MODEL,
                    "choices": [],
                    "usage": {
                        "prompt_tokens": expected_prompt_tokens,
                        "completion_tokens": expected_completion_tokens,
                        "total_tokens": expected_prompt_tokens
                        + expected_completion_tokens,
                    },
                    "timings": {"prompt_ms": 10.0, "predicted_ms": 50.0},
                }
            ),
            b"\n",
            b"data: [DONE]\n",
        ]
        session, captured = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        messages = [{"role": "user", "content": "Say hello"}]
        chunks = [
            chunk
            async for chunk in driver.chat_stream(
                {"model": TEST_MODEL, "messages": messages}
            )
        ]

        assert captured["url"] == f"{TEST_BASE_URL}/v1/chat/completions"
        assert captured["kwargs"].get("allow_redirects") is False
        sent = captured["json"]
        assert sent["model"] == TEST_MODEL
        assert sent["messages"] == messages
        assert sent["stream"] is True
        assert sent["stream_options"] == {"include_usage": True}
        assert sent["chat_template_kwargs"] == {"enable_thinking": False}
        assert sent["thinking_budget_tokens"] == 0
        assert "think" not in sent
        assert "prompt" not in sent
        assert "raw" not in sent

        assert all(c["message"]["role"] == "assistant" for c in chunks)
        assert "".join(c["message"]["content"] for c in chunks) == "Hello world"
        done_chunks = [c for c in chunks if c.get("done") is True]
        assert len(done_chunks) == 1
        assert chunks[-1] is done_chunks[0]
        assert all(c["done"] is False for c in chunks[:-1])

        final = chunks[-1]
        assert final["model"] == TEST_MODEL
        assert final["done_reason"] == "stop"
        assert final["prompt_eval_count"] == expected_prompt_tokens
        assert final["eval_count"] == expected_completion_tokens
        assert final["prompt_eval_duration"] == expected_prompt_ns
        assert final["eval_duration"] == expected_eval_ns
        assert final["total_duration"] == expected_total_ns

    @pytest.mark.asyncio
    @pytest.mark.parametrize(
        "think_fields",
        [
            pytest.param({}, id="absent"),
            pytest.param({"think": None}, id="none"),
            pytest.param({"think": False}, id="false"),
            pytest.param({"think": True}, id="true"),
        ],
    )
    async def test_forces_thinking_off_regardless_of_think_value(
        self, driver: LlamaCppStreamDriver, think_fields: dict[str, Any]
    ) -> None:
        """chat_stream always disables thinking regardless of payload think value."""
        sse_lines: list[bytes | Exception] = [
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {
                            "index": 0,
                            "delta": {"role": "assistant", "content": "ok"},
                            "finish_reason": "stop",
                        }
                    ],
                }
            ),
            b"data: [DONE]\n",
        ]
        session, captured = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        payload: dict[str, Any] = {
            "model": TEST_MODEL,
            "messages": [{"role": "user", "content": "hi"}],
            **think_fields,
        }
        _ = [chunk async for chunk in driver.chat_stream(payload)]

        assert captured["json"]["chat_template_kwargs"] == {"enable_thinking": False}
        assert captured["json"]["thinking_budget_tokens"] == 0
        assert "think" not in captured["json"]

    @pytest.mark.asyncio
    async def test_streams_delta_reasoning_content_as_message_thinking(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """delta.reasoning_content maps to message.thinking in streamed Ollama chunks."""
        sse_lines: list[bytes | Exception] = [
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {
                            "index": 0,
                            "delta": {
                                "role": "assistant",
                                "reasoning_content": "Step 1. ",
                            },
                            "finish_reason": None,
                        }
                    ],
                }
            ),
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {
                            "index": 0,
                            "delta": {"reasoning_content": "Step 2."},
                            "finish_reason": None,
                        }
                    ],
                }
            ),
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {
                            "index": 0,
                            "delta": {"content": "Answer."},
                            "finish_reason": None,
                        }
                    ],
                }
            ),
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
                }
            ),
            b"data: [DONE]\n",
        ]
        session, _ = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        chunks = [
            chunk
            async for chunk in driver.chat_stream(
                {"model": TEST_MODEL, "messages": [{"role": "user", "content": "hi"}]}
            )
        ]

        assert (
            "".join(c["message"].get("thinking", "") for c in chunks)
            == "Step 1. Step 2."
        )
        assert "".join(c["message"].get("content", "") for c in chunks) == "Answer."
        assert chunks[-1]["done"] is True
        assert chunks[-1]["done_reason"] == "stop"

    @pytest.mark.asyncio
    async def test_streams_fragmented_tool_calls_and_decodes_arguments_to_dict(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """Streamed JSON-string tool call argument fragments assemble and decode to dicts."""
        tools = [
            {
                "type": "function",
                "function": {
                    "name": "search_articles",
                    "description": "Search news articles",
                    "parameters": {
                        "type": "object",
                        "properties": {"query": {"type": "string"}},
                        "required": ["query"],
                    },
                },
            }
        ]
        sse_lines: list[bytes | Exception] = [
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {
                            "index": 0,
                            "delta": {
                                "role": "assistant",
                                "tool_calls": [
                                    {
                                        "index": 0,
                                        "id": "call_1",
                                        "type": "function",
                                        "function": {
                                            "name": "search_articles",
                                            "arguments": '{"query":',
                                        },
                                    }
                                ],
                            },
                            "finish_reason": None,
                        }
                    ],
                }
            ),
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {
                            "index": 0,
                            "delta": {
                                "tool_calls": [
                                    {
                                        "index": 0,
                                        "function": {"arguments": ' "rust"}'},
                                    }
                                ]
                            },
                            "finish_reason": None,
                        }
                    ],
                }
            ),
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {"index": 0, "delta": {}, "finish_reason": "tool_calls"}
                    ],
                }
            ),
            b"data: [DONE]\n",
        ]
        session, captured = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        chunks = [
            chunk
            async for chunk in driver.chat_stream(
                {
                    "model": TEST_MODEL,
                    "messages": [{"role": "user", "content": "Search rust"}],
                    "tools": tools,
                }
            )
        ]

        assert captured["json"]["tools"] == tools
        emitted_tool_calls = [
            tc
            for chunk in chunks
            for tc in chunk.get("message", {}).get("tool_calls", [])
        ]
        assert len(emitted_tool_calls) == 1
        assert emitted_tool_calls[0]["function"]["name"] == "search_articles"
        assert emitted_tool_calls[0]["function"]["arguments"] == {"query": "rust"}
        assert chunks[-1]["done"] is True
        assert chunks[-1]["done_reason"] == "tool_calls"

    @pytest.mark.asyncio
    async def test_maps_format_json_schema_and_strips_runner_params(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """chat_stream maps format schema to response_format and strips runner params."""
        schema = {
            "type": "object",
            "properties": {"answer": {"type": "string"}},
            "required": ["answer"],
        }
        caller_num_predict = 1024
        caller_temperature = 0.2
        sse_lines: list[bytes | Exception] = [
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {
                            "index": 0,
                            "delta": {
                                "role": "assistant",
                                "content": '{"answer":"ok"}',
                            },
                            "finish_reason": "stop",
                        }
                    ],
                }
            ),
            b"data: [DONE]\n",
        ]
        session, captured = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        _ = [
            chunk
            async for chunk in driver.chat_stream(
                {
                    "model": TEST_MODEL,
                    "messages": [{"role": "user", "content": "hi"}],
                    "format": schema,
                    "keep_alive": "5m",
                    "options": {
                        "num_predict": caller_num_predict,
                        "temperature": caller_temperature,
                        "num_ctx": 32768,
                        "num_batch": 512,
                        "num_gpu": 0,
                        "num_keep": 4,
                    },
                }
            )
        ]

        sent = captured["json"]
        assert sent["max_tokens"] == caller_num_predict
        assert sent["temperature"] == caller_temperature
        assert sent["response_format"]["type"] == "json_schema"
        assert isinstance(sent["response_format"]["json_schema"]["name"], str)
        assert sent["response_format"]["json_schema"]["name"]
        assert sent["response_format"]["json_schema"]["schema"] == schema
        assert sent["chat_template_kwargs"] == {"enable_thinking": False}
        assert sent["thinking_budget_tokens"] == 0
        assert "format" not in sent
        assert FORBIDDEN_OLLAMA_KEYS.isdisjoint(sent.keys())

    @pytest.mark.asyncio
    async def test_raises_runtime_error_when_chat_stream_ends_incomplete(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """Truncated chat SSE stream without finish_reason or [DONE] raises RuntimeError."""
        sse_lines: list[bytes | Exception] = [
            _sse_data(
                {
                    "model": TEST_MODEL,
                    "choices": [
                        {
                            "index": 0,
                            "delta": {"role": "assistant", "content": "partial"},
                            "finish_reason": None,
                        }
                    ],
                }
            ),
        ]
        session, _ = _make_mock_session(stream_items=sse_lines)
        driver.session = session

        async def _consume() -> None:
            async for _ in driver.chat_stream(
                {"model": TEST_MODEL, "messages": [{"role": "user", "content": "hi"}]}
            ):
                pass

        with pytest.raises(RuntimeError):
            await _consume()

    @pytest.mark.asyncio
    async def test_raises_value_error_when_messages_missing_or_empty(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """Empty messages list raises ValueError."""

        async def _consume() -> None:
            async for _ in driver.chat_stream({"model": TEST_MODEL, "messages": []}):
                pass

        with pytest.raises(ValueError, match="messages"):
            await _consume()

    @pytest.mark.asyncio
    async def test_raises_context_length_exceeded_on_http_400(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """HTTP 400 exceed_context_size_error raises ContextLengthExceededError."""
        session, _ = _make_mock_session(
            status=HTTPStatus.BAD_REQUEST,
            text_body=CONTEXT_OVERFLOW_BODY,
        )
        driver.session = session

        async def _consume() -> None:
            async for _ in driver.chat_stream(
                {"model": TEST_MODEL, "messages": [{"role": "user", "content": "long"}]}
            ):
                pass

        with pytest.raises(ContextLengthExceededError):
            await _consume()

    @pytest.mark.asyncio
    async def test_raises_runtime_error_on_http_500(
        self, driver: LlamaCppStreamDriver
    ) -> None:
        """HTTP 500 raises RuntimeError."""
        session, _ = _make_mock_session(
            status=HTTPStatus.INTERNAL_SERVER_ERROR,
            text_body="server overloaded",
        )
        driver.session = session

        async def _consume() -> None:
            async for _ in driver.chat_stream(
                {"model": TEST_MODEL, "messages": [{"role": "user", "content": "hi"}]}
            ):
                pass

        with pytest.raises(RuntimeError, match="500"):
            await _consume()
