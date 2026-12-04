"""Tests for gateway and DI wiring when LLM_BACKEND=llamacpp vs ollama (ADR-001066)."""

import importlib
import logging
from http import HTTPStatus
from typing import Any
from unittest.mock import AsyncMock, Mock

import httpx
import pytest
from aiohttp import web
from aiohttp.test_utils import TestServer
from fastapi import FastAPI

from news_creator.config.config import NewsCreatorConfig
from news_creator.domain.errors import UntemplatedRawPromptError
from news_creator.domain.models import LLMGenerateResponse
from news_creator.driver.ollama_driver import OllamaDriver
from news_creator.driver.ollama_stream_driver import OllamaStreamDriver
from news_creator.gateway.ollama_gateway import OllamaGateway
from news_creator.handler.health_handler import create_health_router
from news_creator.services.model_warmup import ModelWarmupService

pytestmark = pytest.mark.usefixtures("dummy_redis_password_file")

RAW_GEMMA_PROMPT = "<|turn>user\nHello from gateway test.<turn|>\n<|turn>model\n"


def _build_config(
    monkeypatch: pytest.MonkeyPatch,
    *,
    backend: str,
    service_url: str = "http://localhost:11435",
    extra_env: dict[str, str] | None = None,
) -> NewsCreatorConfig:
    monkeypatch.setenv("LLM_BACKEND", backend)
    monkeypatch.setenv("LLM_SERVICE_URL", service_url)
    monkeypatch.setenv("OOM_DETECTION_ENABLED", "true")
    monkeypatch.setenv("WARMUP_ENABLED", "true")
    monkeypatch.setenv("MODEL_ROUTING_ENABLED", "true")
    if extra_env:
        for key, value in extra_env.items():
            monkeypatch.setenv(key, value)
    return NewsCreatorConfig()


