"""Evidence records which facet retrieved it, and HyDE is searched once rather than once per facet."""

from __future__ import annotations

from typing import Any, cast

import pytest

from acolyte.port.evidence_provider import ArticleHit
from acolyte.usecase.graph.nodes.gatherer_node import GathererNode
from acolyte.usecase.graph.state import ReportGenerationState
from tests.conftest import TEST_USER_ID
from tests.gatherer_deps import GATHERER_DEPS

HYDE_DOC = "English HyDE passage about the topic"


class _Evidence:
    """Each distinct query returns its own article, plus one article shared by every query."""

    def __init__(self) -> None:
        self.queries: list[str] = []

    async def search_articles(self, query: str, **_: object) -> list[ArticleHit]:
        self.queries.append(query)
        return [
            ArticleHit(article_id=f"only-{query[:12]}", title=f"only {query}", score=1.0, language="ja"),
            ArticleHit(article_id="shared", title="shared", score=0.5, language="ja"),
        ]

    async def search_recaps(self, query: str, limit: int = 10) -> list[Any]:
        return []


class _HyDE:
    async def generate_hypothetical_doc(self, topic: str, target_lang: str) -> str | None:
        return HYDE_DOC


def _outline() -> list[dict]:
    return [
        {
            "key": "market",
            "query_facets": [
                {"raw_query": "alpha query", "must_have_terms": ["alpha"]},
                {"raw_query": "beta query", "must_have_terms": ["beta"]},
            ],
        },
        {"key": "tech", "query_facets": [{"raw_query": "gamma query", "must_have_terms": ["gamma"]}]},
    ]


async def _gather(hyde: _HyDE | None) -> tuple[_Evidence, dict]:
    evidence = _Evidence()
    node = GathererNode(evidence, hyde_generator=hyde, **GATHERER_DEPS)
    state = cast(
        ReportGenerationState,
        {"user_id": TEST_USER_ID, "brief": {"topic": "イラン情勢"}, "outline": _outline()},
    )
    result = await node(state)
    return evidence, result


@pytest.mark.asyncio
async def test_the_hyde_passage_is_searched_once_for_the_whole_outline() -> None:
    evidence, _ = await _gather(_HyDE())

    assert sum(1 for query in evidence.queries if query == HYDE_DOC) == 1


@pytest.mark.asyncio
async def test_hyde_hits_join_every_faceted_section_in_a_lane_of_their_own() -> None:
    _, result = await _gather(_HyDE())

    hyde_only = next(item for item in result["evidence"] if item["title"] == f"only {HYDE_DOC}")
    assert sorted(hyde_only["section_keys"]) == ["market", "tech"]
    assert hyde_only["facet_ids"] == ["hyde"]


@pytest.mark.asyncio
async def test_each_item_lists_the_facets_that_found_it() -> None:
    _, result = await _gather(None)

    by_title = {item["title"]: item for item in result["evidence"]}
    assert by_title["shared"]["facet_ids"] == ["market#0", "market#1", "tech#0"]
    alpha = next(item for title, item in by_title.items() if title.startswith("only ") and "alpha" in title)
    assert alpha["facet_ids"] == ["market#0"]


@pytest.mark.asyncio
async def test_without_hyde_no_hyde_lane_exists() -> None:
    _, result = await _gather(None)

    assert not [item for item in result["evidence"] if "hyde" in item["facet_ids"]]
