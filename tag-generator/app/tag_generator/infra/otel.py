"""OpenTelemetry provider for tag-generator service."""

import logging
import os
import re
import threading
from collections.abc import Callable
from pathlib import Path

import requests as _requests
import structlog
from opentelemetry import trace
from opentelemetry._logs import get_logger_provider, set_logger_provider
from opentelemetry.exporter.otlp.proto.http._log_exporter import OTLPLogExporter
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
from opentelemetry.sdk._logs import LoggerProvider, LoggingHandler
from opentelemetry.sdk._logs.export import BatchLogRecordProcessor
from opentelemetry.sdk.resources import Resource
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import BatchSpanProcessor

_RFC6750_B64TOKEN = re.compile(r"^[A-Za-z0-9\-._~+/]+=*\Z")

_DEFAULT_TIMEOUT_S = 7.0  # finite cap; SDK supplies its own value when calling post()
_SHUTDOWN_TIMEOUT_S = 3.0


def _cap_timeout(timeout: object) -> object:
    """Cap finite connection and read timeouts at 7.0 seconds.

    Preserves shorter requested values. Avoids unbounded fallback.
    """
    if timeout is None:
        return _DEFAULT_TIMEOUT_S
    if isinstance(timeout, (int, float)):
        return min(float(timeout), _DEFAULT_TIMEOUT_S)
    if isinstance(timeout, (tuple, list)):
        return tuple(
            min(float(t), _DEFAULT_TIMEOUT_S) if isinstance(t, (int, float)) else _DEFAULT_TIMEOUT_S for t in timeout
        )
    return _DEFAULT_TIMEOUT_S


class _NoRedirectSession(_requests.Session):
    """requests.Session subclass that never follows HTTP redirects.

    Per D02: OTLP exporters must not forward Authorization headers to a
    redirect destination. ``allow_redirects`` is forced ``False`` on every
    outgoing request so a 307/308 from the collector is treated as a failure
    rather than silently re-posting credentials to an arbitrary origin.

    System CA bundles, mTLS cert env vars, and proxy settings inherited from
    the base class continue to work without additional configuration.
    Timeouts are capped at 7 seconds to prevent unbounded hangs.
    """

    def request(self, method: str | bytes, url: str | bytes, **kwargs: object) -> _requests.Response:  # type: ignore[override]
        kwargs["allow_redirects"] = False
        t = kwargs.get("timeout")
        if t is None and "timeout" not in kwargs:
            kwargs["timeout"] = _DEFAULT_TIMEOUT_S
        else:
            kwargs["timeout"] = _cap_timeout(t)
        return super().request(method, url, **kwargs)  # type: ignore[arg-type]


class _RaskTokenError(RuntimeError):
    @classmethod
    def unreadable(cls, token_file: str, exc: OSError) -> _RaskTokenError:
        return cls(f"RASK_INGEST_TOKEN_FILE ({token_file}) could not be read: {exc}")

    @classmethod
    def invalid_chars(cls, token_file: str) -> _RaskTokenError:
        return cls(f"RASK_INGEST_TOKEN_FILE ({token_file}) contains invalid characters")


class _OTelConfigError(RuntimeError):
    @classmethod
    def invalid_enabled(cls, raw: str) -> _OTelConfigError:
        return cls(f"Invalid OTEL_ENABLED value: {raw!r} (expected 'true' or 'false')")


def _parse_otel_enabled(raw: str | None) -> bool:
    if raw is None:
        return True
    normalized = raw.strip().lower()
    if normalized == "true":
        return True
    if normalized == "false":
        return False
    raise _OTelConfigError.invalid_enabled(raw)


def load_rask_ingest_token() -> str:
    """Load nonempty startup token from RASK_INGEST_TOKEN_FILE (D02 contract).

    Never logs the credential. Raises RuntimeError on missing or empty file.
    """
    token_file = os.getenv("RASK_INGEST_TOKEN_FILE", "/run/secrets/rask_ingest_token")
    try:
        raw = Path(token_file).read_text(encoding="utf-8")
    except OSError as exc:
        raise _RaskTokenError.unreadable(token_file, exc) from exc
    except UnicodeDecodeError:
        raise _RaskTokenError.invalid_chars(token_file) from None

    token = raw.rstrip("\r\n")
    if not token or not _RFC6750_B64TOKEN.match(token):
        raise _RaskTokenError.invalid_chars(token_file)
    return token


