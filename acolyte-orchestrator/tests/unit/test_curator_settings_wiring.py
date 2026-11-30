"""build_report_graph must hand the curator its scorer and the pipeline settings."""

from __future__ import annotations

from unittest.mock import MagicMock

from acolyte.config.settings import Settings
from acolyte.usecase.graph.report_graph import build_report_graph
from tests.curation_deps import curator_of
from tests.fake_article_content import FakeArticleContent
from tests.fake_relevance import FakeRelevanceScorer


def test_curator_receives_the_wired_collaborators_and_settings() -> None:
    scorer = FakeRelevanceScorer()
    settings = Settings(language_quota_en=0.4)

    graph = build_report_graph(
        MagicMock(),
        MagicMock(),
        MagicMock(),
        relevance_scorer=scorer,
        article_content=FakeArticleContent(),
        settings=settings,
    )

    curator = curator_of(graph)
    assert curator._scorer is scorer
    assert curator._settings is settings
    assert curator._language_quota("analysis", "weekly_briefing") == {"en": 0.4}


def test_without_explicit_settings_the_curator_still_gets_the_defaults() -> None:
    graph = build_report_graph(
        MagicMock(),
        MagicMock(),
        MagicMock(),
        relevance_scorer=FakeRelevanceScorer(),
        article_content=FakeArticleContent(),
    )

    assert curator_of(graph)._settings == Settings()
