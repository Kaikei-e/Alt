import logging
from unittest.mock import MagicMock

import pytest
import structlog

import tag_generator.service
from main import TagGeneratorConfig, TagGeneratorService


@pytest.fixture(autouse=True)
def setup_test_logging(monkeypatch: pytest.MonkeyPatch) -> None:
    """Override conftest.py's logging configuration to use stdlib logger for caplog."""
    # Set service name for tests via environment variable
    monkeypatch.setenv("SERVICE_NAME", "tag-generator-test")
    # Backend API URL is required (legacy DB mode removed)
    monkeypatch.setenv("BACKEND_API_MTLS_URL", "http://localhost:9101")

    # Configure structlog to use standard logging (allows caplog to capture)
    structlog.configure(
        processors=[
            structlog.contextvars.merge_contextvars,
            structlog.stdlib.add_log_level,
            structlog.stdlib.add_logger_name,
            structlog.processors.TimeStamper(fmt="iso"),
            structlog.stdlib.PositionalArgumentsFormatter(),
            structlog.processors.StackInfoRenderer(),
            structlog.processors.format_exc_info,
            structlog.processors.UnicodeDecoder(),
            structlog.stdlib.render_to_log_kwargs,  # Integrates with standard logging
        ],
        logger_factory=structlog.stdlib.LoggerFactory(),
        wrapper_class=structlog.stdlib.BoundLogger,
        cache_logger_on_first_use=False,
    )

    # Bind service name
    structlog.contextvars.bind_contextvars(service="tag-generator-test")

    # Configure root logger for caplog
    root_logger = logging.getLogger()
    root_logger.setLevel(logging.DEBUG)  # Set to DEBUG to capture all levels
    root_logger.handlers = []  # Remove all handlers so caplog can add its own

    # Re-initialize module-level loggers to use new configuration
    tag_generator.service.logger = structlog.get_logger(tag_generator.service.__name__)


@pytest.fixture
def mock_tag_generator_service() -> TagGeneratorService:
    config = TagGeneratorConfig(
        processing_interval=1,
        error_retry_interval=1,
        batch_limit=1,
        max_connection_retries=1,
        connection_retry_delay=0.1,
    )
    service = TagGeneratorService(config)
    service.article_fetcher = MagicMock()
    service.tag_extractor = MagicMock()
    service.tag_inserter = MagicMock()
    return service


def test_tag_generator_service_initialization_logs(
    mock_tag_generator_service: TagGeneratorService,
    caplog: pytest.LogCaptureFixture,
) -> None:
    """Test that TagGeneratorService logs initialization messages properly."""
    with caplog.at_level(logging.INFO):
        caplog.clear()

        # Re-initialize service to capture init logs
        config = TagGeneratorConfig(
            processing_interval=1,
            error_retry_interval=1,
            batch_limit=1,
            max_connection_retries=1,
            connection_retry_delay=0.1,
        )
        TagGeneratorService(config)

        # Check that initialization logs are present
        log_messages = [record.getMessage() for record in caplog.records]

        # Look for initialization message
        init_found = any("Tag Generator Service initialized" in msg for msg in log_messages)
        config_found = any("configured" in msg.lower() or "Configuration:" in msg for msg in log_messages)

        assert init_found, f"Should log service initialization. Log messages: {log_messages}"
        assert config_found, f"Should log configuration. Log messages: {log_messages}"

        # Verify that service context appears in log records (check extra attributes)
        for record in caplog.records:
            if "Tag Generator Service initialized" in record.getMessage():
                # Check that service name appears in extra attributes or message
                service_in_message = "tag-generator-test" in record.getMessage()
                service_in_extra = hasattr(record, "service") and record.service == "tag-generator-test"
                assert service_in_message or service_in_extra, (
                    f"Service name should appear in log. Message: {record.getMessage()}, "
                    f"Extra: {getattr(record, '__dict__', {})}"
                )
