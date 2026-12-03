"""Tests for LlamaCppDriver non-streaming completions and model listing (ADR-001066)."""

from http import HTTPStatus
from pathlib import Path
from typing import Any
from unittest.mock import AsyncMock, patch

import pytest
from aiohttp import web
from aiohttp.test_utils import TestServer
from news_creator.driver.llamacpp_driver import (
    ContextLengthExceededError,
    LlamaCppDriver,
)

from news_creator.config.config import NewsCreatorConfig

pytestmark = pytest.mark.usefixtures("dummy_redis_password_file")

RAW_GEMMA_PROMPT = (
    "<|turn>user\nSummarize the article in three bullet points.<turn|>\n<|turn>model\n"
)


def _make_config(
    service_url: str,
    *,
    timeout_seconds: int = 30,
    extra_env: dict[str, str] | None = None,
) -> NewsCreatorConfig:
    env = {
        "LLM_BACKEND": "llamacpp",
        "LLM_SERVICE_URL": service_url,
        "LLM_TIMEOUT_SECONDS": str(timeout_seconds),
    }
    if extra_env:
        env.update(extra_env)
    with patch.dict("os.environ", env):
        return NewsCreatorConfig()


@pytest.mark.asyncio
async def test_initialize_applies_timeout_and_optional_bearer_token(
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """initialize() configures ClientTimeout read timeout and attaches bearer token when set."""
    expected_timeout_seconds = 45
    token_file = tmp_path / "inference.token"
    token_file.write_text("proxy-token-123\n", encoding="utf-8")
    monkeypatch.delenv("INFERENCE_AUTH", raising=False)
    monkeypatch.setenv("INFERENCE_SERVICE_TOKEN_FILE", str(token_file))

    config = _make_config(
        "http://localhost:11435",
        timeout_seconds=expected_timeout_seconds,
    )
    driver = LlamaCppDriver(config)
    await driver.initialize()
    try:
        assert driver.session is not None
        timeout = driver.session.timeout
        assert expected_timeout_seconds in {timeout.sock_read, timeout.total}
        assert driver.session.headers.get("Authorization") == "Bearer proxy-token-123"
    finally:
        await driver.cleanup()


@pytest.mark.asyncio
async def test_generate_posts_raw_prompt_verbatim_to_v1_completions() -> None:
    """generate() POSTs the already-templated Gemma-4 prompt verbatim to /v1/completions."""
    captured_requests: list[dict[str, Any]] = []
    captured_paths: list[str] = []

    async def completions_handler(request: web.Request) -> web.Response:
        captured_paths.append(request.path)
        body = await request.json()
        captured_requests.append(body)
        return web.json_response(
            {
                "id": "cmpl-001",
                "object": "text_completion",
                "model": "gemma4-e4b-q4km",
                "choices": [
                    {
                        "text": "Summary output.",
                        "index": 0,
                        "finish_reason": "stop",
                    }
                ],
                "usage": {"prompt_tokens": 24, "completion_tokens": 4},
            }
        )

    app = web.Application()
    app.router.add_post("/v1/completions", completions_handler)
    server = TestServer(app)
    await server.start_server()

    driver = LlamaCppDriver(_make_config(f"http://{server.host}:{server.port}"))
    try:
        result = await driver.generate(
            {
                "model": "gemma4-e4b-q4km",
                "prompt": RAW_GEMMA_PROMPT,
                "stream": False,
                "raw": True,
                "options": {},
            }
        )

        assert captured_paths == ["/v1/completions"]
        assert len(captured_requests) == 1
        sent = captured_requests[0]
        assert sent["prompt"] == RAW_GEMMA_PROMPT
        assert sent["model"] == "gemma4-e4b-q4km"
        assert sent["stream"] is False
        assert "messages" not in sent
        assert "raw" not in sent
        assert result["response"] == "Summary output."
        assert result["done"] is True
    finally:
        await driver.cleanup()
        await server.close()


@pytest.mark.asyncio
async def test_generate_maps_options_and_drops_ollama_only_fields() -> None:
    """Ollama sampling options map to llama.cpp completion fields; runner/keep_alive fields are dropped."""
    captured_requests: list[dict[str, Any]] = []
    expected_max_tokens = 512
    expected_temperature = 0.3
    expected_top_p = 0.9
    expected_top_k = 40
    expected_repeat_penalty = 1.15
    expected_seed = 42
    expected_stop = ["<turn|>", "\n\n"]

    async def completions_handler(request: web.Request) -> web.Response:
        captured_requests.append(await request.json())
        return web.json_response(
            {
                "model": "gemma4-e4b-q4km",
                "choices": [{"text": "ok", "index": 0, "finish_reason": "stop"}],
                "usage": {"prompt_tokens": 10, "completion_tokens": 1},
            }
        )

    app = web.Application()
    app.router.add_post("/v1/completions", completions_handler)
    server = TestServer(app)
    await server.start_server()

    driver = LlamaCppDriver(_make_config(f"http://{server.host}:{server.port}"))
    try:
        await driver.generate(
            {
                "model": "gemma4-e4b-q4km",
                "prompt": RAW_GEMMA_PROMPT,
                "stream": False,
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
                    "num_ctx": 12288,
                    "num_batch": 1024,
                    "num_gpu": 99,
                    "num_keep": 0,
                },
            }
        )

        assert len(captured_requests) == 1
        sent = captured_requests[0]
        assert sent["max_tokens"] == expected_max_tokens
        assert sent["temperature"] == expected_temperature
        assert sent["top_p"] == expected_top_p
        assert sent["top_k"] == expected_top_k
        assert sent["repeat_penalty"] == expected_repeat_penalty
        assert sent["stop"] == expected_stop
        assert sent["seed"] == expected_seed

        for forbidden_key in (
            "options",
            "num_predict",
            "num_ctx",
            "num_batch",
            "num_gpu",
            "num_keep",
            "keep_alive",
            "raw",
        ):
            assert forbidden_key not in sent, (
                f"Ollama-only field {forbidden_key!r} must not be sent to llama-server"
            )
    finally:
        await driver.cleanup()
        await server.close()


