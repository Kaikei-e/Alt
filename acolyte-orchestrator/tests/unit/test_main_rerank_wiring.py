"""The relevance scorer is a required dependency of the production graph."""

from __future__ import annotations

import main as main_module
from acolyte.gateway.news_creator_rerank_gw import NewsCreatorRerankGateway
from tests.curation_deps import curator_of


def test_the_curator_scores_through_news_creator_with_the_configured_endpoint() -> None:
    graph = main_module._compile_graph()

    curator = curator_of(graph)
    assert isinstance(curator._scorer, NewsCreatorRerankGateway)
    assert curator._scorer is main_module._rerank_gw
    assert main_module._rerank_gw._endpoint == f"{main_module.settings.rerank_url}/v1/rerank"
    assert "relevance_guard" in graph.get_graph().nodes
