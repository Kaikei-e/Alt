"""Tests for LLM_BACKEND configuration validation and startup logging (ADR-001066)."""

import logging

import pytest

from news_creator.config.config import NewsCreatorConfig
from news_creator.config.llm_config import LLMConfig

pytestmark = pytest.mark.usefixtures("dummy_redis_password_file")


def test_llm_backend_defaults_to_ollama_when_unset(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """When LLM_BACKEND is unset, both LLMConfig and NewsCreatorConfig default to 'ollama'."""
    monkeypatch.delenv("LLM_BACKEND", raising=False)

    llm_config = LLMConfig.from_env()
    config = NewsCreatorConfig()

    assert llm_config.backend == "ollama"
    assert config.llm.backend == "ollama"
    assert config.llm_backend == "ollama"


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
        (None, "ollama"),
        ("ollama", "ollama"),
        ("llamacpp", "llamacpp"),
    ],
)
def test_llm_backend_logs_selected_backend_at_startup(
    monkeypatch: pytest.MonkeyPatch,
    caplog: pytest.LogCaptureFixture,
    env_value: str | None,
    expected_backend: str,
) -> None:
    """Startup config initialization must log llm_backend=<value> at INFO level."""
    if env_value is None:
        monkeypatch.delenv("LLM_BACKEND", raising=False)
    else:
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
