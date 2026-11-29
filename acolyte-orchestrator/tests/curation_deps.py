"""Relevance-gate collaborators every graph built in a test needs."""

from __future__ import annotations

from typing import TYPE_CHECKING, Any, TypedDict, cast

from acolyte.config.settings import Settings
from tests.fake_article_content import FakeArticleContent
from tests.fake_relevance import FakeRelevanceScorer

if TYPE_CHECKING:
    from langgraph.graph.state import CompiledStateGraph

    from acolyte.usecase.graph.nodes.curator_node import CuratorNode


class CurationDeps(TypedDict):
    relevance_scorer: FakeRelevanceScorer
    article_content: FakeArticleContent
    settings: Settings


def curation_deps(
    scorer: FakeRelevanceScorer | None = None,
    *,
    min_relevant_evidence: int = 1,
    article_content: FakeArticleContent | None = None,
) -> CurationDeps:
    """Keyword arguments for build_report_graph: a scorer that rates everything relevant and an article source."""
    return {
        "relevance_scorer": scorer or FakeRelevanceScorer(),
        "article_content": article_content if article_content is not None else FakeArticleContent(),
        "settings": Settings(min_relevant_evidence=min_relevant_evidence),
    }


def curator_of(graph: CompiledStateGraph) -> CuratorNode:
    """The CuratorNode bound to the "curator" node (LangGraph keeps the callable on ``runnable.afunc``)."""
    runnable = cast("Any", graph.builder.nodes["curator"].runnable)
    return cast("CuratorNode", runnable.afunc)