@pytest.mark.asyncio
async def test_generate_maps_json_schema_dict_format_to_json_schema() -> None:
    """An Ollama dict 'format' maps to llama.cpp extension field 'json_schema'."""
    captured_requests: list[dict[str, Any]] = []
    schema = {
        "type": "object",
        "properties": {"title": {"type": "string"}},
        "required": ["title"],
    }

    async def completions_handler(request: web.Request) -> web.Response:
        captured_requests.append(await request.json())
        return web.json_response(
            {
                "model": "gemma4-e4b-q4km",
                "choices": [
                    {"text": '{"title": "News"}', "index": 0, "finish_reason": "stop"}
                ],
            }
        )

    app = web.Application()
    app.router.add_post("/v1/completions", completions_handler)
    server = TestServer(app)
    await server.start_server()

    driver = LlamaCppDriver(_make_config(f"http://{server.host}:{server.port}"))
    try:
        await driver.generate(
            {
                "model": "gemma4-e4b-q4km",
                "prompt": RAW_GEMMA_PROMPT,
                "stream": False,
                "format": schema,
                "options": {},
            }
        )

        sent = captured_requests[0]
        assert sent["json_schema"] == schema
        assert "format" not in sent
    finally:
        await driver.cleanup()
        await server.close()


@pytest.mark.asyncio
async def test_generate_maps_string_json_format_to_object_json_schema() -> None:
    """Ollama format='json' maps to json_schema={'type': 'object'}."""
    captured_requests: list[dict[str, Any]] = []

    async def completions_handler(request: web.Request) -> web.Response:
        captured_requests.append(await request.json())
        return web.json_response(
            {
                "model": "gemma4-e4b-q4km",
                "choices": [
                    {"text": '{"ok": true}', "index": 0, "finish_reason": "stop"}
                ],
            }
        )

    app = web.Application()
    app.router.add_post("/v1/completions", completions_handler)
    server = TestServer(app)
    await server.start_server()

    driver = LlamaCppDriver(_make_config(f"http://{server.host}:{server.port}"))
    try:
        await driver.generate(
            {
                "model": "gemma4-e4b-q4km",
                "prompt": RAW_GEMMA_PROMPT,
                "stream": False,
                "format": "json",
                "options": {},
            }
        )

        sent = captured_requests[0]
        assert sent["json_schema"] == {"type": "object"}
        assert "format" not in sent
    finally:
        await driver.cleanup()
        await server.close()


