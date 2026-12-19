"""RED tests for tag-generator production entrypoint (auth_service.py) OTLP wiring and startup logs."""

from __future__ import annotations

import logging
import secrets
from pathlib import Path
from unittest.mock import AsyncMock, MagicMock, patch

import pytest
import structlog
from opentelemetry.sdk._logs import LoggingHandler

import auth_service
from tag_generator.infra.otel import OTelConfig, init_otel_provider


def _stub_auth_service_deps(monkeypatch: pytest.MonkeyPatch) -> None:
    """Stub PKI, inbound TLS, auth client, and background worker for isolated lifespan tests."""

    class _FakeHandle:
        async def aclose(self) -> None:
            return None

    async def _fake_enroll(_service_name: str) -> _FakeHandle:
        return _FakeHandle()

    async def _fake_tls(_app: object, _bind: object) -> _FakeHandle:
        return _FakeHandle()

    monkeypatch.setattr(auth_service, "start_enrollment", _fake_enroll)
    monkeypatch.setattr(auth_service, "start_inbound_tls_listener", _fake_tls)
    monkeypatch.setattr(auth_service.tag_service, "initialize", AsyncMock())
    monkeypatch.setattr(auth_service.tag_service, "cleanup", AsyncMock())
    monkeypatch.setattr(auth_service, "_run_background_tag_generation", lambda: None)


@pytest.mark.asyncio
async def test_auth_service_lifespan_initializes_and_shuts_down_otel_provider(
    monkeypatch: pytest.MonkeyPatch,
    tmp_path: Path,
) -> None:
    """auth_service.py (Dockerfile CMD) lifespan must init OTLP exporters with Bearer auth and shut them down."""
    _stub_auth_service_deps(monkeypatch)

    token_val = secrets.token_urlsafe(32)
    token_file = tmp_path / "rask_ingest_token"
    token_file.write_text(token_val, encoding="utf-8")

    monkeypatch.setenv("OTEL_ENABLED", "true")
    monkeypatch.setenv("OTEL_SERVICE_NAME", "tag-generator")
    monkeypatch.setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://rask-log-aggregator:4318")
    monkeypatch.setenv("RASK_INGEST_TOKEN_FILE", str(token_file))

    root_logger = logging.getLogger()
    orig_handlers = list(root_logger.handlers)
    orig_level = root_logger.level
    orig_structlog_cfg = structlog.get_config()

    mock_tracer_provider = MagicMock()
    mock_logger_provider = MagicMock()

    try:
        with (
            patch("tag_generator.infra.otel.OTLPSpanExporter") as mock_span_exp,
            patch("tag_generator.infra.otel.OTLPLogExporter") as mock_log_exp,
            patch("tag_generator.infra.otel.BatchSpanProcessor"),
            patch("tag_generator.infra.otel.BatchLogRecordProcessor"),
            patch("tag_generator.infra.otel.TracerProvider", return_value=mock_tracer_provider),
            patch("tag_generator.infra.otel.LoggerProvider", return_value=mock_logger_provider),
        ):
            async with auth_service.app.router.lifespan_context(auth_service.app):
                assert mock_span_exp.call_count == 1, (
                    "auth_service.py lifespan never initialized OTLPSpanExporter"
                )
                assert mock_log_exp.call_count == 1, (
                    "auth_service.py lifespan never initialized OTLPLogExporter"
                )

                _, span_kwargs = mock_span_exp.call_args
                assert span_kwargs.get("endpoint") == "http://rask-log-aggregator:4318/v1/traces"
                assert span_kwargs.get("headers") == {"Authorization": f"Bearer {token_val}"}

                _, log_kwargs = mock_log_exp.call_args
                assert log_kwargs.get("endpoint") == "http://rask-log-aggregator:4318/v1/logs"
                assert log_kwargs.get("headers") == {"Authorization": f"Bearer {token_val}"}

                assert any(isinstance(h, LoggingHandler) for h in root_logger.handlers), (
                    "auth_service.py lifespan must attach OTel LoggingHandler to root logger"
                )

            mock_tracer_provider.shutdown.assert_called_once()
            mock_logger_provider.shutdown.assert_called_once()
    finally:
        root_logger.handlers[:] = orig_handlers
        root_logger.setLevel(orig_level)
        structlog.configure(**orig_structlog_cfg)


