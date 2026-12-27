"""Chat proxy handler — routes Ollama /api/chat through HybridPrioritySemaphore.

Ask Augur (rag-orchestrator) sends streaming chat requests directly to the Ollama
backend, bypassing the priority semaphore. This proxy ensures Ask Augur requests
acquire a HIGH PRIORITY slot before reaching Ollama, preventing GPU starvation
by batch summarization jobs.
"""

import logging
import re
from typing import Any

from fastapi import APIRouter, HTTPException, Response
from fastapi.responses import JSONResponse
from pydantic import BaseModel, ConfigDict, Field, field_validator

from news_creator.config.config import NewsCreatorConfig
from news_creator.domain.errors import QueueFullError
from news_creator.domain.prompts import neutralize_control_tokens
from news_creator.handler.sse_stream import create_ndjson_response
from news_creator.port.llm_provider_port import LLMProviderPort
from news_creator.utils.context_logger import (
    clear_context,
    set_ai_pipeline,
    set_processing_stage,
)

logger = logging.getLogger(__name__)

_KEEP_ALIVE_RE = re.compile(r"^(?:\d+[smh]|-1|0)$")


class ChatToolCallFunction(BaseModel):
    model_config = ConfigDict(strict=True, frozen=True)

    name: str
    arguments: dict[str, Any] = Field(default_factory=dict)


class ChatToolCall(BaseModel):
    model_config = ConfigDict(strict=True, frozen=True)

    function: ChatToolCallFunction


class ChatMessage(BaseModel):
    model_config = ConfigDict(strict=True, frozen=True)

    role: str
    content: str
    # On a tool result: the tool that produced it and the call it answers.
    name: str | None = None
    tool_call_id: str | None = None
    tool_calls: list[ChatToolCall] | None = None


class ChatRequest(BaseModel):
    model_config = ConfigDict(strict=True, frozen=True)

    model: str | None = None
    messages: list[ChatMessage] = Field(min_length=1)
    stream: bool = True
    # Ollama accepts a duration string ("5m"), seconds as int, or False (unload now).
    keep_alive: int | str | bool | None = None
    # Ollama's `format` is either the literal "json" or a JSON Schema object.
    format: str | dict[str, Any] | None = None
    # Thinking mode: bool on/off, or a level string ("low"/"medium"/"high") on
    # models that support graded thinking effort.
    think: bool | str | None = None
    options: dict[str, Any] | None = None
    tools: list[dict[str, Any]] | None = None

    @field_validator("keep_alive")
    @classmethod
    def _validate_keep_alive(
        cls, v: int | str | bool | None
    ) -> int | str | bool | None:
        if isinstance(v, str) and not _KEEP_ALIVE_RE.fullmatch(v):
            msg = r"keep_alive string must match ^(?:\d+[smh]|-1|0)$"
            raise ValueError(msg)
        return v


def _validate_chat_model(request: ChatRequest, config: NewsCreatorConfig) -> None:
    if (
        config.model_routing_enabled
        and request.model
        and not (
            config.is_base_model_name(request.model)
            or config.is_bucket_model_name(request.model)
        )
    ):
        logger.warning(
            "Chat proxy: rejected unknown model", extra={"model": request.model}
        )
        raise HTTPException(status_code=400, detail="Unknown model")


def _neutralize_strings(value: Any) -> tuple[Any, int]:  # noqa: ANN401 - walks arbitrary JSON
    """Neutralize every string in a JSON value and count the removed tokens."""
    if isinstance(value, str):
        return neutralize_control_tokens(value)
    if isinstance(value, list):
        items = [_neutralize_strings(item) for item in value]
        return [item for item, _ in items], sum(removed for _, removed in items)
    if isinstance(value, dict):
        entries = [
            (_neutralize_strings(key), _neutralize_strings(item))
            for key, item in value.items()
        ]
        return (
            {key: item for (key, _), (item, _) in entries},
            sum(k_removed + v_removed for (_, k_removed), (_, v_removed) in entries),
        )
    return value, 0


def _build_chat_payload(request: ChatRequest, *, stream: bool) -> dict[str, Any]:
    sanitized_messages, removed_total = _neutralize_strings(
        [m.model_dump(exclude_none=True) for m in request.messages]
    )
    sanitized_tools, tools_removed = _neutralize_strings(request.tools or [])
    removed_total += tools_removed
    if removed_total:
        logger.warning(
            "Removed control token sequences from /api/chat payload",
            extra={"control_tokens_removed": removed_total},
        )
    payload: dict[str, Any] = {
        "messages": sanitized_messages,
    }
    if stream:
        payload["stream"] = True
    if request.model:
        payload["model"] = request.model
    if request.keep_alive is not None:
        payload["keep_alive"] = request.keep_alive
    if request.format is not None:
        payload["format"] = request.format
    if request.think is not None:
        payload["think"] = request.think
    if request.options is not None:
        payload["options"] = request.options
    if sanitized_tools:
        payload["tools"] = sanitized_tools
    return payload


async def _handle_chat_request(
    gateway: LLMProviderPort,
    config: NewsCreatorConfig,
    request: ChatRequest,
) -> Response:
    set_ai_pipeline("chat-proxy")
    set_processing_stage("handler")

    _validate_chat_model(request, config)

    try:
        if not request.stream:
            payload = _build_chat_payload(request, stream=False)
            result = await gateway.chat_generate(payload=payload)
            return JSONResponse(content=result)

        payload = _build_chat_payload(request, stream=True)
        stream_iter = await gateway.chat_stream(payload=payload)
        return create_ndjson_response(stream_iter)

    except QueueFullError:
        logger.warning("Chat proxy: queue full, returning 429")
        return JSONResponse(
            status_code=429,
            content={"error": "queue full"},
            headers={"Retry-After": "30"},
        )

    except HTTPException:
        raise

    except RuntimeError as exc:
        logger.exception("Chat proxy: upstream error", extra={"error": str(exc)})
        raise HTTPException(status_code=502, detail="Upstream service error") from exc

    except Exception as exc:
        logger.exception("Chat proxy: unexpected error")
        raise HTTPException(status_code=500, detail="Internal server error") from exc

    finally:
        clear_context()


def create_chat_router(
    gateway: LLMProviderPort, config: NewsCreatorConfig
) -> APIRouter:
    """Create chat proxy router with dependency injection."""
    router = APIRouter()

    @router.post("/api/chat")
    async def chat_endpoint(request: ChatRequest) -> Response:
        """Proxy Ollama /api/chat through HybridPrioritySemaphore with HIGH priority."""
        return await _handle_chat_request(gateway, config, request)

    return router
