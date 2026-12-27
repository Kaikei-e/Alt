"""Tests for LLM_BACKEND configuration validation and startup logging (ADR-001066)."""

import logging
from typing import Any

import pytest

from news_creator.config.config import NewsCreatorConfig
from news_creator.config.llm_config import LLMConfig
from news_creator.driver._llamacpp_common import build_completions_payload

pytestmark = pytest.mark.usefixtures("dummy_redis_password_file")


def test_llm_backend_raises_when_unset(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """Unset LLM_BACKEND must fail fast with ValueError naming LLM_BACKEND."""
    monkeypatch.delenv("LLM_BACKEND", raising=False)

    with pytest.raises(ValueError, match="LLM_BACKEND"):
        LLMConfig.from_env()

    with pytest.raises(ValueError, match="LLM_BACKEND"):
        NewsCreatorConfig()


def test_llm_backend_raises_when_empty(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """Empty LLM_BACKEND must fail fast with ValueError naming LLM_BACKEND."""
    monkeypatch.setenv("LLM_BACKEND", "")

    with pytest.raises(ValueError, match="LLM_BACKEND"):
        LLMConfig.from_env()

    with pytest.raises(ValueError, match="LLM_BACKEND"):
        NewsCreatorConfig()


def test_llm_config_requires_explicit_backend_argument() -> None:
    """LLMConfig must not carry an implicit dataclass default for backend."""
    llm_config_cls: Any = LLMConfig
    with pytest.raises(TypeError, match="backend"):
        llm_config_cls(
            service_url="http://localhost:11435",
            model_name="gemma4-e4b-q4km",
        )


@pytest.mark.parametrize("backend", ["ollama", "llamacpp"])
def test_llm_backend_accepts_supported_values(
    monkeypatch: pytest.MonkeyPatch,
    backend: str,
) -> None:
    """LLM_BACKEND accepts 'ollama' and 'llamacpp'."""
    monkeypatch.setenv("LLM_BACKEND", backend)

    llm_config = LLMConfig.from_env()
    config = NewsCreatorConfig()

    assert llm_config.backend == backend
    assert config.llm.backend == backend
    assert config.llm_backend == backend


@pytest.mark.parametrize(
    "invalid_value",
    [
        "",
        "   ",
        "vllm",
        "openai",
        "llama.cpp",
        "llama_cpp",
    ],
)
def test_llm_backend_rejects_invalid_values_at_config_load(
    monkeypatch: pytest.MonkeyPatch,
    invalid_value: str,
) -> None:
    """Any LLM_BACKEND value other than 'ollama' or 'llamacpp' must fail fast at config load."""
    monkeypatch.setenv("LLM_BACKEND", invalid_value)

    with pytest.raises(ValueError, match="LLM_BACKEND"):
        LLMConfig.from_env()

    with pytest.raises(ValueError, match="LLM_BACKEND"):
        NewsCreatorConfig()


@pytest.mark.parametrize(
    ("env_value", "expected_backend"),
    [
        ("ollama", "ollama"),
        ("llamacpp", "llamacpp"),
    ],
)
def test_llm_backend_logs_selected_backend_at_startup(
    monkeypatch: pytest.MonkeyPatch,
    caplog: pytest.LogCaptureFixture,
    env_value: str,
    expected_backend: str,
) -> None:
    """Startup config initialization must log llm_backend=<value> at INFO level."""
    monkeypatch.setenv("LLM_BACKEND", env_value)

    with caplog.at_level(logging.INFO):
        NewsCreatorConfig()

    expected_marker = f"llm_backend={expected_backend}"
    info_messages = [
        record.getMessage()
        for record in caplog.records
        if record.levelno == logging.INFO
    ]
    assert any(expected_marker in message for message in info_messages), (
        f"Expected INFO startup log containing {expected_marker!r}, "
        f"got: {info_messages}"
    )


@pytest.mark.parametrize(("configured", "sent"), [(None, 0.05), ("0.1", 0.1)])
def test_min_p_reaches_the_llama_server_request(
    monkeypatch: pytest.MonkeyPatch, configured: str | None, sent: float
) -> None:
    """The sampler must not depend on whatever default the backend ships with."""
    monkeypatch.delenv("LLM_MIN_P", raising=False)
    if configured is not None:
        monkeypatch.setenv("LLM_MIN_P", configured)

    payload = build_completions_payload(
        {"prompt": "x", "options": NewsCreatorConfig().get_llm_options()}, "model"
    )

    assert payload["min_p"] == pytest.approx(sent)