@pytest.mark.asyncio
async def test_auth_service_lifespan_fails_fast_when_otel_enabled_and_token_missing(
    monkeypatch: pytest.MonkeyPatch,
    tmp_path: Path,
) -> None:
    """auth_service.py lifespan must fail fast at startup if OTEL_ENABLED=true and token file is missing."""
    _stub_auth_service_deps(monkeypatch)
    monkeypatch.setenv("OTEL_ENABLED", "true")
    monkeypatch.setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://rask-log-aggregator:4318")
    monkeypatch.setenv("RASK_INGEST_TOKEN_FILE", str(tmp_path / "missing_rask_token"))

    with pytest.raises(RuntimeError, match="RASK_INGEST_TOKEN_FILE"):
        async with auth_service.app.router.lifespan_context(auth_service.app):
            pass


def test_init_otel_provider_emits_explicit_otel_enabled_startup_log(
    monkeypatch: pytest.MonkeyPatch,
    tmp_path: Path,
) -> None:
    """init_otel_provider must emit an explicit otel_enabled startup log without leaking the token."""
    token_val = secrets.token_urlsafe(32)
    token_file = tmp_path / "rask_ingest_token"
    token_file.write_text(token_val, encoding="utf-8")

    monkeypatch.setenv("OTEL_ENABLED", "true")
    monkeypatch.setenv("OTEL_SERVICE_NAME", "tag-generator")
    monkeypatch.setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://rask-log-aggregator:4318")
    monkeypatch.setenv("RASK_INGEST_TOKEN_FILE", str(token_file))

    with (
        structlog.testing.capture_logs() as cap_logs,
        patch("tag_generator.infra.otel.OTLPSpanExporter"),
        patch("tag_generator.infra.otel.OTLPLogExporter"),
        patch("tag_generator.infra.otel.BatchSpanProcessor"),
        patch("tag_generator.infra.otel.BatchLogRecordProcessor"),
    ):
        shutdown = init_otel_provider(OTelConfig())
        try:
            enabled_events = [e for e in cap_logs if e.get("event") == "otel_enabled"]
            assert enabled_events, f"expected explicit otel_enabled startup log, got {cap_logs}"
            assert enabled_events[0].get("service_name") == "tag-generator"
            assert enabled_events[0].get("otlp_endpoint") == "http://rask-log-aggregator:4318"
            assert token_val not in str(cap_logs), "Bearer token leaked into startup logs"
        finally:
            shutdown()


def test_init_otel_provider_emits_explicit_otel_disabled_startup_log(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """init_otel_provider must emit an explicit otel_disabled startup log when OTEL_ENABLED=false."""
    monkeypatch.setenv("OTEL_ENABLED", "false")
    monkeypatch.delenv("RASK_INGEST_TOKEN_FILE", raising=False)

    with structlog.testing.capture_logs() as cap_logs:
        shutdown = init_otel_provider(OTelConfig())
        try:
            disabled_events = [e for e in cap_logs if e.get("event") == "otel_disabled"]
            assert disabled_events, f"expected explicit otel_disabled startup log, got {cap_logs}"
        finally:
            shutdown()


def test_otel_config_rejects_invalid_otel_enabled_value_fail_fast(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """OTEL_ENABLED values other than 'true' or 'false' must fail fast instead of silently disabling."""
    monkeypatch.setenv("OTEL_ENABLED", "maybe")

    with pytest.raises((RuntimeError, ValueError), match="OTEL_ENABLED"):
        OTelConfig()
