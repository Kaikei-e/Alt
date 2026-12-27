"""LLM Configuration dataclass (Phase 1 refactoring).

Following Python 3.14 best practices:
- Frozen dataclass for immutable configuration
- Factory method for environment loading
"""

from __future__ import annotations

import logging
import os
from dataclasses import dataclass

from news_creator.config.inference_token import resolve_inference_token

logger = logging.getLogger(__name__)

_SUPPORTED_LLM_BACKENDS = frozenset({"ollama", "llamacpp"})


def _parse_llm_backend() -> str:
    """Parse and validate required LLM_BACKEND from environment."""
    raw = os.getenv("LLM_BACKEND")
    if raw is None:
        msg = (
            "LLM_BACKEND environment variable is required. "
            f"Supported values: {', '.join(sorted(_SUPPORTED_LLM_BACKENDS))}"
        )
        raise ValueError(msg)
    if raw in _SUPPORTED_LLM_BACKENDS:
        return raw
    msg = (
        f"Invalid LLM_BACKEND value: {raw!r}. "
        f"Supported values: {', '.join(sorted(_SUPPORTED_LLM_BACKENDS))}"
    )
    raise ValueError(msg)


@dataclass(frozen=True)
class LLMConfig:
    """Immutable configuration for LLM service settings."""

    service_url: str
    model_name: str
    backend: str
    timeout_seconds: int = 300
    keep_alive: str = "24h"
    keep_alive_8k: str = "24h"
    keep_alive_60k: str = "15m"
    num_ctx: int = 8192
    num_batch: int = 1024
    # Pin the offload split. Ollama forwards --n-gpu-layers to llama-server only
    # when num_gpu is in the request; without it llama.cpp auto-fits the layer
    # count to whatever VRAM is free and degrades to a CPU/GPU split, and gemma4
    # aborts at load in that configuration.
    num_gpu: int = 99
    num_predict: int = 1200
    temperature: float = 0.7
    top_p: float = 0.85
    top_k: int = 40
    # Sent explicitly because the backends' own defaults differ.
    min_p: float = 0.05
    repeat_penalty: float = 1.15
    # num_keep bounds what Ollama protects when a prompt overflows num_ctx.
    # A negative value resolves to len(tokens) (llm/llama_server.go), which keeps
    # the head and discards the tail — and the tail is the user's question and
    # the generation cue. Measured on a 22800-rune prompt that produced a
    # one-token reply with done_reason "length". Truncation must eat the middle.
    num_keep: int = 0
    stop_tokens: tuple[str, ...] = ("<turn|>",)
    # Summary-specific settings
    summary_num_predict: int = 1000
    summary_temperature: float = 0.5
    # Recap-specific output budget (separate from article summary)
    recap_summary_num_predict: int = 4000
    # Minimum average bullet length (chars) to pass quality gate
    recap_min_avg_bullet_length: int = 300
    # Repetition detection settings
    max_repetition_retries: int = 2
    repetition_threshold: float = 0.3
    # Recap settings
    recap_min_source_articles_for_llm: int = 1
    recap_min_representative_sentences_for_llm: int = 2
    recap_summary_temperature: float = 0.0
    recap_ja_ratio_threshold: float = 0.6
    recap_summary_repair_attempts: int = 2
    # Recap card settings: max new tokens budget passed to Ollama num_predict
    recap_card_max_new_tokens: int = 700
    recap_card_temperature: float = 0.2
    # Theme page settings: max new tokens budget passed to Ollama num_predict
    recap_theme_max_new_tokens: int = 2048

    # Inference Proxy Token
    inference_service_token: str | None = None

    def get_options(self) -> dict:
        """Get LLM options as a dictionary for Ollama 'options' field."""
        return {
            "num_ctx": self.num_ctx,
            "num_predict": self.num_predict,
            "num_batch": self.num_batch,
            "num_gpu": self.num_gpu,
            "temperature": self.temperature,
            "top_p": self.top_p,
            "top_k": self.top_k,
            "min_p": self.min_p,
            "repeat_penalty": self.repeat_penalty,
            "num_keep": self.num_keep,
            "stop": list(self.stop_tokens),
        }

    def get_keep_alive_for_model(
        self, model_name: str, model_8k_name: str, model_60k_name: str
    ) -> int | str:
        """Get keep_alive value for a specific model."""
        if model_name == model_8k_name:
            return self.keep_alive_8k
        if model_name == model_60k_name:
            return self.keep_alive_60k
        return self.keep_alive

    @classmethod
    def from_env(cls) -> LLMConfig:
        """Create LLMConfig from environment variables."""
        stop_tokens_str = os.getenv("LLM_STOP_TOKENS", "<turn|>")
        stop_tokens = tuple(
            token.strip() for token in stop_tokens_str.split(",") if token.strip()
        )
        if not stop_tokens:
            stop_tokens = ("<turn|>",)

        return cls(
            service_url=os.getenv("LLM_SERVICE_URL", "http://localhost:11435"),
            model_name=os.getenv("LLM_MODEL", "gemma4-e4b-q4km"),
            backend=_parse_llm_backend(),
            timeout_seconds=_get_int("LLM_TIMEOUT_SECONDS", 300),
            keep_alive=os.getenv("LLM_KEEP_ALIVE_SECONDS", "24h"),
            keep_alive_8k=os.getenv("LLM_KEEP_ALIVE_8K", "24h"),
            keep_alive_60k=os.getenv("LLM_KEEP_ALIVE_60K", "15m"),
            num_ctx=_get_int("LLM_NUM_CTX", 8192),
            num_batch=_get_int("LLM_NUM_BATCH", 1024),
            num_gpu=_get_int("LLM_NUM_GPU", 99),
            num_predict=_get_int("LLM_NUM_PREDICT", 1200),
            temperature=_get_float("LLM_TEMPERATURE", 0.7),
            top_p=_get_float("LLM_TOP_P", 0.85),
            top_k=_get_int("LLM_TOP_K", 40),
            min_p=_get_float("LLM_MIN_P", 0.05),
            repeat_penalty=_get_float("LLM_REPEAT_PENALTY", 1.15),
            num_keep=_get_int("LLM_NUM_KEEP", 0),
            stop_tokens=stop_tokens,
            summary_num_predict=_get_int("SUMMARY_NUM_PREDICT", 1000),
            summary_temperature=_get_float("SUMMARY_TEMPERATURE", 0.5),
            recap_summary_num_predict=_get_int("RECAP_SUMMARY_NUM_PREDICT", 4000),
            recap_min_avg_bullet_length=_get_int("RECAP_MIN_AVG_BULLET_LENGTH", 300),
            max_repetition_retries=_get_int("MAX_REPETITION_RETRIES", 2),
            repetition_threshold=_get_float("REPETITION_THRESHOLD", 0.3),
            recap_min_source_articles_for_llm=_get_int(
                "RECAP_MIN_SOURCE_ARTICLES_FOR_LLM", 1
            ),
            recap_min_representative_sentences_for_llm=_get_int(
                "RECAP_MIN_REPRESENTATIVE_SENTENCES_FOR_LLM", 2
            ),
            recap_summary_temperature=_get_float("RECAP_SUMMARY_TEMPERATURE", 0.0),
            recap_ja_ratio_threshold=_get_float("RECAP_JA_RATIO_THRESHOLD", 0.6),
            recap_summary_repair_attempts=_get_int("RECAP_SUMMARY_REPAIR_ATTEMPTS", 2),
            recap_card_max_new_tokens=_get_int("RECAP_CARD_MAX_NEW_TOKENS", 700),
            recap_card_temperature=_get_float("RECAP_CARD_TEMPERATURE", 0.2),
            recap_theme_max_new_tokens=_get_int("RECAP_THEME_MAX_NEW_TOKENS", 2048),
            inference_service_token=resolve_inference_token(),
        )


def _get_int(name: str, default: int) -> int:
    """Get integer value from environment variable."""
    raw = os.getenv(name)
    if raw is None:
        return default
    try:
        return int(raw)
    except ValueError as exc:
        msg = f"Invalid integer value for {name}: {raw!r}"
        raise ValueError(msg) from exc


def _get_float(name: str, default: float) -> float:
    """Get float value from environment variable."""
    raw = os.getenv(name)
    if raw is None:
        return default
    try:
        return float(raw)
    except ValueError as exc:
        msg = f"Invalid float value for {name}: {raw!r}"
        raise ValueError(msg) from exc
