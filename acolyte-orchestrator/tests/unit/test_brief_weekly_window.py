"""A report type's default span is a default, not a stored caller choice: it applies only when the caller
and the request wording give none (see the gatherer window tests), so the brief keeps ``time_range`` unset."""

from __future__ import annotations

import pytest

from acolyte.domain.brief import ReportBrief, default_time_range


def test_weekly_briefing_has_a_seven_day_default_span() -> None:
    assert default_time_range("weekly_briefing") == "P7D"


@pytest.mark.parametrize("report_type", ["market_analysis", "market_analysis_japan", "trend_report", "custom", None])
def test_other_report_types_have_no_default_span(report_type: str | None) -> None:
    assert default_time_range(report_type) is None


def test_the_default_is_not_stored_as_the_callers_time_range() -> None:
    brief = ReportBrief.from_scope({"topic": "イラン情勢"}, "weekly_briefing")
    assert brief.time_range is None
    assert "time_range" not in brief.to_scope()


def test_weekly_briefing_respects_caller_time_range() -> None:
    brief = ReportBrief.from_scope({"topic": "イラン情勢", "time_range": "P14D"}, "weekly_briefing")
    assert brief.time_range == "P14D"


def test_empty_time_range_is_treated_as_missing() -> None:
    brief = ReportBrief.from_scope({"topic": "イラン情勢", "time_range": ""}, "weekly_briefing")
    assert brief.time_range is None
