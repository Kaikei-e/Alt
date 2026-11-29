"""Gatherer turns ``brief.time_range`` and the request wording into published_after /
published_before bounds on every search, and no longer writes the duration into the query."""

from __future__ import annotations

from datetime import UTC, datetime, timedelta
from typing import cast
from uuid import UUID

import pytest
from structlog.testing import capture_logs

from acolyte.domain.time_window import WindowRules
from acolyte.port.evidence_provider import ArticleHit, RecapHit
from acolyte.usecase.graph.nodes.gatherer_node import GathererNode
from acolyte.usecase.graph.state import ReportGenerationState
from tests.conftest import TEST_USER_ID
from tests.gatherer_deps import FIXED_NOW, GATHERER_DEPS, MIN_HOURS


class _RecordingEvidence:
    def __init__(self) -> None:
        self.calls: list[dict] = []

    async def search_articles(
        self,
        query: str,
        *,
        user_id: UUID,
        limit: int = 10,
        published_after: datetime | None = None,
        published_before: datetime | None = None,
    ) -> list[ArticleHit]:
        self.calls.append(
            {
                "query": query,
                "user_id": user_id,
                "limit": limit,
                "published_after": published_after,
                "published_before": published_before,
            }
        )
        return []

    async def search_recaps(self, query: str, *, limit: int = 10) -> list[RecapHit]:
        _ = (query, limit)
        return []


def _outline_with_facets() -> list[dict]:
    return [
        {
            "key": "analysis",
            "query_facets": [
                {"raw_query": "イラン情勢 軍事", "must_have_terms": ["イラン"]},
            ],
        }
    ]


def _state(brief: dict) -> ReportGenerationState:
    return cast(ReportGenerationState, {"user_id": TEST_USER_ID, "brief": brief, "outline": _outline_with_facets()})


@pytest.mark.asyncio
async def test_time_range_surfaces_as_published_after_from_the_injected_clock() -> None:
    evidence = _RecordingEvidence()
    node = GathererNode(evidence, **GATHERER_DEPS)

    await node(_state({"topic": "イラン情勢 2026", "time_range": "P7D", "report_type": "weekly_briefing"}))

    assert evidence.calls
    for call in evidence.calls:
        assert call["published_after"] == datetime(2026, 11, 23, 9, 30, tzinfo=UTC)
        assert call["published_before"] is None


@pytest.mark.asyncio
async def test_month_durations_are_honoured() -> None:
    evidence = _RecordingEvidence()
    node = GathererNode(evidence, **GATHERER_DEPS)

    await node(_state({"topic": "イラン情勢 2026", "time_range": "P1M"}))

    assert {call["published_after"] for call in evidence.calls} == {datetime(2026, 10, 30, 9, 30, tzinfo=UTC)}


@pytest.mark.asyncio
async def test_request_wording_with_a_reference_date_bounds_both_sides() -> None:
    evidence = _RecordingEvidence()
    node = GathererNode(evidence, **GATHERER_DEPS)
    topic = "Example Corp について、今日（2026年11月30日）を起点にして直近の動向を教えて"

    await node(_state({"topic": topic}))

    assert evidence.calls
    for call in evidence.calls:
        assert call["published_after"] == datetime(2026, 10, 31, tzinfo=UTC)
        assert call["published_before"] == datetime(2026, 12, 1, tzinfo=UTC)


@pytest.mark.asyncio
async def test_recent_without_a_number_uses_the_configured_default_span() -> None:
    evidence = _RecordingEvidence()
    node = GathererNode(
        evidence,
        clock=lambda: FIXED_NOW,
        window_rules=WindowRules(recent_days=10, utc_offset_hours=0, min_hours=MIN_HOURS),
    )

    await node(_state({"topic": "Example Corp の最近の動向"}))

    assert {call["published_after"] for call in evidence.calls} == {datetime(2026, 11, 20, 9, 30, tzinfo=UTC)}


@pytest.mark.asyncio
async def test_the_duration_string_is_not_part_of_the_query() -> None:
    evidence = _RecordingEvidence()
    node = GathererNode(evidence, **GATHERER_DEPS)
    outline = [
        {
            "key": "analysis",
            "query_facets": [
                {"raw_query": "イラン情勢 軍事", "must_have_terms": ["イラン"], "time_range": "P7D"},
            ],
        }
    ]
    state = cast(
        ReportGenerationState,
        {"user_id": TEST_USER_ID, "brief": {"topic": "イラン情勢", "time_range": "P7D"}, "outline": outline},
    )

    await node(state)

    assert evidence.calls
    assert not [call for call in evidence.calls if "P7D" in call["query"]]