class OTelConfig:
    """OpenTelemetry configuration from environment variables."""

    def __init__(self) -> None:
        self.service_name = os.getenv("OTEL_SERVICE_NAME", "tag-generator")
        self.service_version = os.getenv("SERVICE_VERSION", "0.0.0")
        self.environment = os.getenv("DEPLOYMENT_ENV", "development")
        self.otlp_endpoint = os.getenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://localhost:4318")
        self.enabled = _parse_otel_enabled(os.getenv("OTEL_ENABLED"))


def init_otel_provider(config: OTelConfig | None = None) -> Callable[[], None]:
    """
    Initialize OpenTelemetry providers for tracing and logging.

    Args:
        config: Optional OTel configuration. If None, reads from environment.

    Returns:
        A shutdown function to clean up providers.
    """
    if config is None:
        config = OTelConfig()

    log = structlog.get_logger(__name__)

    if not config.enabled:
        log.info("otel_disabled", reason="OTEL_ENABLED=false")
        return lambda: None

    # Load nonempty startup token only when telemetry enabled (D02 contract)
    rask_token = load_rask_ingest_token()
    otlp_headers = {"Authorization": f"Bearer {rask_token}"}

    # Create resource with service information
    resource = Resource.create(
        {
            "service.name": config.service_name,
            "service.version": config.service_version,
            "deployment.environment": config.environment,
        }
    )

    # Distinct no-redirect sessions per exporter to prevent header contamination (e.g. Content-Encoding)
    trace_session = _NoRedirectSession()

    # Initialize Tracer Provider
    tracer_provider = TracerProvider(resource=resource)
    trace_exporter = OTLPSpanExporter(
        endpoint=f"{config.otlp_endpoint}/v1/traces",
        headers=otlp_headers,
        session=trace_session,
    )
    tracer_provider.add_span_processor(BatchSpanProcessor(trace_exporter))
    trace.set_tracer_provider(tracer_provider)

    # Initialize Logger Provider
    log_session = _NoRedirectSession()
    logger_provider = LoggerProvider(resource=resource)
    log_exporter = OTLPLogExporter(
        endpoint=f"{config.otlp_endpoint}/v1/logs",
        headers=otlp_headers,
        session=log_session,
    )
    logger_provider.add_log_record_processor(BatchLogRecordProcessor(log_exporter))
    set_logger_provider(logger_provider)

    log.info(
        "otel_enabled",
        service_name=config.service_name,
        otlp_endpoint=config.otlp_endpoint,
    )

    def shutdown() -> None:
        """Send what is queued, but give up after _SHUTDOWN_TIMEOUT_S."""
        # A failed export logs an error; that must not land in the queue being emptied.
        root_logger = logging.getLogger()
        for handler in root_logger.handlers[:]:
            if isinstance(handler, LoggingHandler):
                root_logger.removeHandler(handler)

        def send_remaining() -> None:
            tracer_provider.shutdown()
            logger_provider.shutdown()

        sender = threading.Thread(target=send_remaining, name="otel-shutdown", daemon=True)
        sender.start()
        sender.join(_SHUTDOWN_TIMEOUT_S)
        if sender.is_alive():
            log.warning("otel_shutdown_timed_out", timeout_seconds=_SHUTDOWN_TIMEOUT_S)
            trace_exporter.shutdown()
            log_exporter.shutdown()
        trace_session.close()
        log_session.close()

    return shutdown


def get_otel_logging_handler() -> LoggingHandler | None:
    """
    Get an OTel logging handler for integration with standard logging.

    Returns:
        LoggingHandler if OTel is enabled, None otherwise.
    """
    config = OTelConfig()
    if not config.enabled:
        return None

    logger_provider = get_logger_provider()
    return LoggingHandler(logger_provider=logger_provider)
