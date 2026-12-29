"""Shared payload, response, and error helpers for llama.cpp drivers."""

from __future__ import annotations

import json
import logging
from http import HTTPStatus
from typing import Any, NoReturn

from news_creator.config.config import NewsCreatorConfig

logger = logging.getLogger(__name__)

_NANOSECONDS_PER_MILLISECOND = 1_000_000
_EXCEED_CONTEXT_ERROR_TYPE = "exceed_context_size_error"
_ERROR_PREVIEW_LEN = 200
_LOG_BODY_PREVIEW_LEN = 500
_PASSTHROUGH_OPTION_KEYS = (
    "temperature",
    "top_p",
    "top_k",
    "min_p",
    "repeat_penalty",
    "stop",
    "seed",
)


class ContextLengthExceededError(RuntimeError):
    """Raised when llama-server rejects a prompt exceeding its fixed context window."""


def build_auth_headers(config: NewsCreatorConfig) -> dict[str, str]:
    """Build optional Bearer authorization header from inference service token."""
    headers: dict[str, str] = {}
    token = config.llm.inference_service_token
    if token:
        headers["Authorization"] = f"Bearer {token}"
    return headers


def apply_sampling_options(body: dict[str, Any], options: object) -> None:
    """Map Ollama sampling options onto an OpenAI/llama.cpp request body.

    Ollama runner startup parameters (num_ctx, num_batch, num_gpu, num_keep)
    are omitted because llama-server fixes those at process startup.
    """
    if not isinstance(options, dict):
        return
    if options.get("num_predict") is not None:
        body["max_tokens"] = options["num_predict"]
    for key in _PASSTHROUGH_OPTION_KEYS:
        if options.get(key) is not None:
            body[key] = options[key]


def build_completions_payload(
    payload: dict[str, Any],
    default_model: str,
    *,
    stream: bool = False,
) -> dict[str, Any]:
    """Translate an Ollama /api/generate payload to llama-server /v1/completions."""
    body: dict[str, Any] = {
        "model": payload.get("model") or default_model,
        "prompt": payload["prompt"],
        "stream": stream,
    }
    if stream:
        body["stream_options"] = {"include_usage": True}

    apply_sampling_options(body, payload.get("options"))

    fmt = payload.get("format")
    if isinstance(fmt, dict):
        body["json_schema"] = fmt
    elif fmt == "json":
        body["json_schema"] = {"type": "object"}

    return body


def ms_to_ns(value: object) -> int | None:
    """Convert a millisecond numeric timing value to integer nanoseconds."""
    if isinstance(value, (int, float)) and not isinstance(value, bool):
        return round(value * _NANOSECONDS_PER_MILLISECOND)
    return None


def apply_usage_and_timings(
    target: dict[str, Any],
    usage: object,
    timings: object,
) -> None:
    """Populate Ollama token counts and nanosecond durations when present."""
    if isinstance(usage, dict):
        if usage.get("prompt_tokens") is not None:
            target["prompt_eval_count"] = usage["prompt_tokens"]
        if usage.get("completion_tokens") is not None:
            target["eval_count"] = usage["completion_tokens"]

    if isinstance(timings, dict):
        prompt_ns = ms_to_ns(timings.get("prompt_ms"))
        eval_ns = ms_to_ns(timings.get("predicted_ms"))
        if prompt_ns is not None:
            target["prompt_eval_duration"] = prompt_ns
        if eval_ns is not None:
            target["eval_duration"] = eval_ns
        if prompt_ns is not None or eval_ns is not None:
            target["total_duration"] = (prompt_ns or 0) + (eval_ns or 0)


def parse_context_overflow_message(text_body: str) -> str | None:
    """Return error message if body is a llama-server exceed_context_size_error payload."""
    try:
        parsed = json.loads(text_body)
    except json.JSONDecodeError:
        return None
    if not isinstance(parsed, dict):
        return None
    error_obj = parsed.get("error")
    if not isinstance(error_obj, dict):
        return None
    if error_obj.get("type") != _EXCEED_CONTEXT_ERROR_TYPE:
        return None
    return str(error_obj.get("message") or text_body[:_ERROR_PREVIEW_LEN])


def raise_for_llamacpp_error(
    status: int,
    text_body: str,
    *,
    url: str,
    model: str,
) -> NoReturn:
    """Raise ContextLengthExceededError on 400 overflow or RuntimeError otherwise."""
    if status == HTTPStatus.BAD_REQUEST:
        overflow_msg = parse_context_overflow_message(text_body)
        if overflow_msg is not None:
            logger.warning(
                "llama.cpp context length exceeded: %s",
                overflow_msg,
                extra={"url": url, "model": model},
            )
            raise ContextLengthExceededError(overflow_msg)

    logger.error(
        "llama.cpp API returned error: HTTP %s",
        status,
        extra={
            "status": status,
            "body": text_body[:_LOG_BODY_PREVIEW_LEN],
            "url": url,
            "model": model,
        },
    )
    msg = f"llama.cpp API error: HTTP {status} - {text_body[:_ERROR_PREVIEW_LEN]}"
    raise RuntimeError(msg)