def test_gateway_builds_ollama_drivers_when_backend_is_ollama(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """With LLM_BACKEND=ollama, OllamaGateway wires OllamaDriver and OllamaStreamDriver."""
    config = _build_config(monkeypatch, backend="ollama")
    gateway = OllamaGateway(config)

    assert isinstance(gateway.driver, OllamaDriver)
    assert isinstance(gateway.stream_driver, OllamaStreamDriver)
    assert gateway.oom_detector.enabled is True


def test_gateway_builds_llamacpp_drivers_when_backend_is_llamacpp(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """With LLM_BACKEND=llamacpp, OllamaGateway swaps in LlamaCppDriver and LlamaCppStreamDriver."""
    # Deferred via importlib so non-driver wiring tests still collect independently in TDD RED.
    llamacpp_driver_mod = importlib.import_module("news_creator.driver.llamacpp_driver")
    llamacpp_stream_mod = importlib.import_module(
        "news_creator.driver.llamacpp_stream_driver"
    )

    config = _build_config(monkeypatch, backend="llamacpp")
    gateway = OllamaGateway(config)

    assert isinstance(gateway.driver, llamacpp_driver_mod.LlamaCppDriver)
    assert isinstance(gateway.stream_driver, llamacpp_stream_mod.LlamaCppStreamDriver)


@pytest.mark.asyncio
async def test_gateway_disables_oom_fallback_and_logs_for_llamacpp(
    monkeypatch: pytest.MonkeyPatch,
    caplog: pytest.LogCaptureFixture,
) -> None:
    """In llamacpp mode, 2-model OOM fallback is disabled and explicitly logged (no silent no-op)."""
    config = _build_config(monkeypatch, backend="llamacpp")

    with caplog.at_level(logging.INFO):
        gateway = OllamaGateway(config)
        monkeypatch.setattr(
            gateway.driver, "verify_upstream_kind", AsyncMock(), raising=False
        )
        await gateway.initialize()
        await gateway.cleanup()

    assert gateway.oom_detector.enabled is False

    messages = [
        record.getMessage().lower()
        for record in caplog.records
        if record.levelno >= logging.INFO
    ]
    assert any(
        "llamacpp" in msg and "oom" in msg and "disabled" in msg for msg in messages
    ), f"Expected explicit OOM-disabled log for llamacpp, got: {messages}"


@pytest.mark.asyncio
async def test_gateway_does_not_retry_oom_in_llamacpp_mode(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """In llamacpp mode, an OOM-like RuntimeError propagates directly without 2-model retry."""
    config = _build_config(monkeypatch, backend="llamacpp")
    gateway = OllamaGateway(config)
    monkeypatch.setattr(
        gateway.model_router,
        "select_model",
        Mock(side_effect=[("gemma4-e4b-60k", 61440), ("gemma4-e4b-12k", 8192)]),
    )
    mock_generate = AsyncMock(
        side_effect=RuntimeError("llama.cpp error: HTTP 500 - CUDA out of memory")
    )
    monkeypatch.setattr(gateway.driver, "generate", mock_generate)

    with pytest.raises(RuntimeError, match="out of memory"):
        await gateway.generate(RAW_GEMMA_PROMPT)

    assert mock_generate.await_count == 1
    assert gateway.oom_detector.oom_detected is False
    assert gateway.oom_detector.two_model_mode is False


@pytest.mark.asyncio
async def test_model_warmup_disabled_and_logged_for_llamacpp(
    monkeypatch: pytest.MonkeyPatch,
    caplog: pytest.LogCaptureFixture,
) -> None:
    """In llamacpp mode, keep_alive model warmup does not call driver and logs that it is disabled."""
    config = _build_config(monkeypatch, backend="llamacpp")
    driver = AsyncMock()
    driver.generate = AsyncMock(return_value={"response": "pong", "done": True})

    with caplog.at_level(logging.INFO):
        service = ModelWarmupService(config=config, driver=driver)
        await service.warmup_models()

    driver.generate.assert_not_awaited()
    messages = [
        record.getMessage().lower()
        for record in caplog.records
        if record.levelno >= logging.INFO
    ]
    assert any(
        "llamacpp" in msg and "warmup" in msg and "disabled" in msg for msg in messages
    ), f"Expected explicit warmup-disabled log for llamacpp, got: {messages}"


@pytest.mark.asyncio
async def test_model_warmup_runs_normally_for_ollama(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """In ollama mode, ModelWarmupService still warms up the model with keep_alive."""
    config = _build_config(
        monkeypatch,
        backend="ollama",
        extra_env={"MODEL_ROUTING_ENABLED": "false"},
    )
    driver = AsyncMock()
    driver.generate = AsyncMock(return_value={"response": "pong", "done": True})

    service = ModelWarmupService(config=config, driver=driver)
    await service.warmup_models()

    driver.generate.assert_awaited_once()
    call_payload = driver.generate.await_args.args[0]
    assert call_payload["model"] == config.model_name
    assert "keep_alive" in call_payload


@pytest.mark.asyncio
async def test_gateway_rejects_untemplated_raw_prompt_in_llamacpp_mode(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """ADR-001002 template check must still reject untemplated prompts in llamacpp mode."""
    config = _build_config(monkeypatch, backend="llamacpp")
    assert config.llm_backend == "llamacpp"

    gateway = OllamaGateway(config)
    mock_generate = AsyncMock()
    monkeypatch.setattr(gateway.driver, "generate", mock_generate)

    with pytest.raises(UntemplatedRawPromptError):
        await gateway.generate("Untemplated plain prompt without Gemma turn tokens")

    with pytest.raises(UntemplatedRawPromptError):
        await gateway.generate_raw("<|turn>user\nMissing model turn suffix<turn|>")

    mock_generate.assert_not_awaited()


@pytest.mark.asyncio
async def test_gateway_generate_and_health_deep_work_against_llamacpp_server(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """End-to-end gateway generate() and /health/deep succeed against a llama-server stub."""
    expected_prompt_tokens = 128
    expected_completion_tokens = 32
    expected_prompt_ns = 100_000_000
    expected_eval_ns = 400_000_000
    expected_total_ns = expected_prompt_ns + expected_eval_ns

    async def completions_handler(request: web.Request) -> web.Response:
        body: dict[str, Any] = await request.json()
        assert body["prompt"] == RAW_GEMMA_PROMPT
        assert "keep_alive" not in body
        assert "num_ctx" not in body
        return web.json_response(
            {
                "id": "cmpl-e2e",
                "object": "text_completion",
                "model": "gemma4-e4b-q4km",
                "choices": [
                    {
                        "text": "Llama.cpp generated answer.",
                        "index": 0,
                        "finish_reason": "stop",
                    }
                ],
                "usage": {
                    "prompt_tokens": expected_prompt_tokens,
                    "completion_tokens": expected_completion_tokens,
                },
                "timings": {
                    "prompt_ms": 100.0,
                    "predicted_ms": 400.0,
                },
            }
        )

    async def models_handler(request: web.Request) -> web.Response:
        return web.json_response(
            {
                "object": "list",
                "data": [
                    {
                        "id": "gemma4-e4b-q4km",
                        "object": "model",
                        "owned_by": "llamacpp",
                    }
                ],
            }
        )

    stub_app = web.Application()
    stub_app.router.add_post("/v1/completions", completions_handler)
    stub_app.router.add_get("/v1/models", models_handler)
    server = TestServer(stub_app)
    await server.start_server()

    config = _build_config(
        monkeypatch,
        backend="llamacpp",
        service_url=f"http://{server.host}:{server.port}",
        extra_env={"MODEL_ROUTING_ENABLED": "false"},
    )
    gateway = OllamaGateway(config)
    await gateway.initialize()
    try:
        result = await gateway.generate(RAW_GEMMA_PROMPT)
        assert isinstance(result, LLMGenerateResponse)
        assert result.response == "Llama.cpp generated answer."
        assert result.done is True
        assert result.done_reason == "stop"
        assert result.prompt_eval_count == expected_prompt_tokens
        assert result.eval_count == expected_completion_tokens
        assert result.prompt_eval_duration == expected_prompt_ns
        assert result.eval_duration == expected_eval_ns
        assert result.total_duration == expected_total_ns

        api_app = FastAPI()
        api_app.include_router(create_health_router(gateway, is_ready=lambda: True))
        transport = httpx.ASGITransport(app=api_app)
        async with httpx.AsyncClient(
            transport=transport, base_url="http://test"
        ) as client:
            health_resp = await client.get("/health/deep")

        assert health_resp.status_code == int(HTTPStatus.OK)
        assert health_resp.json()["status"] == "pass"
    finally:
        await gateway.cleanup()
        await server.close()


@pytest.mark.asyncio
async def test_gateway_propagates_context_length_exceeded_without_swallowing(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """ContextLengthExceededError from LlamaCppDriver propagates out of OllamaGateway."""
    # Deferred via importlib so non-driver wiring tests still collect independently in TDD RED.
    llamacpp_driver_mod = importlib.import_module("news_creator.driver.llamacpp_driver")

    async def overflow_handler(request: web.Request) -> web.Response:
        return web.json_response(
            {
                "error": {
                    "code": int(HTTPStatus.BAD_REQUEST),
                    "message": "request exceeds available context size",
                    "type": "exceed_context_size_error",
                }
            },
            status=int(HTTPStatus.BAD_REQUEST),
        )

    async def models_handler(request: web.Request) -> web.Response:
        return web.json_response(
            {
                "object": "list",
                "data": [
                    {
                        "id": "gemma4-e4b-q4km",
                        "object": "model",
                        "owned_by": "llamacpp",
                    }
                ],
            }
        )

    stub_app = web.Application()
    stub_app.router.add_post("/v1/completions", overflow_handler)
    stub_app.router.add_get("/v1/models", models_handler)
    server = TestServer(stub_app)
    await server.start_server()

    config = _build_config(
        monkeypatch,
        backend="llamacpp",
        service_url=f"http://{server.host}:{server.port}",
        extra_env={"MODEL_ROUTING_ENABLED": "false"},
    )
    gateway = OllamaGateway(config)
    await gateway.initialize()
    try:
        with pytest.raises(llamacpp_driver_mod.ContextLengthExceededError):
            await gateway.generate(RAW_GEMMA_PROMPT)
    finally:
        await gateway.cleanup()
        await server.close()


async def _start_ollama_shaped_stub() -> tuple[TestServer, list[str]]:
    """Start a stub matching Ollama (/v1/models owned_by 'library', /api/tags 200)."""
    hits: list[str] = []

    async def models_handler(request: web.Request) -> web.Response:
        hits.append(request.path)
        return web.json_response(
            {
                "object": "list",
                "data": [
                    {
                        "id": "gemma4-e4b-q4km:latest",
                        "object": "model",
                        "owned_by": "library",
                    }
                ],
            }
        )

    async def tags_handler(request: web.Request) -> web.Response:
        hits.append(request.path)
        return web.json_response({"models": [{"name": "gemma4-e4b-q4km:latest"}]})

    stub_app = web.Application()
    stub_app.router.add_get("/v1/models", models_handler)
    stub_app.router.add_get("/api/tags", tags_handler)
    server = TestServer(stub_app)
    await server.start_server()
    return server, hits


async def _start_llamacpp_shaped_stub() -> tuple[TestServer, list[str]]:
    """Start a stub matching llama-server (/v1/models owned_by 'llamacpp', /api/tags 404)."""
    hits: list[str] = []

    async def models_handler(request: web.Request) -> web.Response:
        hits.append(request.path)
        return web.json_response(
            {
                "object": "list",
                "data": [
                    {
                        "id": "gemma4-e4b-q4km",
                        "object": "model",
                        "owned_by": "llamacpp",
                    }
                ],
            }
        )

    async def tags_handler(request: web.Request) -> web.Response:
        hits.append(request.path)
        return web.json_response(
            {"error": {"code": 404, "message": "File Not Found"}},
            status=int(HTTPStatus.NOT_FOUND),
        )

    stub_app = web.Application()
    stub_app.router.add_get("/v1/models", models_handler)
    stub_app.router.add_get("/api/tags", tags_handler)
    server = TestServer(stub_app)
    await server.start_server()
    return server, hits


@pytest.mark.parametrize("backend", ["ollama", "llamacpp"])
@pytest.mark.asyncio
async def test_gateway_initialize_verifies_upstream_once_after_drivers_and_logs(
    monkeypatch: pytest.MonkeyPatch,
    caplog: pytest.LogCaptureFixture,
    backend: str,
) -> None:
    """initialize() runs verify_upstream_kind() once after both drivers init and logs INFO."""
    config = _build_config(monkeypatch, backend=backend)
    gateway = OllamaGateway(config)

    events: list[str] = []

    async def fake_driver_init() -> None:
        events.append("driver.initialize")

    async def fake_stream_init() -> None:
        events.append("stream_driver.initialize")

    async def fake_verify() -> None:
        events.append("driver.verify_upstream_kind")

    monkeypatch.setattr(gateway.driver, "initialize", fake_driver_init)
    monkeypatch.setattr(gateway.stream_driver, "initialize", fake_stream_init)
    monkeypatch.setattr(
        gateway.driver, "verify_upstream_kind", fake_verify, raising=False
    )

    with caplog.at_level(logging.INFO):
        await gateway.initialize()

    assert events.count("driver.verify_upstream_kind") == 1
    assert set(events[:2]) == {"driver.initialize", "stream_driver.initialize"}
    assert events[2] == "driver.verify_upstream_kind"

    info_messages = [
        record.getMessage().lower()
        for record in caplog.records
        if record.levelno == logging.INFO
    ]
    assert any("upstream" in msg and backend in msg for msg in info_messages), (
        f"Expected INFO log containing 'upstream' and {backend!r}, got: {info_messages}"
    )


@pytest.mark.parametrize("backend", ["ollama", "llamacpp"])
@pytest.mark.asyncio
async def test_gateway_initialize_propagates_verify_error_unchanged_without_retry(
    monkeypatch: pytest.MonkeyPatch,
    caplog: pytest.LogCaptureFixture,
    backend: str,
) -> None:
    """initialize() propagates verify_upstream_kind() exceptions unchanged and does not retry."""
    config = _build_config(monkeypatch, backend=backend)
    gateway = OllamaGateway(config)

    sentinel = RuntimeError("upstream kind mismatch sentinel")
    verify_mock = AsyncMock(side_effect=sentinel)
    monkeypatch.setattr(
        gateway.driver, "verify_upstream_kind", verify_mock, raising=False
    )

    try:
        with (
            caplog.at_level(logging.INFO),
            pytest.raises(RuntimeError) as exc_info,
        ):
            await gateway.initialize()

        assert exc_info.value is sentinel
        assert verify_mock.await_count == 1
        info_messages = [
            record.getMessage().lower()
            for record in caplog.records
            if record.levelno == logging.INFO
        ]
        assert not any("upstream" in msg and backend in msg for msg in info_messages)
    finally:
        await gateway.cleanup()


@pytest.mark.asyncio
async def test_gateway_initialize_fails_in_llamacpp_mode_against_ollama_stub(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """End-to-end: LLM_BACKEND=llamacpp against an Ollama-shaped stub fails initialize()."""
    server, _hits = await _start_ollama_shaped_stub()
    config = _build_config(
        monkeypatch,
        backend="llamacpp",
        service_url=f"http://{server.host}:{server.port}",
    )
    gateway = OllamaGateway(config)
    try:
        with pytest.raises(RuntimeError) as exc_info:
            await gateway.initialize()
        message = str(exc_info.value)
        assert "LLM_BACKEND=llamacpp" in message
        assert "library" in message
    finally:
        await gateway.cleanup()
        await server.close()


@pytest.mark.asyncio
async def test_gateway_initialize_fails_in_ollama_mode_against_llamacpp_stub(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """End-to-end: LLM_BACKEND=ollama against a llama-server-shaped stub fails initialize()."""
    server, _hits = await _start_llamacpp_shaped_stub()
    config = _build_config(
        monkeypatch,
        backend="ollama",
        service_url=f"http://{server.host}:{server.port}",
    )
    gateway = OllamaGateway(config)
    try:
        with pytest.raises(RuntimeError) as exc_info:
            await gateway.initialize()
        message = str(exc_info.value)
        assert "LLM_BACKEND=ollama" in message
        assert "/api/tags" in message
    finally:
        await gateway.cleanup()
        await server.close()


@pytest.mark.asyncio
async def test_gateway_initialize_succeeds_in_llamacpp_mode_against_llamacpp_stub(
    monkeypatch: pytest.MonkeyPatch,
    caplog: pytest.LogCaptureFixture,
) -> None:
    """End-to-end: LLM_BACKEND=llamacpp against a llama-server-shaped stub succeeds."""
    server, hits = await _start_llamacpp_shaped_stub()
    config = _build_config(
        monkeypatch,
        backend="llamacpp",
        service_url=f"http://{server.host}:{server.port}",
    )
    gateway = OllamaGateway(config)
    try:
        with caplog.at_level(logging.INFO):
            await gateway.initialize()
        assert hits == ["/v1/models"]
        info_messages = [
            record.getMessage().lower()
            for record in caplog.records
            if record.levelno == logging.INFO
        ]
        assert any("upstream" in msg and "llamacpp" in msg for msg in info_messages)
    finally:
        await gateway.cleanup()
        await server.close()


@pytest.mark.asyncio
async def test_gateway_initialize_succeeds_in_ollama_mode_against_ollama_stub(
    monkeypatch: pytest.MonkeyPatch,
    caplog: pytest.LogCaptureFixture,
) -> None:
    """End-to-end: LLM_BACKEND=ollama against an Ollama-shaped stub succeeds."""
    server, hits = await _start_ollama_shaped_stub()
    config = _build_config(
        monkeypatch,
        backend="ollama",
        service_url=f"http://{server.host}:{server.port}",
    )
    gateway = OllamaGateway(config)
    try:
        with caplog.at_level(logging.INFO):
            await gateway.initialize()
        assert hits == ["/api/tags"]
        info_messages = [
            record.getMessage().lower()
            for record in caplog.records
            if record.levelno == logging.INFO
        ]
        assert any("upstream" in msg and "ollama" in msg for msg in info_messages)
    finally:
        await gateway.cleanup()
        await server.close()
