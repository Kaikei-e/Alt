"""
Global pytest configuration and fixtures for the tag-generator service.
Provides mocks for ML models and NLTK dependencies to enable testing without
external downloads.
"""

import builtins
import importlib.util
import inspect
import logging
import os
import sys
import tempfile
import typing
from collections.abc import Callable, Iterator
from pathlib import Path
from unittest.mock import MagicMock, mock_open, patch

import pytest
import structlog

_rask_env_state: dict[str, tempfile.TemporaryDirectory[str] | str | None] = {
    "directory": None,
    "token_file": None,
    "otel_enabled": None,
}


def pytest_configure() -> None:
    """Supply a test-only ingest credential before application imports during collection."""
    _rask_env_state["token_file"] = os.environ.get("RASK_INGEST_TOKEN_FILE")
    _rask_env_state["otel_enabled"] = os.environ.get("OTEL_ENABLED")
    temp_dir = tempfile.TemporaryDirectory(prefix="tag-test-rask-")
    _rask_env_state["directory"] = temp_dir
    token_path = Path(temp_dir.name) / "ingest-token"
    token_path.write_text("TestRaskIngestToken1234567890", encoding="utf-8")
    os.environ["RASK_INGEST_TOKEN_FILE"] = str(token_path)
    # Ordinary unit imports must not start background exporters to a real collector.
    # Exporter wire tests explicitly enable telemetry in their isolated child processes.
    os.environ["OTEL_ENABLED"] = "false"


def pytest_unconfigure() -> None:
    """Restore the caller environment and remove the test-only credential."""
    orig_token = _rask_env_state["token_file"]
    if orig_token is None:
        os.environ.pop("RASK_INGEST_TOKEN_FILE", None)
    else:
        os.environ["RASK_INGEST_TOKEN_FILE"] = str(orig_token)
    orig_otel = _rask_env_state["otel_enabled"]
    if orig_otel is None:
        os.environ.pop("OTEL_ENABLED", None)
    else:
        os.environ["OTEL_ENABLED"] = str(orig_otel)
    temp_dir = _rask_env_state["directory"]
    if isinstance(temp_dir, tempfile.TemporaryDirectory):
        temp_dir.cleanup()


def _patch_typing_eval_type_for_pydantic_compat() -> None:
    """Shim a CPython 3.14.0rc2 / pydantic 2.13.4 version-skew bug.

    pydantic's `_typing_extra._eval_type` (for sys.version_info >= (3, 14))
    unconditionally calls `typing._eval_type(..., prefer_fwd_module=True)`.
    That keyword was added to `typing._eval_type` late in the 3.14 dev
    cycle; this sandbox's interpreter is an earlier 3.14.0rc2 build that
    predates it, so the plain keyword raises `TypeError`, which pydantic's
    own fallback path then turns into a bare `AssertionError` on any
    `BaseModel`/`BaseSettings` subclass -- collapsing every test that
    imports pydantic (transitively, almost the whole suite, via this
    session-scoped autouse fixture module).

    This only engages when the running interpreter's `typing._eval_type`
    signature actually lacks the keyword, so it is a no-op (does nothing)
    on any interpreter where pydantic and the stdlib already agree.
    """
    original = typing._eval_type  # type: ignore[attr-defined]
    accepted = set(inspect.signature(original).parameters)
    if "prefer_fwd_module" in accepted:
        return

    def _eval_type_compat(*args: object, **kwargs: object) -> object:
        filtered = {k: v for k, v in kwargs.items() if k in accepted}
        return original(*args, **filtered)

    typing._eval_type = _eval_type_compat  # type: ignore[attr-defined]


_patch_typing_eval_type_for_pydantic_compat()


