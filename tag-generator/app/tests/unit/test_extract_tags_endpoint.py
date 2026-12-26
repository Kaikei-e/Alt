"""Tests for the POST /api/v1/extract-tags endpoint.

Service-to-service endpoint for extracting semantic tags from arbitrary text.
Used by recap-worker to tag recap genre outputs.
"""

import sys
import time
from http import HTTPStatus
from unittest.mock import AsyncMock, MagicMock, patch

import pytest
from fastapi.testclient import TestClient

from tag_extractor.extract import TagExtractionOutcome
from tag_extractor.input_sanitizer import _strip_closed_code_blocks


@pytest.fixture
def client(monkeypatch: pytest.MonkeyPatch) -> TestClient:
    """Create a test client authenticated as legitimate caller recap-worker."""
    monkeypatch.setenv("PEER_IDENTITY_TRUSTED", "on")
    monkeypatch.setenv("MTLS_ALLOWED_PEERS", "recap-worker")
    monkeypatch.delitem(sys.modules, "auth_service", raising=False)
    from auth_service import app  # noqa: PLC0415 - re-imports auth_service after monkeypatch sets env vars

    test_client = TestClient(app, client=("127.0.0.1", 44444))
    test_client.headers = {"x-alt-peer-identity": "recap-worker"}  # type: ignore[assignment]
    return test_client


@pytest.fixture
def mock_tag_extractor() -> MagicMock:
    """Mock the background tag service's tag extractor."""
    mock_outcome = TagExtractionOutcome(
        tags=["artificial-intelligence", "large-language-model", "gpu-computing"],
        confidence=0.85,
        tag_count=3,
        inference_ms=150.0,
        language="en",
        model_name="paraphrase-multilingual-MiniLM-L12-v2",
        sanitized_length=500,
        tag_confidences={
            "artificial-intelligence": 0.92,
            "large-language-model": 0.88,
            "gpu-computing": 0.75,
        },
        embedding_backend="onnxruntime",
    )

    mock_extractor = MagicMock()
    mock_extractor.extract_tags_with_metrics.return_value = mock_outcome
    return mock_extractor


class TestExtractTagsEndpoint:
    """Tests for POST /api/v1/extract-tags."""

    def test_success_returns_tags(self, client: TestClient, mock_tag_extractor: MagicMock) -> None:
        """Valid request returns extracted tags."""
        with patch("auth_service._background_tag_service") as mock_service:
            mock_service.tag_extractor = mock_tag_extractor

            resp = client.post(
                "/api/v1/extract-tags",
                json={"title": "Technology", "content": "AI and LLM are transforming computing with GPU acceleration."},
            )

        assert resp.status_code == HTTPStatus.OK
        body = resp.json()
        assert body["success"] is True
        assert "artificial-intelligence" in body["tags"]
        assert "large-language-model" in body["tags"]
        assert isinstance(body["confidence"], float)
        mock_tag_extractor.extract_tags_with_metrics.assert_called_once_with(
            "Technology",
            "AI and LLM are transforming computing with GPU acceleration.",
        )

    def test_empty_content_returns_empty_tags(self, client: TestClient) -> None:
        """Empty content returns empty tag list."""
        empty_outcome = TagExtractionOutcome(
            tags=[],
            confidence=0.0,
            tag_count=0,
            inference_ms=5.0,
            language="und",
            model_name="paraphrase-multilingual-MiniLM-L12-v2",
            sanitized_length=0,
            tag_confidences={},
            embedding_backend="onnxruntime",
        )

        mock_extractor = MagicMock()
        mock_extractor.extract_tags_with_metrics.return_value = empty_outcome

        with patch("auth_service._background_tag_service") as mock_service:
            mock_service.tag_extractor = mock_extractor

            resp = client.post(
                "/api/v1/extract-tags",
                json={"title": "Empty", "content": ""},
            )

        assert resp.status_code == HTTPStatus.OK
        body = resp.json()
        assert body["success"] is True
        assert body["tags"] == []

    def test_background_service_not_ready_returns_503(self, client: TestClient) -> None:
        """When background service hasn't initialized yet, returns 503."""
        with patch("auth_service._background_tag_service", None):
            resp = client.post(
                "/api/v1/extract-tags",
                json={"title": "Test", "content": "Some content"},
            )

        assert resp.status_code == HTTPStatus.SERVICE_UNAVAILABLE

    def test_offloads_ml_inference_via_asyncio_to_thread(
        self, client: TestClient, mock_tag_extractor: MagicMock
    ) -> None:
        """extract_tags_with_metrics is synchronous KeyBERT/SentenceTransformer
        inference; calling it directly inside this async endpoint would block
        the event loop. It must be dispatched via asyncio.to_thread instead of
        being awaited/called in-line on the request-handling coroutine."""
        with (
            patch("auth_service._background_tag_service") as mock_service,
            patch("auth_service.asyncio.to_thread", new_callable=AsyncMock) as mock_to_thread,
        ):
            mock_service.tag_extractor = mock_tag_extractor
            mock_to_thread.return_value = mock_tag_extractor.extract_tags_with_metrics.return_value

            resp = client.post(
                "/api/v1/extract-tags",
                json={"title": "Technology", "content": "AI and LLM are transforming computing."},
            )

        assert resp.status_code == HTTPStatus.OK
        mock_to_thread.assert_called_once_with(
            mock_tag_extractor.extract_tags_with_metrics,
            "Technology",
            "AI and LLM are transforming computing.",
        )
        mock_tag_extractor.extract_tags_with_metrics.assert_not_called()

    def test_extraction_error_returns_500(self, client: TestClient) -> None:
        """When tag extraction fails, returns 500."""
        mock_extractor = MagicMock()
        mock_extractor.extract_tags_with_metrics.side_effect = RuntimeError("model failed")

        with patch("auth_service._background_tag_service") as mock_service:
            mock_service.tag_extractor = mock_extractor

            resp = client.post(
                "/api/v1/extract-tags",
                json={"title": "Test", "content": "Some content"},
            )

        assert resp.status_code == HTTPStatus.INTERNAL_SERVER_ERROR

    def test_rejects_oversized_title_with_422(self, client: TestClient) -> None:
        """G7-07: Title exceeding 1000 chars is rejected at Pydantic boundary with 422."""
        resp = client.post(
            "/api/v1/extract-tags",
            json={"title": "t" * 1001, "content": "Valid content"},
        )
        assert resp.status_code == HTTPStatus.UNPROCESSABLE_CONTENT

    def test_rejects_oversized_content_with_422(self, client: TestClient) -> None:
        """G7-07: Content exceeding 100,000 chars is rejected at Pydantic boundary with 422."""
        resp = client.post(
            "/api/v1/extract-tags",
            json={"title": "Valid title", "content": "c" * 100_001},
        )
        assert resp.status_code == HTTPStatus.UNPROCESSABLE_CONTENT

    @pytest.mark.parametrize(
        "payload",
        [
            "<pre>" + ("a" * 50_000) + "<pre>" + ("b" * 50_000),
            ("<pre>" * 10_000) + ("</code>" * 7_000),
        ],
        ids=["two-unclosed-tags", "many-unmatched-closing-tags"],
    )
    def test_code_block_stripper_unclosed_tag_no_redos(self, payload: str) -> None:
        """Unmatched <pre>/<code> tags must run in linear time without dropping trailing text."""
        start = time.perf_counter()
        result = _strip_closed_code_blocks(payload)
        elapsed = time.perf_counter() - start
        max_linear_elapsed_seconds = 0.2
        assert result == payload
        assert elapsed < max_linear_elapsed_seconds
