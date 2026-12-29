"""llama.cpp server HTTP client driver for streaming and chat requests."""

from __future__ import annotations

import json
import logging
from collections.abc import AsyncGenerator, AsyncIterator
from dataclasses import dataclass, field
from http import HTTPStatus
from typing import Any

import aiohttp

from news_creator.config.config import NewsCreatorConfig
from news_creator.driver._llamacpp_common import (
    apply_sampling_options,
    apply_usage_and_timings,
    build_auth_headers,
    build_completions_payload,
    raise_for_llamacpp_error,
)

logger = logging.getLogger(__name__)

_STREAM_CONNECT_TIMEOUT_SECONDS = 30
_SSE_DATA_PREFIX = "data:"
_SSE_DONE_SENTINEL = "[DONE]"
_DEFAULT_SCHEMA_NAME = "structured_output"
_ERROR_PREVIEW_LEN = 200


@dataclass
class _SseState:
    url: str
    model: str
    has_data: bool = False
    saw_done_sentinel: bool = False
    finish_reason: str | None = None
    usage: dict[str, Any] | None = None
    timings: dict[str, Any] | None = None


@dataclass
class _ToolCallBuffer:
    call_id: str = ""
    call_type: str = ""
    name: str = ""
    arguments_parts: list[str] = field(default_factory=list)


def _to_openai_message(message: dict[str, Any]) -> dict[str, Any]:
    """Give earlier tool calls the type and JSON arguments llama-server requires."""
    if not message.get("tool_calls"):
        return message
    return {
        **message,
        "tool_calls": [
            {
                "type": "function",
                "function": {
                    "name": call["function"]["name"],
                    "arguments": json.dumps(
                        call["function"].get("arguments") or {}, ensure_ascii=False
                    ),
                },
            }
            for call in message["tool_calls"]
        ],
    }


def _build_chat_payload(
    payload: dict[str, Any],
    config: NewsCreatorConfig,
    *,
    stream: bool,
) -> dict[str, Any]:
    """Translate an Ollama /api/chat payload to llama-server /v1/chat/completions."""
    body: dict[str, Any] = {
        "model": payload.get("model") or config.model_name,
        "messages": [_to_openai_message(m) for m in payload["messages"]],
        "stream": stream,
    }
    if stream:
        body["stream_options"] = {"include_usage": True}

    merged_options: dict[str, Any] = dict(config.get_llm_options())
    caller_options = payload.get("options")
    if isinstance(caller_options, dict):
        merged_options.update(caller_options)
    apply_sampling_options(body, merged_options)

    _apply_chat_response_format(body, payload.get("format"))

    enable_thinking: bool | None = None
    # Streaming chat forces thinking off for parity with OllamaStreamDriver.
    if stream:
        enable_thinking = False
    elif "think" in payload and payload["think"] is not None:
        enable_thinking = bool(payload["think"])

    if enable_thinking is not None:
        body["chat_template_kwargs"] = {"enable_thinking": enable_thinking}
        if not enable_thinking:
            # enable_thinking=false alone can still open a Gemma 4 thought channel (seen with
            # json_schema) that exhausts max_tokens with empty content; a zero budget prevents it.
            body["thinking_budget_tokens"] = 0

    tools = payload.get("tools")
    if tools:
        body["tools"] = tools
    if payload.get("tool_choice") is not None:
        body["tool_choice"] = payload["tool_choice"]

    return body


def _apply_chat_response_format(body: dict[str, Any], fmt: object) -> None:
    """Map Ollama's format field to OpenAI response_format."""
    if isinstance(fmt, dict):
        body["response_format"] = {
            "type": "json_schema",
            "json_schema": {
                "name": _DEFAULT_SCHEMA_NAME,
                "schema": fmt,
            },
        }
    elif fmt == "json":
        body["response_format"] = {"type": "json_object"}


def _decode_tool_arguments(raw_args: object) -> dict[str, Any]:
    """Decode OpenAI JSON-string tool call arguments into an Ollama-shaped dict."""
    if isinstance(raw_args, dict):
        return raw_args
    if not isinstance(raw_args, str):
        return {}
    stripped = raw_args.strip()
    if not stripped:
        return {}
    try:
        parsed = json.loads(stripped)
    except json.JSONDecodeError:
        logger.warning(
            "Failed to decode tool_call arguments JSON",
            extra={"arguments_preview": stripped[:_ERROR_PREVIEW_LEN]},
        )
        return {}
    return parsed if isinstance(parsed, dict) else {}