@pytest.fixture(scope="session", autouse=True)
def mock_ml_models() -> Iterator[dict[str, MagicMock]]:
    """Mock all ML model classes to avoid requiring actual model downloads in tests."""

    # Create mock classes that behave like the real ones
    mock_sentence_transformer = MagicMock()
    mock_sentence_transformer.encode.return_value = [[0.1, 0.2, 0.3]]  # Mock embeddings

    mock_keybert = MagicMock()
    mock_keybert.extract_keywords.return_value = [
        ("machine learning", 0.8),
        ("ai", 0.6),
    ]

    mock_tagger = MagicMock()
    mock_tagger.parse.return_value = [
        MagicMock(surface="機械", pos="名詞-普通名詞-一般"),
        MagicMock(surface="学習", pos="名詞-普通名詞-サ変可能"),
    ]

    # Mock the model classes themselves
    with (
        patch(
            "tag_extractor.extract.SentenceTransformer",
            return_value=mock_sentence_transformer,
        ),
        patch("tag_extractor.extract.KeyBERT", return_value=mock_keybert),
        patch("tag_extractor.extract.Tagger", return_value=mock_tagger),
        patch(
            "tag_extractor.model_manager.SentenceTransformer",
            return_value=mock_sentence_transformer,
        ),
        patch("tag_extractor.model_manager.KeyBERT", return_value=mock_keybert),
        patch("tag_extractor.model_manager.Tagger", return_value=mock_tagger),
    ):
        yield {
            "sentence_transformer": mock_sentence_transformer,
            "keybert": mock_keybert,
            "tagger": mock_tagger,
        }


@pytest.fixture(autouse=True)
def _install_mock_sklearn(monkeypatch: pytest.MonkeyPatch) -> None:
    """Stand in for scikit-learn, which only the ml dependency group installs."""
    if importlib.util.find_spec("sklearn") is None:
        mock_sklearn = MagicMock()
        monkeypatch.setitem(sys.modules, "sklearn", mock_sklearn)
        monkeypatch.setitem(sys.modules, "sklearn.feature_extraction", mock_sklearn.feature_extraction)
        monkeypatch.setitem(sys.modules, "sklearn.feature_extraction.text", mock_sklearn.feature_extraction.text)


@pytest.fixture(scope="session", autouse=True)
def mock_nltk_data() -> Iterator[dict[str, dict[str, list[str]] | Callable[[str, str], list[str]]]]:
    """Mock NLTK data to avoid requiring downloads."""

    # Mock stopwords
    mock_stopwords = {
        "english": [
            "the",
            "a",
            "an",
            "is",
            "are",
            "was",
            "were",
            "be",
            "been",
            "being",
            "have",
            "has",
            "had",
            "do",
            "does",
            "did",
            "will",
            "would",
            "should",
            "could",
            "may",
            "might",
            "must",
            "can",
            "to",
            "of",
            "in",
            "for",
            "on",
            "at",
            "by",
            "with",
            "from",
            "as",
            "but",
            "or",
            "and",
            "not",
            "this",
            "that",
            "these",
            "those",
        ]
    }

    # Create a mock stopwords corpus that doesn't try to load data
    mock_stopwords_corpus = MagicMock()
    mock_stopwords_corpus.words.side_effect = lambda lang="english": mock_stopwords.get(lang, [])

    # Mock punkt tokenizer
    def mock_sent_tokenize(text: str, language: str = "english") -> list[str]:
        _ = language
        return text.split(". ") if ". " in text else [text]

    with (
        patch("nltk.corpus.stopwords", mock_stopwords_corpus),
        patch("nltk.tokenize.sent_tokenize", side_effect=mock_sent_tokenize),
        patch("nltk.download", return_value=True),
    ):
        yield {"stopwords": mock_stopwords, "sent_tokenize": mock_sent_tokenize}


@pytest.fixture(scope="session", autouse=True)
def mock_stopword_files() -> Iterator[None]:
    """Mock the stopwords files to avoid file system dependencies."""

    ja_stopwords_content = """の
に
は
を
が
で
と
から
まで
より
について
によって
における
"""

    en_stopwords_content = """the
a
an
is
are
was
were
be
been
being
have
has
had
"""

    _real_open = builtins.open

    def mock_open_file(filepath: str | os.PathLike[str], *args: object, **kwargs: object) -> object:
        filepath_str = str(filepath)
        if "stopwords_ja.txt" in filepath_str:
            return mock_open(read_data=ja_stopwords_content)(*args, **kwargs)
        if "stopwords_en.txt" in filepath_str:
            return mock_open(read_data=en_stopwords_content)(*args, **kwargs)
        # Fallback to original open for other files
        return _real_open(filepath, *args, **kwargs)  # type: ignore[call-overload]

    with patch("builtins.open", side_effect=mock_open_file):
        yield


