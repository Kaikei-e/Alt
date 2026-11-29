"""Unit tests for search-indexer gateway.

Tests are aligned with search-indexer actual REST API:
  GET /v1/search → {query, hits: [{id, title, content, tags, score, published_at}]}

score is Meilisearch _rankingScore (0.0-1.0).
"""

from __future__ import annotations

from http import HTTPStatus
from unittest.mock import patch

import httpx
import pytest

import acolyte.gateway.search_indexer_gw as gw_mod
from acolyte.config.settings import Settings
from acolyte.gateway.memory_content_store import MemoryContentStore
from acolyte.gateway.search_indexer_gw import SearchIndexerGateway
from acolyte.port.evidence_provider import EvidenceProviderError, EvidenceStatusError
from tests.conftest import TEST_USER_ID

EXPECTED_DEFAULT_HIT_COUNT = 2
FIRST_HIT_SCORE = 0.85
SECOND_HIT_SCORE = 0.42
EXPECTED_STUB_WARNING_COUNT = 1


@pytest.fixture
def settings() -> Settings:
    return Settings(search_indexer_url="http://fake:9300")


@pytest.fixture
def content_store() -> MemoryContentStore:
    return MemoryContentStore()


@pytest.fixture
def mock_transport() -> httpx.MockTransport:
    def handler(request: httpx.Request) -> httpx.Response:
        if "/v1/search" in str(request.url):
            return httpx.Response(
                200,
                json={
                    "query": "AI",
                    "hits": [
                        {
                            "id": "art-1",
                            "title": "Test Article about AI",
                            "content": "Full article body text about artificial intelligence and market trends.",
                            "tags": ["AI", "technology"],
                            "published_at": "2026-09-01T00:00:00Z",
                        },
                        {
                            "id": "art-2",
                            "title": "Second Article",
                            "content": "Another article about technology.",
                            "tags": ["tech"],
                        },
                    ],
                },
            )
        return httpx.Response(404)

    return httpx.MockTransport(handler)


@pytest.mark.asyncio
async def test_search_articles_returns_metadata_only(
    settings: Settings, mock_transport: httpx.MockTransport, content_store: MemoryContentStore
) -> None:
    """ArticleHit should contain metadata fields only — no content."""
    async with httpx.AsyncClient(transport=mock_transport, base_url="http://fake:9300") as client:
        gw = SearchIndexerGateway(client, settings, content_store)
        hits = await gw.search_articles("AI trends", limit=10, user_id=TEST_USER_ID)

    assert len(hits) == EXPECTED_DEFAULT_HIT_COUNT
    assert hits[0].article_id == "art-1"
    assert hits[0].title == "Test Article about AI"
    assert hits[0].tags == ["AI", "technology"]
    assert hits[0].published_at == "2026-09-01T00:00:00Z"
    assert hits[1].published_at is None
    # score defaults to 0.0 since search-indexer doesn't return _rankingScore
    assert hits[0].score == 0.0


@pytest.mark.asyncio
async def test_search_articles_stores_content_in_content_store(
    settings: Settings, mock_transport: httpx.MockTransport, content_store: MemoryContentStore
) -> None:
    """Content from search response should be stored in ContentStore, not in ArticleHit."""
    async with httpx.AsyncClient(transport=mock_transport, base_url="http://fake:9300") as client:
        gw = SearchIndexerGateway(client, settings, content_store)
        await gw.search_articles("AI trends", limit=10, user_id=TEST_USER_ID)

    body = await content_store.fetch("art-1")
    assert body == "Full article body text about artificial intelligence and market trends."
    body2 = await content_store.fetch("art-2")
    assert body2 == "Another article about technology."


@pytest.mark.asyncio
async def test_search_articles_empty_response(settings: Settings, content_store: MemoryContentStore) -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, json={"query": "xyz", "hits": []})

    transport = httpx.MockTransport(handler)
    async with httpx.AsyncClient(transport=transport, base_url="http://fake:9300") as client:
        gw = SearchIndexerGateway(client, settings, content_store)
        hits = await gw.search_articles("xyz", limit=10, user_id=TEST_USER_ID)

    assert hits == []


@pytest.mark.asyncio
async def test_search_articles_extracts_score(settings: Settings, content_store: MemoryContentStore) -> None:
    """Score from search-indexer response should be propagated to ArticleHit."""

    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "query": "AI",
                "hits": [
                    {"id": "a1", "title": "T1", "content": "C1", "tags": [], "score": FIRST_HIT_SCORE},
                    {"id": "a2", "title": "T2", "content": "C2", "tags": [], "score": SECOND_HIT_SCORE},
                ],
            },
        )

    transport = httpx.MockTransport(handler)
    async with httpx.AsyncClient(transport=transport, base_url="http://fake:9300") as client:
        gw = SearchIndexerGateway(client, settings, content_store)
        hits = await gw.search_articles("AI", limit=10, user_id=TEST_USER_ID)

    assert hits[0].score == FIRST_HIT_SCORE
    assert hits[1].score == SECOND_HIT_SCORE