@pytest.mark.asyncio
async def test_generate_omits_json_schema_when_format_is_absent() -> None:
    """When 'format' is absent or None, neither 'json_schema' nor 'format' is sent."""
    captured_requests: list[dict[str, Any]] = []

    async def completions_handler(request: web.Request) -> web.Response:
        captured_requests.append(await request.json())
        return web.json_response(
            {
                "model": "gemma4-e4b-q4km",
                "choices": [
                    {"text": "plain text", "index": 0, "finish_reason": "stop"}
                ],
            }
        )

    app = web.Application()
    app.router.add_post("/v1/completions", completions_handler)
    server = TestServer(app)
    await server.start_server()

    driver = LlamaCppDriver(_make_config(f"http://{server.host}:{server.port}"))
    try:
        await driver.generate(
            {
                "model": "gemma4-e4b-q4km",
                "prompt": RAW_GEMMA_PROMPT,
                "stream": False,
                "options": {},
            }
        )

        sent = captured_requests[0]
        assert "json_schema" not in sent
        assert "format" not in sent
    finally:
        await driver.cleanup()
        await server.close()


@pytest.mark.asyncio
async def test_generate_maps_response_usage_and_nanosecond_timings() -> None:
    """llama.cpp completion response maps to Ollama dict shape with ms->ns timing conversion."""
    prompt_tokens = 320
    completion_tokens = 85
    prompt_ms = 125.5
    predicted_ms = 850.25
    expected_prompt_eval_ns = 125_500_000
    expected_eval_ns = 850_250_000
    expected_total_ns = expected_prompt_eval_ns + expected_eval_ns

    async def completions_handler(request: web.Request) -> web.Response:
        return web.json_response(
            {
                "id": "cmpl-timing",
                "object": "text_completion",
                "model": "gemma4-e4b-q4km",
                "choices": [
                    {
                        "text": "Generated summary text.",
                        "index": 0,
                        "finish_reason": "stop",
                    }
                ],
                "usage": {
                    "prompt_tokens": prompt_tokens,
                    "completion_tokens": completion_tokens,
                    "total_tokens": prompt_tokens + completion_tokens,
                },
                "timings": {
                    "prompt_n": prompt_tokens,
                    "prompt_ms": prompt_ms,
                    "predicted_n": completion_tokens,
                    "predicted_ms": predicted_ms,
                },
            }
        )

    app = web.Application()
    app.router.add_post("/v1/completions", completions_handler)
    server = TestServer(app)
    await server.start_server()

    driver = LlamaCppDriver(_make_config(f"http://{server.host}:{server.port}"))
    try:
        result = await driver.generate(
            {
                "model": "gemma4-e4b-q4km",
                "prompt": RAW_GEMMA_PROMPT,
                "stream": False,
                "options": {},
            }
        )

        assert result["response"] == "Generated summary text."
        assert result["model"] == "gemma4-e4b-q4km"
        assert result["done"] is True
        assert result["done_reason"] == "stop"
        assert result["prompt_eval_count"] == prompt_tokens
        assert result["eval_count"] == completion_tokens
        assert result["prompt_eval_duration"] == expected_prompt_eval_ns
        assert result["eval_duration"] == expected_eval_ns
        assert result["total_duration"] == expected_total_ns
    finally:
        await driver.cleanup()
        await server.close()


