"""llama.cpp server HTTP client driver (non-streaming completions and model listing)."""

from __future__ import annotations

import asyncio
import json
import logging
from dataclasses import dataclass
from http import HTTPStatus
from typing import Any

import aiohttp

from news_creator.config.config import NewsCreatorConfig
from news_creator.driver._llamacpp_common import (
    ContextLengthExceededError,
    apply_usage_and_timings,
    build_auth_headers,
    build_completions_payload,
    parse_context_overflow_message,
)

__all__ = ["ContextLengthExceededError", "LlamaCppDriver"]

logger = logging.getLogger(__name__)

_DEFAULT_CONNECT_TIMEOUT_SECONDS = 60
_DEFAULT_MAX_RETRIES = 3
_DEFAULT_BASE_DELAY_SECONDS = 1.0
_RETRY_JITTER_RATIO = 0.1


@dataclass(frozen=True)
class _AttemptMeta:
    url: str
    model: str
    max_retries: int
    base_delay: float


def _extract_first_choice(data: object) -> tuple[dict[str, Any], dict[str, Any]]:
    """Validate llama-server completion response and return (root_dict, choices[0])."""
    if isinstance(data, dict):
        choices = data.get("choices")
        if (
            isinstance(choices, list)
            and len(choices) > 0
            and isinstance(choices[0], dict)
            and "text" in choices[0]
        ):
            return data, choices[0]
    msg = "Invalid llama.cpp completion response: missing non-empty choices[0].text"
    raise RuntimeError(msg)


def _translate_completion_response(
    text_body: str, requested_model: str
) -> dict[str, Any]:
    """Parse llama-server /v1/completions JSON and map to Ollama /api/generate shape."""
    try:
        parsed = json.loads(text_body)
    except json.JSONDecodeError as err:
        msg = f"Failed to decode llama.cpp response: {err!s}. Body: {text_body[:200]}"
        raise RuntimeError(msg) from err

    data, choice = _extract_first_choice(parsed)
    response_text = choice.get("text")
    result: dict[str, Any] = {
        "response": "" if response_text is None else str(response_text),
        "model": str(data.get("model") or requested_model),
        "done": True,
        "done_reason": choice.get("finish_reason"),
    }
    apply_usage_and_timings(result, data.get("usage"), data.get("timings"))
    return result