def _translate_tool_call(raw_tc: dict[str, Any]) -> dict[str, Any]:
    """Translate one OpenAI tool_call object into Ollama's dict-arguments shape."""
    raw_fn = raw_tc.get("function")
    fn_dict = raw_fn if isinstance(raw_fn, dict) else {}
    translated: dict[str, Any] = {
        "function": {
            "name": str(fn_dict.get("name") or ""),
            "arguments": _decode_tool_arguments(fn_dict.get("arguments")),
        }
    }
    if raw_tc.get("id"):
        translated["id"] = str(raw_tc["id"])
    if raw_tc.get("type"):
        translated["type"] = str(raw_tc["type"])
    return translated


def _accumulate_tool_call_deltas(
    buffers: dict[int, _ToolCallBuffer], raw_deltas: list[Any]
) -> None:
    """Merge streamed OpenAI delta.tool_calls fragments keyed by call index."""
    for item in raw_deltas:
        if not isinstance(item, dict):
            continue
        raw_index = item.get("index")
        index = (
            raw_index
            if isinstance(raw_index, int) and not isinstance(raw_index, bool)
            else 0
        )
        buf = buffers.setdefault(index, _ToolCallBuffer())
        if isinstance(item.get("id"), str) and item["id"]:
            buf.call_id = item["id"]
        if isinstance(item.get("type"), str) and item["type"]:
            buf.call_type = item["type"]
        raw_fn = item.get("function")
        if isinstance(raw_fn, dict):
            if isinstance(raw_fn.get("name"), str) and raw_fn["name"]:
                buf.name += raw_fn["name"]
            if isinstance(raw_fn.get("arguments"), str) and raw_fn["arguments"]:
                buf.arguments_parts.append(raw_fn["arguments"])


def _finalize_tool_calls(
    buffers: dict[int, _ToolCallBuffer],
) -> list[dict[str, Any]]:
    """Assemble buffered tool call fragments in index order with decoded arguments."""
    result: list[dict[str, Any]] = []
    for index in sorted(buffers):
        buf = buffers[index]
        entry: dict[str, Any] = {
            "function": {
                "name": buf.name,
                "arguments": _decode_tool_arguments("".join(buf.arguments_parts)),
            }
        }
        if buf.call_id:
            entry["id"] = buf.call_id
        if buf.call_type:
            entry["type"] = buf.call_type
        result.append(entry)
    return result


def _extract_chat_choice(data: object) -> tuple[dict[str, Any], dict[str, Any]]:
    """Validate llama-server chat completion response and return (root, choices[0])."""
    if isinstance(data, dict):
        choices = data.get("choices")
        if (
            isinstance(choices, list)
            and len(choices) > 0
            and isinstance(choices[0], dict)
            and isinstance(choices[0].get("message"), dict)
        ):
            return data, choices[0]
    msg = "Invalid llama.cpp chat response: missing non-empty choices[0].message"
    raise RuntimeError(msg)


def _translate_chat_response(text_body: str, requested_model: str) -> dict[str, Any]:
    """Parse llama-server /v1/chat/completions JSON into Ollama /api/chat shape."""
    try:
        parsed = json.loads(text_body)
    except json.JSONDecodeError as err:
        msg = (
            f"Failed to decode llama.cpp chat response: {err!s}. "
            f"Body: {text_body[:_ERROR_PREVIEW_LEN]}"
        )
        raise RuntimeError(msg) from err

    data, choice = _extract_chat_choice(parsed)
    raw_message = choice["message"]
    raw_content = raw_message.get("content")
    message: dict[str, Any] = {
        "role": str(raw_message.get("role") or "assistant"),
        "content": "" if raw_content is None else str(raw_content),
    }

    reasoning = raw_message.get("reasoning_content")
    if isinstance(reasoning, str) and reasoning:
        message["thinking"] = reasoning

    raw_tool_calls = raw_message.get("tool_calls")
    if isinstance(raw_tool_calls, list) and raw_tool_calls:
        message["tool_calls"] = [
            _translate_tool_call(tc) for tc in raw_tool_calls if isinstance(tc, dict)
        ]

    result: dict[str, Any] = {
        "model": str(data.get("model") or requested_model),
        "message": message,
        "done": True,
        "done_reason": choice.get("finish_reason"),
    }
    apply_usage_and_timings(result, data.get("usage"), data.get("timings"))
    return result


def _update_sse_metadata(event: dict[str, Any], state: _SseState) -> None:
    """Capture model name, usage, and timings from any SSE event envelope."""
    if event.get("model"):
        state.model = str(event["model"])
    usage = event.get("usage")
    if isinstance(usage, dict):
        state.usage = usage
    timings = event.get("timings")
    if isinstance(timings, dict):
        state.timings = timings