@pytest.mark.parametrize("finish_reason", ["stop", "length"])
@pytest.mark.asyncio
async def test_generate_copies_finish_reason_to_done_reason(
    finish_reason: str,
) -> None:
    """finish_reason ('stop' or 'length') is copied verbatim to done_reason."""

    async def completions_handler(request: web.Request) -> web.Response:
        return web.json_response(
            {
                "model": "gemma4-e4b-q4km",
                "choices": [
                    {
                        "text": "partial or full text",
                        "index": 0,
                        "finish_reason": finish_reason,
                    }
                ],
                "usage": {"prompt_tokens": 50, "completion_tokens": 20},
            }
        )

    app = web.Application()
    app.router.add_post("/v1/completions", completions_handler)
    server = TestServer(app)
    await server.start_server()

    driver = LlamaCppDriver(_make_config(f"http://{server.host}:{server.port}"))
    try:
        result = await driver.generate(
            {
                "model": "gemma4-e4b-q4km",
                "prompt": RAW_GEMMA_PROMPT,
                "stream": False,
                "options": {},
            }
        )

        assert result["done"] is True
        assert result["done_reason"] == finish_reason
    finally:
        await driver.cleanup()
        await server.close()


@pytest.mark.asyncio
async def test_generate_raises_context_length_exceeded_error_without_retry() -> None:
    """HTTP 400 exceed_context_size_error raises ContextLengthExceededError immediately."""
    assert issubclass(ContextLengthExceededError, RuntimeError)
    call_count = 0

    async def overflow_handler(request: web.Request) -> web.Response:
        nonlocal call_count
        call_count += 1
        return web.json_response(
            {
                "error": {
                    "code": int(HTTPStatus.BAD_REQUEST),
                    "message": (
                        "request (14000 tokens) exceeds the available context size "
                        "(12288 tokens), try increasing it"
                    ),
                    "type": "exceed_context_size_error",
                    "n_prompt_tokens": 14000,
                    "n_ctx": 12288,
                }
            },
            status=int(HTTPStatus.BAD_REQUEST),
        )

    app = web.Application()
    app.router.add_post("/v1/completions", overflow_handler)
    server = TestServer(app)
    await server.start_server()

    driver = LlamaCppDriver(_make_config(f"http://{server.host}:{server.port}"))
    try:
        with pytest.raises(ContextLengthExceededError):
            await driver.generate(
                {
                    "model": "gemma4-e4b-q4km",
                    "prompt": RAW_GEMMA_PROMPT,
                    "stream": False,
                    "options": {},
                }
            )

        assert call_count == 1
    finally:
        await driver.cleanup()
        await server.close()


@pytest.mark.parametrize(
    ("status", "body"),
    [
        (
            HTTPStatus.BAD_REQUEST,
            {
                "error": {
                    "code": 400,
                    "message": "invalid param",
                    "type": "invalid_request_error",
                }
            },
        ),
        (
            HTTPStatus.NOT_FOUND,
            {"error": {"code": 404, "message": "endpoint not found"}},
        ),
        (
            HTTPStatus.INTERNAL_SERVER_ERROR,
            {"error": {"code": 500, "message": "internal server error"}},
        ),
    ],
)
@pytest.mark.asyncio
async def test_generate_raises_runtime_error_for_other_non_2xx_statuses(
    status: HTTPStatus,
    body: dict[str, Any],
) -> None:
    """Non-context-overflow HTTP errors raise plain RuntimeError, matching OllamaDriver."""

    async def error_handler(request: web.Request) -> web.Response:
        return web.json_response(body, status=int(status))

    app = web.Application()
    app.router.add_post("/v1/completions", error_handler)
    server = TestServer(app)
    await server.start_server()

    driver = LlamaCppDriver(_make_config(f"http://{server.host}:{server.port}"))
    try:
        with (
            patch("asyncio.sleep", new_callable=AsyncMock),
            pytest.raises(RuntimeError) as exc_info,
        ):
            await driver.generate(
                {
                    "model": "gemma4-e4b-q4km",
                    "prompt": RAW_GEMMA_PROMPT,
                    "stream": False,
                    "options": {},
                }
            )

        assert not isinstance(exc_info.value, ContextLengthExceededError)
    finally:
        await driver.cleanup()
        await server.close()