class LlamaCppDriver:
    """HTTP client for llama-server OpenAI-compatible API (non-streaming requests)."""

    def __init__(self, config: NewsCreatorConfig) -> None:
        """Initialize llama.cpp driver with configuration."""
        self.config = config
        self.session: aiohttp.ClientSession | None = None

    async def initialize(self) -> None:
        """Initialize HTTP client session for non-streaming requests."""
        timeout = aiohttp.ClientTimeout(
            total=None,
            connect=_DEFAULT_CONNECT_TIMEOUT_SECONDS,
            sock_read=self.config.llm_timeout_seconds,
        )
        headers = build_auth_headers(self.config)

        self.session = aiohttp.ClientSession(timeout=timeout, headers=headers)
        logger.info(
            "llama.cpp driver initialized (non-streaming)",
            extra={
                "url": self.config.llm_service_url,
                "timeout_seconds": self.config.llm_timeout_seconds,
            },
        )

    async def cleanup(self) -> None:
        """Close the HTTP client session."""
        if self.session and not self.session.closed:
            await self.session.close()
            logger.info("llama.cpp driver cleaned up")

    @staticmethod
    async def _sleep_before_attempt(attempt: int, meta: _AttemptMeta) -> None:
        if attempt <= 0:
            return
        delay = meta.base_delay * (2 ** (attempt - 1))
        wait_time = delay + delay * _RETRY_JITTER_RATIO
        logger.info(
            "Retrying llama.cpp API call (attempt %s/%s)",
            attempt + 1,
            meta.max_retries + 1,
            extra={
                "url": meta.url,
                "model": meta.model,
                "wait_time_seconds": wait_time,
            },
        )
        await asyncio.sleep(wait_time)

    @staticmethod
    async def _handle_non_ok_response(
        response: aiohttp.ClientResponse,
        attempt: int,
        meta: _AttemptMeta,
    ) -> bool:
        text_body = await response.text()
        if response.status == HTTPStatus.BAD_REQUEST:
            overflow_msg = parse_context_overflow_message(text_body)
            if overflow_msg is not None:
                logger.warning(
                    "llama.cpp context length exceeded: %s",
                    overflow_msg,
                    extra={"url": meta.url, "model": meta.model},
                )
                raise ContextLengthExceededError(overflow_msg)

        logger.error(
            "llama.cpp API returned error: HTTP %s",
            response.status,
            extra={
                "status": response.status,
                "body": text_body[:500],
                "url": meta.url,
                "model": meta.model,
                "attempt": attempt + 1,
            },
        )
        is_retryable = response.status >= HTTPStatus.INTERNAL_SERVER_ERROR
        if is_retryable and attempt < meta.max_retries:
            return True
        msg = f"llama.cpp API error: HTTP {response.status} - {text_body[:200]}"
        raise RuntimeError(msg)

    def _handle_network_error(
        self,
        err: TimeoutError | aiohttp.ClientError,
        attempt: int,
        meta: _AttemptMeta,
    ) -> None:
        logger.error(
            "llama.cpp API request failed: %s",
            err,
            extra={
                "error": str(err),
                "error_type": type(err).__name__,
                "url": meta.url,
                "model": meta.model,
                "attempt": attempt + 1,
            },
            exc_info=err,
        )
        if attempt < meta.max_retries:
            return
        msg = (
            f"llama.cpp API failed after {meta.max_retries + 1} attempts: "
            f"{type(err).__name__} - {err!s}"
        )
        raise RuntimeError(msg) from err

    async def generate(self, payload: dict[str, Any]) -> dict[str, Any]:
        """Call llama-server POST /v1/completions and return an Ollama-shaped response."""
        if not payload.get("prompt"):
            msg = "payload must contain 'prompt'"
            raise ValueError(msg)
        if payload.get("stream", False):
            msg = (
                "LlamaCppDriver does not support streaming. "
                "Use LlamaCppStreamDriver instead."
            )
            raise ValueError(msg)

        if self.session is None or self.session.closed:
            await self.initialize()
        if self.session is None:
            msg = "Session not initialized. Call initialize() first."
            raise RuntimeError(msg)

        url = f"{self.config.llm_service_url.rstrip('/')}/v1/completions"
        request_body = build_completions_payload(payload, self.config.model_name)
        model = str(request_body["model"])
        meta = _AttemptMeta(
            url=url,
            model=model,
            max_retries=_DEFAULT_MAX_RETRIES,
            base_delay=_DEFAULT_BASE_DELAY_SECONDS,
        )

        for attempt in range(meta.max_retries + 1):
            try:
                await self._sleep_before_attempt(attempt, meta)
                async with self.session.post(
                    url, json=request_body, allow_redirects=False
                ) as response:
                    if response.status != HTTPStatus.OK:
                        await self._handle_non_ok_response(response, attempt, meta)
                        continue
                    text_body = await response.text()
                    return _translate_completion_response(text_body, model)
            except (TimeoutError, aiohttp.ClientError) as err:
                self._handle_network_error(err, attempt, meta)

        msg = f"llama.cpp API failed after {meta.max_retries + 1} attempts"
        raise RuntimeError(msg)

    async def list_tags(self) -> dict[str, Any]:
        """Call llama-server GET /v1/models and return Ollama's {'models': [...]} shape."""
        if self.session is None or self.session.closed:
            await self.initialize()
        if self.session is None:
            msg = "Session not initialized. Call initialize() first."
            raise RuntimeError(msg)

        url = f"{self.config.llm_service_url.rstrip('/')}/v1/models"
        try:
            async with self.session.get(url, allow_redirects=False) as response:
                text_body = await response.text()
                if response.status != HTTPStatus.OK:
                    logger.error(
                        "llama.cpp models API returned error",
                        extra={"status": response.status, "body": text_body[:500]},
                    )
                    msg = f"llama.cpp models API error: HTTP {response.status}"
                    raise RuntimeError(msg)
                try:
                    parsed = json.loads(text_body)
                except json.JSONDecodeError as err:
                    msg = "Failed to decode llama.cpp models response"
                    raise RuntimeError(msg) from err
        except aiohttp.ClientError as err:
            msg = f"llama.cpp models API request failed: {err}"
            raise RuntimeError(msg) from err

        if isinstance(parsed, dict):
            entries = parsed.get("data")
            if isinstance(entries, list):
                models = [
                    {"name": str(entry["id"]), "model": str(entry["id"])}
                    for entry in entries
                    if isinstance(entry, dict) and entry.get("id")
                ]
                return {"models": models}
        msg = "Invalid llama.cpp models response: missing 'data' list"
        raise RuntimeError(msg)

    async def verify_upstream_kind(self) -> None:
        """Verify that the configured upstream serves llama-server's /v1/models signature."""
        if self.session is None or self.session.closed:
            await self.initialize()
        if self.session is None:
            msg = "Session not initialized. Call initialize() first."
            raise RuntimeError(msg)

        url = f"{self.config.llm_service_url.rstrip('/')}/v1/models"
        try:
            async with self.session.get(url, allow_redirects=False) as response:
                text_body = await response.text()
                status = response.status
        except aiohttp.ClientError as err:
            msg = (
                f"Upstream verification failed for LLM_BACKEND=llamacpp at "
                f"{self.config.llm_service_url} (GET /v1/models): {err}"
            )
            raise RuntimeError(msg) from err

        if not (HTTPStatus.OK <= status < HTTPStatus.MULTIPLE_CHOICES):
            msg = (
                f"Upstream verification failed for LLM_BACKEND=llamacpp at "
                f"{self.config.llm_service_url}: GET /v1/models returned HTTP {status}"
            )
            raise RuntimeError(msg)

        try:
            parsed = json.loads(text_body)
        except json.JSONDecodeError as err:
            msg = (
                f"Upstream verification failed for LLM_BACKEND=llamacpp at "
                f"{self.config.llm_service_url}: invalid JSON from GET /v1/models"
            )
            raise RuntimeError(msg) from err

        entries = parsed.get("data") if isinstance(parsed, dict) else None
        if not isinstance(entries, list) or not entries:
            msg = (
                f"Upstream verification failed for LLM_BACKEND=llamacpp at "
                f"{self.config.llm_service_url}: GET /v1/models returned empty or "
                f"missing 'data' list"
            )
            raise RuntimeError(msg)

        unexpected_owners = [
            entry.get("owned_by") if isinstance(entry, dict) else None
            for entry in entries
            if not isinstance(entry, dict) or entry.get("owned_by") != "llamacpp"
        ]
        if unexpected_owners:
            msg = (
                f"Upstream at {self.config.llm_service_url} does not match "
                f"LLM_BACKEND=llamacpp: GET /v1/models returned unexpected "
                f"owned_by={unexpected_owners!r} (expected 'llamacpp')"
            )
            raise RuntimeError(msg)