@pytest.mark.asyncio
async def test_search_articles_score_default_zero(settings: Settings, content_store: MemoryContentStore) -> None:
    """When score is missing from response, default to 0.0."""

    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "query": "AI",
                "hits": [{"id": "a1", "title": "T1", "content": "C1", "tags": []}],
            },
        )

    transport = httpx.MockTransport(handler)
    async with httpx.AsyncClient(transport=transport, base_url="http://fake:9300") as client:
        gw = SearchIndexerGateway(client, settings, content_store)
        hits = await gw.search_articles("AI", limit=10, user_id=TEST_USER_ID)

    assert hits[0].score == 0.0


@pytest.mark.asyncio
async def test_search_articles_extracts_language(settings: Settings, content_store: MemoryContentStore) -> None:
    """Language from search-indexer response should be propagated to ArticleHit."""

    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "query": "AI",
                "hits": [
                    {"id": "a1", "title": "T1", "content": "C1", "tags": [], "language": "ja"},
                    {"id": "a2", "title": "T2", "content": "C2", "tags": [], "language": "en"},
                ],
            },
        )

    transport = httpx.MockTransport(handler)
    async with httpx.AsyncClient(transport=transport, base_url="http://fake:9300") as client:
        gw = SearchIndexerGateway(client, settings, content_store)
        hits = await gw.search_articles("AI", limit=10, user_id=TEST_USER_ID)

    assert hits[0].language == "ja"
    assert hits[1].language == "en"


@pytest.mark.asyncio
async def test_search_articles_language_default_und(settings: Settings, content_store: MemoryContentStore) -> None:
    """When language is missing, default to 'und'."""

    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={"query": "AI", "hits": [{"id": "a1", "title": "T1", "content": "C1", "tags": []}]},
        )

    transport = httpx.MockTransport(handler)
    async with httpx.AsyncClient(transport=transport, base_url="http://fake:9300") as client:
        gw = SearchIndexerGateway(client, settings, content_store)
        hits = await gw.search_articles("AI", limit=10, user_id=TEST_USER_ID)

    assert hits[0].language == "und"


@pytest.mark.asyncio
async def test_search_recaps_returns_empty(
    settings: Settings, mock_transport: httpx.MockTransport, content_store: MemoryContentStore
) -> None:
    """Recap search via REST is not available — returns empty list."""
    async with httpx.AsyncClient(transport=mock_transport, base_url="http://fake:9300") as client:
        gw = SearchIndexerGateway(client, settings, content_store)
        hits = await gw.search_recaps("technology trends")

    assert hits == []


@pytest.mark.asyncio
async def test_stub_methods_emit_warning_once(
    settings: Settings,
    mock_transport: httpx.MockTransport,
    content_store: MemoryContentStore,
) -> None:
    """Unimplemented REST stubs must warn once so empty != unimplemented is visible."""
    gw_mod._stub_warned.clear()
    with patch.object(gw_mod.logger, "warning") as warn:
        async with httpx.AsyncClient(transport=mock_transport, base_url="http://fake:9300") as client:
            gw = SearchIndexerGateway(client, settings, content_store)
            await gw.search_recaps("q")
            await gw.search_recaps("q2")

    # One warning per stub method, not per call
    assert warn.call_count == EXPECTED_STUB_WARNING_COUNT
    event_methods = {c.kwargs.get("method") for c in warn.call_args_list}
    assert event_methods == {"search_recaps"}


@pytest.mark.asyncio
async def test_search_articles_raises_evidence_status_error(
    settings: Settings, content_store: MemoryContentStore
) -> None:
    transport = httpx.MockTransport(lambda req: httpx.Response(HTTPStatus.BAD_GATEWAY, text="Bad Gateway"))
    async with httpx.AsyncClient(transport=transport, base_url="http://fake:9300") as client:
        gw = SearchIndexerGateway(client, settings, content_store)
        with pytest.raises(EvidenceStatusError) as exc_info:
            await gw.search_articles("query", user_id=TEST_USER_ID)

    assert exc_info.value.status_code == HTTPStatus.BAD_GATEWAY
    assert "Bad Gateway" in exc_info.value.response_text


@pytest.mark.asyncio
async def test_search_articles_raises_evidence_provider_error_on_connection_failure(
    settings: Settings, content_store: MemoryContentStore
) -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        err = httpx.ConnectError("connection refused")
        raise err

    transport = httpx.MockTransport(handler)
    async with httpx.AsyncClient(transport=transport, base_url="http://fake:9300") as client:
        gw = SearchIndexerGateway(client, settings, content_store)
        with pytest.raises(EvidenceProviderError, match="request failed"):
            await gw.search_articles("query", user_id=TEST_USER_ID)


@pytest.mark.asyncio
async def test_hit_carries_the_returned_content_as_its_snippet(
    settings: Settings, content_store: MemoryContentStore, mock_transport: httpx.MockTransport
) -> None:
    gateway = SearchIndexerGateway(httpx.AsyncClient(transport=mock_transport), settings, content_store)

    hits = await gateway.search_articles("AI", user_id=TEST_USER_ID)

    assert hits[0].snippet == "Full article body text about artificial intelligence and market trends."