@pytest.fixture
def mock_database_connection() -> Iterator[MagicMock]:
    """Mock database connections for testing without DB dependencies."""
    mock_conn = MagicMock()
    mock_cursor = MagicMock()
    mock_cursor.fetchall.return_value = []
    mock_cursor.fetchone.return_value = None
    mock_cursor.rowcount = 0
    mock_conn.cursor.return_value.__enter__.return_value = mock_cursor

    with patch("psycopg2.connect", return_value=mock_conn):
        yield mock_conn


@pytest.fixture
def mock_model_manager() -> MagicMock:
    """Provide a mock model manager for testing."""
    mock_manager = MagicMock()

    # Mock stopwords
    ja_stopwords = {"の", "に", "は", "を", "が", "で", "と"}
    en_stopwords = {"the", "a", "an", "is", "are", "was", "were", "be"}
    mock_manager.get_stopwords.return_value = (ja_stopwords, en_stopwords)

    # Mock models
    mock_embedder = MagicMock()
    mock_embedder.encode.return_value = [[0.1, 0.2, 0.3]]

    mock_keybert = MagicMock()
    mock_keybert.extract_keywords.return_value = [("test", 0.8)]

    mock_tagger = MagicMock()
    mock_tagger.parse.return_value = []

    mock_manager.get_models.return_value = (mock_embedder, mock_keybert, mock_tagger)
    mock_manager.is_loaded.return_value = True

    return mock_manager


@pytest.fixture
def mock_language_detection() -> Iterator[MagicMock]:
    """Mock language detection to avoid external dependencies."""
    with patch("langdetect.detect") as mock_detect:
        mock_detect.return_value = "en"  # Default to English
        yield mock_detect


@pytest.fixture
def sample_article_data() -> dict[str, str]:
    """Provide sample article data for testing."""
    return {
        "title": "Machine Learning Tutorial",
        "content": "This is a comprehensive tutorial about machine learning algorithms and neural networks.",
        "url": "https://example.com/ml-tutorial",
    }


@pytest.fixture
def japanese_article_data() -> dict[str, str]:
    """Provide sample Japanese article data for testing."""
    return {
        "title": "機械学習の基礎",
        "content": "機械学習は人工知能の一分野で、コンピュータがデータから学習する技術です。",
        "url": "https://example.com/ml-basics-ja",
    }


# Configure logging for tests
@pytest.fixture(scope="session", autouse=True)
def configure_test_logging() -> None:
    """Configure logging for tests to avoid noise in test output."""
    # Reduce log level for tests
    logging.getLogger().setLevel(logging.WARNING)

    # Configure structlog for testing
    structlog.configure(
        processors=[
            structlog.stdlib.filter_by_level,
            structlog.stdlib.add_logger_name,
            structlog.stdlib.add_log_level,
            structlog.testing.LogCapture(),
        ],
        wrapper_class=structlog.stdlib.BoundLogger,
        logger_factory=structlog.testing.CapturingLoggerFactory(),
        cache_logger_on_first_use=True,
    )


# Environment setup
@pytest.fixture(scope="session", autouse=True)
def test_environment() -> Iterator[None]:
    """Set up test environment variables."""
    os.environ["SERVICE_NAME"] = "tag-generator-test"
    os.environ["LOG_LEVEL"] = "WARNING"
    yield
    # Cleanup
    if "SERVICE_NAME" in os.environ:
        del os.environ["SERVICE_NAME"]
    if "LOG_LEVEL" in os.environ:
        del os.environ["LOG_LEVEL"]