def _ensure_sse_completed(state: _SseState) -> None:
    """Require both a choice finish_reason and the [DONE] sentinel before completing."""
    if state.saw_done_sentinel and state.finish_reason is not None:
        return
    logger.error(
        "llama.cpp SSE stream ended incomplete",
        extra={
            "url": state.url,
            "model": state.model,
            "saw_done_sentinel": state.saw_done_sentinel,
            "finish_reason": state.finish_reason,
        },
    )
    msg = (
        f"llama.cpp stream for model={state.model} ended incomplete "
        f"(finish_reason={state.finish_reason!r}, saw_done={state.saw_done_sentinel})"
    )
    raise RuntimeError(msg)


async def _iter_sse_events(
    response: aiohttp.ClientResponse, state: _SseState
) -> AsyncIterator[dict[str, Any]]:
    """Yield decoded JSON dicts from an SSE stream, tracking completion state."""
    while True:
        try:
            line_bytes = await response.content.readline()
        except aiohttp.ClientConnectionError as conn_err:
            if not state.has_data:
                raise
            logger.warning(
                "Connection closed during llama.cpp SSE stream after partial data",
                extra={
                    "error": str(conn_err),
                    "url": state.url,
                    "model": state.model,
                },
            )
            return

        if not line_bytes:
            return

        line = line_bytes.decode("utf-8").strip()
        if not line or not line.startswith(_SSE_DATA_PREFIX):
            continue

        data_str = line[len(_SSE_DATA_PREFIX) :].strip()
        if not data_str:
            continue

        state.has_data = True
        if data_str == _SSE_DONE_SENTINEL:
            state.saw_done_sentinel = True
            return

        try:
            parsed = json.loads(data_str)
        except json.JSONDecodeError:
            logger.warning(
                "Failed to decode llama.cpp SSE line",
                extra={
                    "line_preview": data_str[:_ERROR_PREVIEW_LEN],
                    "url": state.url,
                    "model": state.model,
                },
            )
            continue

        if isinstance(parsed, dict):
            yield parsed


def _extract_first_sse_choice(event: dict[str, Any]) -> dict[str, Any] | None:
    choices = event.get("choices")
    if isinstance(choices, list) and len(choices) > 0 and isinstance(choices[0], dict):
        return choices[0]
    return None