@pytest.mark.asyncio
async def test_no_window_when_neither_time_range_nor_wording() -> None:
    evidence = _RecordingEvidence()
    node = GathererNode(evidence, **GATHERER_DEPS)

    with capture_logs() as logs:
        await node(_state({"topic": "AI semiconductor", "report_type": "market_analysis"}))

    assert evidence.calls
    for call in evidence.calls:
        assert call["published_after"] is None
        assert call["published_before"] is None
    assert not [entry for entry in logs if entry["event"] == "time_window_unresolved"]


@pytest.mark.asyncio
async def test_time_like_wording_that_is_not_understood_is_logged_and_searches_unbounded() -> None:
    evidence = _RecordingEvidence()
    node = GathererNode(evidence, **GATHERER_DEPS)

    with capture_logs() as logs:
        await node(_state({"topic": "Example Corp の前四半期の発表"}))

    assert [entry for entry in logs if entry["event"] == "time_window_unresolved"]
    assert all(call["published_after"] is None for call in evidence.calls)


@pytest.mark.asyncio
async def test_a_window_widened_to_the_minimum_is_logged_and_searched_with_the_wider_bound() -> None:
    evidence = _RecordingEvidence()
    node = GathererNode(evidence, **GATHERER_DEPS)

    with capture_logs() as logs:
        await node(_state({"topic": "Example Corp の今日の発表"}))

    assert [entry for entry in logs if entry["event"] == "time_window_widened"]
    assert all(call["published_after"] == FIXED_NOW - timedelta(hours=MIN_HOURS) for call in evidence.calls)


@pytest.mark.asyncio
async def test_a_window_that_needs_no_widening_logs_nothing() -> None:
    node = GathererNode(_RecordingEvidence(), **GATHERER_DEPS)

    with capture_logs() as logs:
        await node(_state({"topic": "Example Corp の過去7日"}))

    assert not [entry for entry in logs if entry["event"] == "time_window_widened"]


@pytest.mark.asyncio
async def test_an_unparseable_stored_time_range_fails_the_node() -> None:
    node = GathererNode(_RecordingEvidence(), **GATHERER_DEPS)

    with pytest.raises(ValueError, match="time_range"):
        await node(_state({"topic": "Example Corp", "time_range": "soon"}))


@pytest.mark.asyncio
async def test_the_weekly_default_applies_only_when_nothing_else_gives_a_span() -> None:
    evidence = _RecordingEvidence()
    node = GathererNode(evidence, **GATHERER_DEPS)

    await node(_state({"topic": "イラン情勢", "report_type": "weekly_briefing"}))
    assert {call["published_after"] for call in evidence.calls} == {datetime(2026, 11, 23, 9, 30, tzinfo=UTC)}

    evidence.calls.clear()
    await node(_state({"topic": "イラン情勢の過去3か月", "report_type": "weekly_briefing"}))
    assert {call["published_after"] for call in evidence.calls} == {datetime(2026, 8, 30, 9, 30, tzinfo=UTC)}


@pytest.mark.asyncio
async def test_a_reference_date_alone_bounds_only_the_upper_side() -> None:
    evidence = _RecordingEvidence()
    node = GathererNode(evidence, **GATHERER_DEPS)

    await node(_state({"topic": "2026年11月15日時点の Example Corp の状況"}))

    assert evidence.calls
    for call in evidence.calls:
        assert call["published_after"] is None
        assert call["published_before"] == datetime(2026, 11, 16, tzinfo=UTC)


class _CountingHyDE:
    def __init__(self) -> None:
        self.calls = 0

    async def generate_hypothetical_doc(self, topic: str, target_lang: str) -> str | None:
        self.calls += 1
        return "English passage"


@pytest.mark.asyncio
async def test_the_window_is_resolved_before_any_model_or_search_call() -> None:
    evidence = _RecordingEvidence()
    hyde = _CountingHyDE()
    node = GathererNode(evidence, hyde_generator=hyde, **GATHERER_DEPS)

    with pytest.raises(ValueError, match="time_range"):
        await node(_state({"topic": "イラン情勢について教えて", "time_range": "last week"}))

    assert hyde.calls == 0
    assert evidence.calls == []