@pytest.mark.asyncio
async def test_generate_rejects_missing_prompt_and_streaming_flag() -> None:
    """Missing prompt or stream=True raises ValueError, mirroring OllamaDriver."""
    driver = LlamaCppDriver(_make_config("http://localhost:11435"))

    with pytest.raises(ValueError, match="prompt"):
        await driver.generate({"model": "gemma4-e4b-q4km", "stream": False})

    with pytest.raises(ValueError, match="stream"):
        await driver.generate(
            {
                "model": "gemma4-e4b-q4km",
                "prompt": RAW_GEMMA_PROMPT,
                "stream": True,
            }
        )


@pytest.mark.parametrize(
    "bad_body",
    [
        "<html>not json</html>",
        "{}",
        '{"choices": []}',
    ],
)
@pytest.mark.asyncio
async def test_generate_raises_runtime_error_on_malformed_200_body(
    bad_body: str,
) -> None:
    """Malformed 200 responses raise RuntimeError instead of KeyError/IndexError."""

    async def bad_handler(request: web.Request) -> web.Response:
        return web.Response(text=bad_body, content_type="application/json")

    app = web.Application()
    app.router.add_post("/v1/completions", bad_handler)
    server = TestServer(app)
    await server.start_server()

    driver = LlamaCppDriver(_make_config(f"http://{server.host}:{server.port}"))
    try:
        with pytest.raises(RuntimeError):
            await driver.generate(
                {
                    "model": "gemma4-e4b-q4km",
                    "prompt": RAW_GEMMA_PROMPT,
                    "stream": False,
                    "options": {},
                }
            )
    finally:
        await driver.cleanup()
        await server.close()


@pytest.mark.asyncio
async def test_list_tags_maps_v1_models_to_ollama_tags_shape() -> None:
    """list_tags() calls GET /v1/models and maps data entries to Ollama's {'models': [...]} shape."""
    captured_paths: list[str] = []

    async def models_handler(request: web.Request) -> web.Response:
        captured_paths.append(request.path)
        return web.json_response(
            {
                "object": "list",
                "data": [
                    {
                        "id": "gemma4-e4b-q4km",
                        "object": "model",
                        "created": 1700000000,
                        "owned_by": "llamacpp",
                    }
                ],
            }
        )

    app = web.Application()
    app.router.add_get("/v1/models", models_handler)
    server = TestServer(app)
    await server.start_server()

    driver = LlamaCppDriver(_make_config(f"http://{server.host}:{server.port}"))
    try:
        tags = await driver.list_tags()

        assert captured_paths == ["/v1/models"]
        assert "models" in tags
        assert len(tags["models"]) == 1
        assert tags["models"][0]["name"] == "gemma4-e4b-q4km"
        assert tags["models"][0]["model"] == "gemma4-e4b-q4km"
    finally:
        await driver.cleanup()
        await server.close()


@pytest.mark.asyncio
async def test_list_tags_raises_runtime_error_on_non_200_response() -> None:
    """When llama-server returns 503 on /v1/models (e.g. while loading), list_tags() raises RuntimeError."""

    async def loading_handler(request: web.Request) -> web.Response:
        return web.json_response(
            {"error": {"code": 503, "message": "Loading model"}},
            status=int(HTTPStatus.SERVICE_UNAVAILABLE),
        )

    app = web.Application()
    app.router.add_get("/v1/models", loading_handler)
    server = TestServer(app)
    await server.start_server()

    driver = LlamaCppDriver(_make_config(f"http://{server.host}:{server.port}"))
    try:
        with pytest.raises(RuntimeError):
            await driver.list_tags()
    finally:
        await driver.cleanup()
        await server.close()