class LlamaCppStreamDriver:
    """HTTP client for llama-server streaming completions and chat APIs."""

    def __init__(self, config: NewsCreatorConfig) -> None:
        """Initialize llama.cpp stream driver with configuration."""
        self.config = config
        self.session: aiohttp.ClientSession | None = None

    async def initialize(self) -> None:
        """Initialize HTTP client session for streaming requests."""
        timeout = aiohttp.ClientTimeout(
            total=None,
            connect=_STREAM_CONNECT_TIMEOUT_SECONDS,
            sock_read=None,
        )
        headers = build_auth_headers(self.config)
        self.session = aiohttp.ClientSession(timeout=timeout, headers=headers)
        logger.info(
            "llama.cpp stream driver initialized",
            extra={"url": self.config.llm_service_url},
        )

    async def cleanup(self) -> None:
        """Close the HTTP client session."""
        if self.session and not self.session.closed:
            await self.session.close()
            logger.info("llama.cpp stream driver cleaned up")

    async def _ensure_session(self) -> aiohttp.ClientSession:
        if self.session is None or self.session.closed:
            await self.initialize()
        if self.session is None:
            msg = "Session not initialized. Call initialize() first."
            raise RuntimeError(msg)
        return self.session

    async def generate_stream(
        self, payload: dict[str, Any]
    ) -> AsyncIterator[dict[str, Any]]:
        """Stream completions from llama-server POST /v1/completions."""
        if not payload.get("prompt"):
            msg = "payload must contain 'prompt'"
            raise ValueError(msg)
        if not payload.get("stream", False):
            msg = (
                "LlamaCppStreamDriver requires stream=True. "
                "Use LlamaCppDriver for non-streaming requests."
            )
            raise ValueError(msg)

        session = await self._ensure_session()
        url = f"{self.config.llm_service_url.rstrip('/')}/v1/completions"
        request_body = build_completions_payload(
            payload, self.config.model_name, stream=True
        )
        state = _SseState(url=url, model=str(request_body["model"]))

        async with session.post(
            url, json=request_body, allow_redirects=False
        ) as response:
            if response.status != HTTPStatus.OK:
                text_body = await response.text()
                raise_for_llamacpp_error(
                    response.status, text_body, url=url, model=state.model
                )

            async for event in _iter_sse_events(response, state):
                _update_sse_metadata(event, state)
                choice = _extract_first_sse_choice(event)
                if choice is None:
                    continue
                if choice.get("finish_reason") is not None:
                    state.finish_reason = str(choice["finish_reason"])
                text = choice.get("text")
                if isinstance(text, str) and text:
                    yield {
                        "model": state.model,
                        "response": text,
                        "done": False,
                    }

            _ensure_sse_completed(state)
            final_chunk: dict[str, Any] = {
                "model": state.model,
                "response": "",
                "done": True,
                "done_reason": state.finish_reason,
            }
            apply_usage_and_timings(final_chunk, state.usage, state.timings)
            yield final_chunk

    async def chat_stream(
        self, payload: dict[str, Any]
    ) -> AsyncGenerator[dict[str, Any]]:
        """Stream chat completions from llama-server POST /v1/chat/completions."""
        if not payload.get("messages"):
            msg = "payload must contain 'messages'"
            raise ValueError(msg)

        session = await self._ensure_session()
        url = f"{self.config.llm_service_url.rstrip('/')}/v1/chat/completions"
        request_body = _build_chat_payload(payload, self.config, stream=True)
        state = _SseState(url=url, model=str(request_body["model"]))
        role = "assistant"
        tool_call_buffers: dict[int, _ToolCallBuffer] = {}

        async with session.post(
            url, json=request_body, allow_redirects=False
        ) as response:
            if response.status != HTTPStatus.OK:
                text_body = await response.text()
                raise_for_llamacpp_error(
                    response.status, text_body, url=url, model=state.model
                )

            async for event in _iter_sse_events(response, state):
                _update_sse_metadata(event, state)
                choice = _extract_first_sse_choice(event)
                if choice is None:
                    continue
                if choice.get("finish_reason") is not None:
                    state.finish_reason = str(choice["finish_reason"])
                delta = choice.get("delta")
                if not isinstance(delta, dict):
                    continue
                if isinstance(delta.get("role"), str) and delta["role"]:
                    role = delta["role"]
                raw_tool_calls = delta.get("tool_calls")
                if isinstance(raw_tool_calls, list):
                    _accumulate_tool_call_deltas(tool_call_buffers, raw_tool_calls)

                chunk_msg = _build_chat_delta_message(role, delta)
                if chunk_msg is not None:
                    yield {
                        "model": state.model,
                        "message": chunk_msg,
                        "done": False,
                    }

            _ensure_sse_completed(state)
            if tool_call_buffers:
                yield {
                    "model": state.model,
                    "message": {
                        "role": role,
                        "content": "",
                        "tool_calls": _finalize_tool_calls(tool_call_buffers),
                    },
                    "done": False,
                }

            final_chunk: dict[str, Any] = {
                "model": state.model,
                "message": {"role": role, "content": ""},
                "done": True,
                "done_reason": state.finish_reason,
            }
            apply_usage_and_timings(final_chunk, state.usage, state.timings)
            yield final_chunk

    async def chat_generate(self, payload: dict[str, Any]) -> dict[str, Any]:
        """Run non-streaming chat completion on llama-server POST /v1/chat/completions."""
        if not payload.get("messages"):
            msg = "payload must contain 'messages'"
            raise ValueError(msg)

        session = await self._ensure_session()
        url = f"{self.config.llm_service_url.rstrip('/')}/v1/chat/completions"
        request_body = _build_chat_payload(payload, self.config, stream=False)
        model = str(request_body["model"])

        async with session.post(
            url, json=request_body, allow_redirects=False
        ) as response:
            text_body = await response.text()
            if response.status != HTTPStatus.OK:
                raise_for_llamacpp_error(
                    response.status, text_body, url=url, model=model
                )
            return _translate_chat_response(text_body, model)


def _build_chat_delta_message(
    role: str, delta: dict[str, Any]
) -> dict[str, Any] | None:
    """Build an Ollama delta message when content or reasoning_content is present."""
    content = delta.get("content")
    reasoning = delta.get("reasoning_content")
    has_content = isinstance(content, str) and bool(content)
    has_reasoning = isinstance(reasoning, str) and bool(reasoning)
    if not has_content and not has_reasoning:
        return None
    msg: dict[str, Any] = {
        "role": role,
        "content": content if isinstance(content, str) else "",
    }
    if has_reasoning:
        msg["thinking"] = reasoning
    return msg
