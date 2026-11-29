"""The Gatherer keeps each hit's published_at on the evidence item it builds."""

from __future__ import annotations

from typing import Any, cast

import pytest

from acolyte.port.evidence_provider import ArticleHit
from acolyte.usecase.graph.nodes.gatherer_node import GathererNode
from acolyte.usecase.graph.state import ReportGenerationState
from tests.conftest import TEST_USER_ID
from tests.gatherer_deps import GATHERER_DEPS

PUBLISHED_AT = "2026-11-01T09:00:00Z"
SNIPPET = "Example snippet of the article."


class _Evidence:
    async def search_articles(self, query: str, **_: object) -> list[ArticleHit]:
        return [
            ArticleHit(
                article_id="art-1",
                title="Example",
                score=0.9,
                language="en",
                published_at=PUBLISHED_AT,
                snippet=SNIPPET,
            )
        ]

    async def search_recaps(self, query: str, limit: int = 10) -> list[Any]:
        return []


async def _gather(outline: list[dict]) -> list[dict]:
    node = GathererNode(_Evidence(), **GATHERER_DEPS)  # type: ignore[arg-type]
    state = cast(
        ReportGenerationState,
        {"user_id": TEST_USER_ID, "brief": {"topic": "Example topic"}, "outline": outline},
    )
    result = await node(state)
    return [e for e in result["evidence"] if e["type"] == "article"]


@pytest.mark.asyncio
async def test_facet_path_carries_published_at() -> None:
    items = await _gather([{"key": "a", "query_facets": [{"raw_query": "Example topic", "must_have_terms": []}]}])
    assert [i["published_at"] for i in items] == [PUBLISHED_AT]


@pytest.mark.asyncio
async def test_legacy_path_carries_published_at() -> None:
    items = await _gather([{"key": "a", "search_queries": ["Example topic"]}])
    assert [i["published_at"] for i in items] == [PUBLISHED_AT]


@pytest.mark.asyncio
async def test_facet_path_carries_the_search_snippet() -> None:
    items = await _gather([{"key": "a", "query_facets": [{"raw_query": "Example topic", "must_have_terms": []}]}])
    assert [i["snippet"] for i in items] == [SNIPPET]


@pytest.mark.asyncio
async def test_legacy_path_carries_the_search_snippet() -> None:
    items = await _gather([{"key": "a", "search_queries": ["Example topic"]}])
    assert [i["snippet"] for i in items] == [SNIPPET]
