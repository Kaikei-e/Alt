"""Deterministic time window: request wording and ISO 8601 durations to explicit bounds."""

from __future__ import annotations

from collections.abc import Callable
from datetime import UTC, datetime, timedelta, timezone

import pytest

from acolyte.domain.time_window import (
    InvalidTimeRangeError,
    TimeWindow,
    TimeWindowResolution,
    WindowRules,
    parse_iso_duration,
    resolve_time_window,
)

NOW = datetime(2026, 11, 30, 9, 30, tzinfo=UTC)  # a Monday
WEDNESDAY = datetime(2026, 12, 2, 9, 30, tzinfo=UTC)
DEFAULT_RECENT_DAYS = 30
JST_OFFSET_HOURS = 9
MIN_HOURS = 24
MONTH_MIN_DAYS = 7
YEAR_MIN_DAYS = 30


def _rules(*, offset: int = 0, min_hours: int = MIN_HOURS) -> WindowRules:
    return WindowRules(
        recent_days=DEFAULT_RECENT_DAYS,
        utc_offset_hours=offset,
        min_hours=min_hours,
        month_min_days=MONTH_MIN_DAYS,
        year_min_days=YEAR_MIN_DAYS,
    )


def _resolution(
    text: str,
    *,
    time_range: str | None = None,
    now: datetime = NOW,
    offset: int = 0,
    default_time_range: str | None = None,
) -> TimeWindowResolution:
    return resolve_time_window(
        time_range=time_range,
        default_time_range=default_time_range,
        request_text=text,
        now=now,
        rules=_rules(offset=offset),
    )


def _resolve(
    text: str,
    *,
    time_range: str | None = None,
    now: datetime = NOW,
    offset: int = 0,
    default_time_range: str | None = None,
) -> TimeWindow | None:
    return _resolution(
        text, time_range=time_range, now=now, offset=offset, default_time_range=default_time_range
    ).window


def _day(year: int, month: int, day: int, hour: int = 0) -> datetime:
    return datetime(year, month, day, hour, tzinfo=UTC)


@pytest.mark.parametrize(
    ("text", "after"),
    [
        ("Example Corp について過去7日の動向を教えて", NOW.replace(day=23)),
        ("Example Corp について直近2週間の動向を教えて", NOW.replace(day=16)),
        ("Example Corp について最近3か月の動向を教えて", NOW.replace(month=8)),
        ("Example Corp について過去3ヶ月の動向を教えて", NOW.replace(month=8)),
        ("Example Corp について過去3カ月の動向を教えて", NOW.replace(month=8)),
        ("Example Corp についてここ1年の動向を教えて", NOW.replace(year=2025)),
        ("Example Corp についてこの2年の動向を教えて", NOW.replace(year=2024)),
        ("Example Corp について過去半年の動向を教えて", NOW.replace(month=5)),
        ("Example Corp について直近の動向を教えて", NOW.replace(month=10, day=31)),
        ("Example Corp について最近の動向を教えて", NOW.replace(month=10, day=31)),
        ("Example Corp についてここ最近の動向を教えて", NOW.replace(month=10, day=31)),
        ("Tell me about Example Corp over the past 7 days", NOW.replace(day=23)),
        ("Tell me about Example Corp over the last 2 weeks", NOW.replace(day=16)),
        ("Tell me about Example Corp in the last 3 months", NOW.replace(month=8)),
        ("Tell me about Example Corp in the past three days", NOW.replace(day=27)),
        ("Tell me about Example Corp in the last twelve months", NOW.replace(year=2025)),
        ("Tell me about Example Corp in the past year", NOW.replace(year=2025)),
        ("Tell me about recent developments at Example Corp", NOW.replace(month=10, day=31)),
        ("Tell me about the latest news on Example Corp", NOW.replace(month=10, day=31)),
    ],
)
def test_span_phrasing_resolves_relative_to_the_run_clock(text: str, after: datetime) -> None:
    assert _resolve(text) == TimeWindow(after=after, before=None)


@pytest.mark.parametrize(
    "text",
    [
        "Example Corp について7日間の動向を教えて",
        "Example Corp の2日間のストライキ",
        "2020年から5年間の Example Corp の業績",
        "Example Corp の2026年11月30日の発表について",
    ],
)
def test_a_counted_period_without_a_recency_cue_is_not_a_window(text: str) -> None:
    assert _resolve(text) is None


@pytest.mark.parametrize(
    ("text", "now", "after", "before"),
    [
        ("Example Corp の今日の発表", WEDNESDAY, _day(2026, 12, 1, 9) + timedelta(minutes=30), None),
        ("What did Example Corp announce today", WEDNESDAY, None, None),
        ("Example Corp の昨日の発表", WEDNESDAY, _day(2026, 12, 1), _day(2026, 12, 2)),
        ("What did Example Corp announce yesterday", WEDNESDAY, _day(2026, 12, 1), _day(2026, 12, 2)),
        ("Example Corp の今週の動き", WEDNESDAY, _day(2026, 11, 25, 9) + timedelta(minutes=30), None),
        ("Example Corp news this week", WEDNESDAY, _day(2026, 11, 25, 9) + timedelta(minutes=30), None),
        ("Example Corp の先週の動き", WEDNESDAY, _day(2026, 11, 23), _day(2026, 11, 30)),
        ("Example Corp news last week", WEDNESDAY, _day(2026, 11, 23), _day(2026, 11, 30)),
        ("Example Corp の今月の動き", WEDNESDAY, _day(2026, 11, 25, 9) + timedelta(minutes=30), None),
        ("Example Corp の先月の動き", WEDNESDAY, _day(2026, 11, 1), _day(2026, 12, 1)),
        ("Example Corp news this month", WEDNESDAY, _day(2026, 11, 25, 9) + timedelta(minutes=30), None),
        ("Example Corp news last month", WEDNESDAY, _day(2026, 11, 1), _day(2026, 12, 1)),
        ("Example Corp の今年の動き", WEDNESDAY, _day(2026, 1, 1), None),
        ("Example Corp の昨年の動き", WEDNESDAY, _day(2025, 1, 1), _day(2026, 1, 1)),
        ("Example Corp の去年の発表", WEDNESDAY, _day(2025, 1, 1), _day(2026, 1, 1)),
        ("Example Corp news last year", WEDNESDAY, _day(2025, 1, 1), _day(2026, 1, 1)),
        ("Example Corp news this year", WEDNESDAY, _day(2026, 1, 1), None),
        ("Example Corp news last January", NOW, None, None),
    ],
)
def test_calendar_words_resolve_to_calendar_periods(
    text: str, now: datetime, after: datetime | None, before: datetime | None
) -> None:
    window = _resolve(text, now=now)
    if after is None:
        assert window is None
    else:
        assert window == TimeWindow(after=after, before=before)


def test_a_counted_span_wins_over_a_calendar_word() -> None:
    window = _resolve("Example Corp の今週を含む過去2週間", now=WEDNESDAY)
    assert window == TimeWindow(after=datetime(2026, 11, 18, 9, 30, tzinfo=UTC), before=None)


def test_reference_date_in_text_anchors_the_span_and_bounds_the_window() -> None:
    window = _resolve(
        "Example Corp について、今日（2026年11月30日）を起点にして直近の動向を教えて", now=_day(2027, 1, 5)
    )
    assert window == TimeWindow(after=_day(2026, 10, 31), before=_day(2026, 12, 1))


def test_the_reference_date_word_today_is_not_itself_a_window() -> None:
    window = _resolve("今日（2026年11月30日）を起点に過去7日の Example Corp", now=_day(2027, 1, 5))
    assert window == TimeWindow(after=_day(2026, 11, 23), before=_day(2026, 12, 1))


def test_as_of_phrasing_is_a_reference_date() -> None:
    window = _resolve("2026年3月31日時点で過去2週間の Example Corp の動向", now=_day(2027, 1, 5))
    assert window == TimeWindow(after=_day(2026, 3, 17), before=_day(2026, 4, 1))


def test_a_reference_date_without_a_span_still_sets_the_upper_bound() -> None:
    resolution = _resolution("2026年11月15日時点の Example Corp の状況", now=_day(2027, 1, 5))
    assert resolution == TimeWindowResolution(
        window=TimeWindow(after=None, before=_day(2026, 11, 16)), unresolved_wording=False
    )


def test_calendar_words_are_taken_relative_to_the_reference_date() -> None:
    window = _resolve("2026年3月15日時点の先月の Example Corp", now=_day(2027, 1, 5))
    assert window == TimeWindow(after=_day(2026, 2, 1), before=_day(2026, 3, 1))


@pytest.mark.parametrize(
    ("reference", "span", "after"),
    [
        (_day(2026, 3, 31), "過去1か月", _day(2026, 2, 28)),
        (_day(2026, 3, 30), "過去1か月", _day(2026, 2, 28)),
        (_day(2026, 5, 31), "過去3か月", _day(2026, 2, 28)),
        (_day(2028, 3, 31), "過去1か月", _day(2028, 2, 29)),
        (_day(2028, 2, 29), "過去1年", _day(2027, 2, 28)),
        (_day(2026, 1, 31), "過去1か月", _day(2025, 12, 31)),
    ],
)
def test_month_arithmetic_clamps_to_the_last_day_of_a_shorter_month(
    reference: datetime, span: str, after: datetime
) -> None:
    text = f"今日（{reference.year}年{reference.month}月{reference.day}日）を起点に{span}の Example Corp の動向"
    window = _resolve(text)
    assert window is not None
    assert window.after == after


def test_day_boundaries_use_the_configured_offset() -> None:
    late_evening_utc = datetime(2026, 11, 30, 20, 0, tzinfo=UTC)  # 05:00 on 1 December in JST
    assert _resolve("Example Corp の昨日の発表", now=late_evening_utc, offset=JST_OFFSET_HOURS) == TimeWindow(
        after=_day(2026, 11, 29, 15), before=_day(2026, 11, 30, 15)
    )
    reference_only = _resolve("2026年3月31日時点の Example Corp", now=late_evening_utc, offset=JST_OFFSET_HOURS)
    assert reference_only == TimeWindow(after=None, before=_day(2026, 3, 31, 15))
    assert reference_only is not None
    assert reference_only.before is not None
    assert reference_only.before.utcoffset() == timedelta(hours=JST_OFFSET_HOURS)
    assert reference_only.before.tzinfo == timezone(timedelta(hours=JST_OFFSET_HOURS))


def test_explicit_time_range_wins_over_the_text() -> None:
    window = _resolve("Example Corp について過去7日の動向を教えて", time_range="P1M")
    assert window == TimeWindow(after=NOW.replace(month=10, day=30), before=None)


def test_time_range_alone_applies_without_any_wording() -> None:
    assert _resolve("Example Corp", time_range="P7D") == TimeWindow(after=NOW.replace(day=23), before=None)


def test_a_report_type_default_applies_only_when_nothing_else_gives_a_span() -> None:
    assert _resolve("Example Corp", default_time_range="P7D") == TimeWindow(after=NOW.replace(day=23), before=None)
    assert _resolve("Example Corp の過去3か月", default_time_range="P7D") == TimeWindow(
        after=NOW.replace(month=8), before=None
    )
    assert _resolve("Example Corp", time_range="P1M", default_time_range="P7D") == TimeWindow(
        after=NOW.replace(month=10, day=30), before=None
    )


def test_text_without_time_wording_is_not_flagged() -> None:
    resolution = _resolution("Example Corp の事業内容")
    assert resolution == TimeWindowResolution(window=None, unresolved_wording=False)


@pytest.mark.parametrize(
    "text",
    [
        "What did Example Corp do last quarter",
        "Example Corp のここ数日の動き",
        "Example Corp の数か月の動き",
        "Example Corp over the past few days",
        "Example Corp news from several weeks ago",
    ],
)
def test_time_like_or_vague_wording_that_is_not_understood_is_flagged(text: str) -> None:
    assert _resolution(text) == TimeWindowResolution(window=None, unresolved_wording=True)


def test_vague_wording_beats_the_recent_default() -> None:
    assert _resolution("Example Corp の直近数日の動き") == TimeWindowResolution(window=None, unresolved_wording=True)


def test_vague_wording_with_a_report_type_default_uses_the_default_and_is_flagged() -> None:
    resolution = _resolution("Example Corp のここ数か月の動き", default_time_range="P7D")
    assert resolution.window == TimeWindow(after=NOW.replace(day=23), before=None)
    assert resolution.unresolved_wording


def test_a_resolved_window_is_not_flagged() -> None:
    assert not _resolution("Example Corp の過去7日").unresolved_wording


def test_an_explicit_time_range_is_not_flagged_even_when_the_text_has_other_time_words() -> None:
    assert not _resolution("Example Corp の去年の発表", time_range="P7D").unresolved_wording


@pytest.mark.parametrize(
    ("value", "expected"),
    [
        ("P7D", (0, 0, 7, 0)),
        ("P2W", (0, 0, 14, 0)),
        ("P1M", (0, 1, 0, 0)),
        ("P1Y", (1, 0, 0, 0)),
        ("P100Y", (100, 0, 0, 0)),
        ("P1Y2M3D", (1, 2, 3, 0)),
        ("P1W3D", (0, 0, 10, 0)),
        ("PT36H", (0, 0, 0, 36 * 3600)),
        ("P1DT12H", (0, 0, 1, 12 * 3600)),
    ],
)
def test_iso_duration_components(value: str, expected: tuple[int, int, int, int]) -> None:
    duration = parse_iso_duration(value)
    assert (duration.years, duration.months, duration.days, duration.seconds) == expected


@pytest.mark.parametrize(
    "value",
    ["", "7D", "P", "PT", "P0D", "P1.5D", "last week", "P1D2H", "p7d", "P-1D", "P9999Y", "P2026Y", "P101Y"],
)
def test_unparseable_or_unbounded_duration_is_an_error(value: str) -> None:
    with pytest.raises(InvalidTimeRangeError):
        parse_iso_duration(value)


def test_resolve_raises_on_an_unparseable_time_range() -> None:
    with pytest.raises(InvalidTimeRangeError):
        _resolve("Example Corp", time_range="soon")


@pytest.mark.parametrize(
    "text",
    [
        "今日を起点に直近の半導体動向",
        "今日時点の最新動向",
        "本日時点での最近の動向",
        "本日現在の最新の動向",
        "今日　を起点に直近の半導体動向",
    ],
)
def test_today_as_a_starting_point_is_the_clock_and_the_recency_word_sets_the_span(text: str) -> None:
    assert _resolve(text) == TimeWindow(after=NOW.replace(month=10, day=31), before=None)


def test_today_as_a_starting_point_with_a_counted_span_uses_the_span() -> None:
    assert _resolve("今日時点で過去2週間の半導体動向") == TimeWindow(after=NOW.replace(day=16), before=None)


def test_today_as_a_starting_point_without_a_span_is_no_window() -> None:
    assert _resolution("今日時点の半導体動向") == TimeWindowResolution(window=None, unresolved_wording=False)


def test_bare_today_keeps_meaning_the_day() -> None:
    resolution = resolve_time_window(
        time_range=None,
        default_time_range=None,
        request_text="今日のニュース",
        now=_day(2026, 12, 2, 20),
        rules=_rules(min_hours=1),
    )
    assert resolution.window == TimeWindow(after=_day(2026, 12, 2), before=None)


@pytest.mark.parametrize(
    ("text", "after"),
    [
        ("Example Corp news in the last month", NOW.replace(month=10, day=30)),
        ("Example Corp news over the last week", NOW.replace(day=23)),
        ("Example Corp news during the past year", NOW.replace(year=2025)),
        ("Example Corp news within the last day", NOW.replace(day=29)),
        ("Example Corp news in the last 3 months", NOW.replace(month=8)),
        ("Example Corp news over the last two weeks", NOW.replace(day=16)),
        ("Example Corp news from the last 5 days", NOW.replace(day=25)),
    ],
)
def test_the_last_period_with_a_preposition_or_a_count_is_a_trailing_span(text: str, after: datetime) -> None:
    assert _resolve(text) == TimeWindow(after=after, before=None)


@pytest.mark.parametrize(
    ("text", "after", "before"),
    [
        ("Example Corp news last month", _day(2026, 10, 1), _day(2026, 11, 1)),
        ("Example Corp's last week's results", _day(2026, 11, 23), _day(2026, 11, 30)),
        ("Example Corp news last year", _day(2025, 1, 1), _day(2026, 1, 1)),
    ],
)
def test_the_bare_last_period_stays_a_calendar_period(text: str, after: datetime, before: datetime) -> None:
    assert _resolve(text) == TimeWindow(after=after, before=before)


@pytest.mark.parametrize(
    "text",
    [
        "Example Corp 直近 3か月の動向",
        "Example Corp 過去 3か月の動向",
        "Example Corp 過去　3か月の動向",
        "Example Corp 過去 3 か月の動向",
    ],
)
def test_a_space_between_the_cue_and_the_number_does_not_break_a_span(text: str) -> None:
    assert _resolve(text) == TimeWindow(after=NOW.replace(month=8), before=None)


def test_a_space_after_the_cue_of_half_a_year_is_allowed() -> None:
    assert _resolve("過去 半年の Example Corp") == TimeWindow(after=NOW.replace(month=5), before=None)


def test_a_window_shorter_than_the_minimum_is_widened_and_reported() -> None:
    just_after_midnight = datetime(2026, 12, 2, 0, 30, tzinfo=UTC)
    resolution = _resolution("Example Corp の今日の発表", now=just_after_midnight)
    assert resolution.window == TimeWindow(after=datetime(2026, 12, 1, 0, 30, tzinfo=UTC), before=None)
    assert resolution.widened


def test_a_window_at_least_as_long_as_the_minimum_is_untouched() -> None:
    resolution = _resolution("Example Corp の昨日の動き", now=WEDNESDAY)
    assert resolution.window == TimeWindow(after=_day(2026, 12, 1), before=_day(2026, 12, 2))
    assert not resolution.widened


def test_a_closed_window_is_measured_between_its_own_bounds() -> None:
    short = resolve_time_window(
        time_range=None,
        default_time_range=None,
        request_text="Example Corp の昨日の発表",
        now=WEDNESDAY,
        rules=_rules(min_hours=48),
    )
    assert short.window == TimeWindow(after=_day(2026, 11, 30), before=_day(2026, 12, 2))
    assert short.widened


def test_an_explicit_time_range_is_never_widened() -> None:
    resolution = _resolution("Example Corp", time_range="PT6H")
    assert resolution.window == TimeWindow(after=datetime(2026, 11, 30, 3, 30, tzinfo=UTC), before=None)
    assert not resolution.widened


@pytest.mark.parametrize(
    "text",
    [
        "今日（0001年1月1日）を起点に直近の Example Corp",
        "今日（9999年12月31日）の Example Corp",
        "9999年12月31日時点の Example Corp",
    ],
)
def test_a_reference_year_that_cannot_be_computed_is_no_anchor_and_is_flagged(text: str) -> None:
    resolution = _resolution(text, offset=JST_OFFSET_HOURS)
    assert resolution.unresolved_wording
    window = resolution.window
    assert window is None or window.before is None


def test_an_impossible_reference_date_is_flagged() -> None:
    assert _resolution("2026年2月30日時点の Example Corp").unresolved_wording


CLOCK_MONDAY_MORNING = datetime(2026, 12, 7, 8, 0, tzinfo=UTC)
CLOCK_FIRST_OF_MONTH = datetime(2026, 12, 1, 0, 30, tzinfo=UTC)
CLOCK_NEW_YEAR = datetime(2027, 1, 1, 1, 0, tzinfo=UTC)
CLOCK_FEBRUARY = datetime(2027, 2, 15, 12, 0, tzinfo=UTC)
CLOCK_EARLY_APRIL = datetime(2026, 4, 10, 12, 0, tzinfo=UTC)
CLOCK_END_OF_MARCH = datetime(2026, 3, 31, 12, 0, tzinfo=UTC)
ALL_CLOCKS = [NOW, CLOCK_MONDAY_MORNING, CLOCK_FIRST_OF_MONTH, CLOCK_NEW_YEAR, CLOCK_FEBRUARY]


@pytest.mark.parametrize("now", ALL_CLOCKS)
@pytest.mark.parametrize(
    "text",
    [
        "Example Corp の今日の発表",
        "Example Corp の本日の発表",
        "Example Corp today's announcements",
        "Example Corp today’s announcements",
    ],
)
def test_today_is_a_day_window_only_in_the_attributive_form(text: str, now: datetime) -> None:
    resolution = _resolution(text, now=now)
    assert resolution == TimeWindowResolution(
        window=TimeWindow(after=now - timedelta(hours=MIN_HOURS), before=None), unresolved_wording=False, widened=True
    )


@pytest.mark.parametrize("now", ALL_CLOCKS)
@pytest.mark.parametrize(
    "text",
    [
        "今日的なエネルギー政策の課題",
        "今日では当たり前になった電子決済の普及",
        "Example Corp は今日も議論が続く",
        "本日は晴天なり Example Corp",
        "AI policy today",
        "What did Example Corp announce today",
    ],
)
def test_other_uses_of_today_are_no_window_and_not_flagged(text: str, now: datetime) -> None:
    assert _resolution(text, now=now) == TimeWindowResolution(window=None, unresolved_wording=False)


@pytest.mark.parametrize(
    ("text", "now", "after"),
    [
        ("昨日から続く通信障害", NOW, _day(2026, 11, 29)),
        ("昨日から続く通信障害", CLOCK_MONDAY_MORNING, _day(2026, 12, 6)),
        ("昨日から続く通信障害", CLOCK_FIRST_OF_MONTH, _day(2026, 11, 30)),
        ("昨日から続く通信障害", CLOCK_NEW_YEAR, _day(2026, 12, 31)),
        ("昨日から続く通信障害", CLOCK_FEBRUARY, _day(2027, 2, 14)),
        ("昨日以降の通信障害", NOW, _day(2026, 11, 29)),
        ("昨年以降の利上げの影響", NOW, _day(2025, 1, 1)),
        ("昨年から続く円安", CLOCK_NEW_YEAR, _day(2026, 1, 1)),
        ("去年以来の円高", NOW, _day(2025, 1, 1)),
        ("先月から始まった新制度", NOW, _day(2026, 10, 1)),
        ("先月から始まった新制度", CLOCK_NEW_YEAR, _day(2026, 12, 1)),
        ("先月より始まった新制度", CLOCK_FIRST_OF_MONTH, _day(2026, 11, 1)),
        ("先週以降の停戦交渉", NOW, _day(2026, 11, 23)),
        ("先週以降の停戦交渉", CLOCK_FEBRUARY, _day(2027, 2, 8)),
        ("Example Corp news since yesterday", NOW, _day(2026, 11, 29)),
        ("Example Corp news since last week", NOW, _day(2026, 11, 23)),
        ("Example Corp news since last month", CLOCK_NEW_YEAR, _day(2026, 12, 1)),
        ("Example Corp news since last year", NOW, _day(2025, 1, 1)),
        ("Example Corp news  since  last   year", NOW, _day(2025, 1, 1)),
    ],
)
def test_a_calendar_word_followed_by_since_wording_opens_the_window_without_an_upper_bound(
    text: str, now: datetime, after: datetime
) -> None:
    assert _resolution(text, now=now) == TimeWindowResolution(
        window=TimeWindow(after=after, before=None), unresolved_wording=False
    )


def test_a_since_window_keeps_the_upper_bound_of_a_written_reference_date() -> None:
    window = _resolve("2026年11月30日時点で昨日から続く通信障害", now=_day(2027, 1, 5))
    assert window == TimeWindow(after=_day(2026, 11, 29), before=_day(2026, 12, 1))


@pytest.mark.parametrize(
    ("text", "now", "after"),
    [
        ("今週の半導体ニュース", NOW, datetime(2026, 11, 23, 9, 30, tzinfo=UTC)),
        ("今週の半導体ニュース", CLOCK_MONDAY_MORNING, datetime(2026, 11, 30, 8, 0, tzinfo=UTC)),
        ("今週の半導体ニュース", CLOCK_FIRST_OF_MONTH, datetime(2026, 11, 24, 0, 30, tzinfo=UTC)),
        ("今週の半導体ニュース", CLOCK_NEW_YEAR, datetime(2026, 12, 25, 1, 0, tzinfo=UTC)),
        ("今週の半導体ニュース", CLOCK_FEBRUARY, datetime(2027, 2, 8, 12, 0, tzinfo=UTC)),
        ("Example Corp news this week", CLOCK_MONDAY_MORNING, datetime(2026, 11, 30, 8, 0, tzinfo=UTC)),
        ("Example Corp news this  week", NOW, datetime(2026, 11, 23, 9, 30, tzinfo=UTC)),
        ("今月の物価動向", NOW, _day(2026, 11, 1)),
        ("今月の物価動向", CLOCK_MONDAY_MORNING, datetime(2026, 11, 30, 8, 0, tzinfo=UTC)),
        ("今月の物価動向", CLOCK_FIRST_OF_MONTH, datetime(2026, 11, 24, 0, 30, tzinfo=UTC)),
        ("今月の物価動向", CLOCK_NEW_YEAR, datetime(2026, 12, 25, 1, 0, tzinfo=UTC)),
        ("今月の物価動向", CLOCK_FEBRUARY, _day(2027, 2, 1)),
        ("Example Corp prices this month", CLOCK_FIRST_OF_MONTH, datetime(2026, 11, 24, 0, 30, tzinfo=UTC)),
        ("今年の決算動向", NOW, _day(2026, 1, 1)),
        ("今年の決算動向", CLOCK_MONDAY_MORNING, _day(2026, 1, 1)),
        ("今年の決算動向", CLOCK_FIRST_OF_MONTH, _day(2026, 1, 1)),
        ("今年の決算動向", CLOCK_NEW_YEAR, datetime(2026, 12, 2, 1, 0, tzinfo=UTC)),
        ("今年の決算動向", CLOCK_FEBRUARY, _day(2027, 1, 1)),
        ("Example Corp results this year", CLOCK_NEW_YEAR, datetime(2026, 12, 2, 1, 0, tzinfo=UTC)),
        ("今年度の予算", NOW, _day(2026, 4, 1)),
        ("本年度の予算", CLOCK_MONDAY_MORNING, _day(2026, 4, 1)),
        ("今年度の予算", CLOCK_FIRST_OF_MONTH, _day(2026, 4, 1)),
        ("今年度の予算", CLOCK_NEW_YEAR, _day(2026, 4, 1)),
        ("今年度の予算", CLOCK_FEBRUARY, _day(2026, 4, 1)),
        ("今年度の予算", CLOCK_EARLY_APRIL, datetime(2026, 3, 11, 12, 0, tzinfo=UTC)),
        ("今年度の予算", CLOCK_END_OF_MARCH, _day(2025, 4, 1)),
    ],
)
def test_current_period_words_do_not_collapse_just_after_the_period_starts(
    text: str, now: datetime, after: datetime
) -> None:
    assert _resolve(text, now=now) == TimeWindow(after=after, before=None)


@pytest.mark.parametrize(
    ("text", "now", "after", "before"),
    [
        ("昨年度の予算", NOW, _day(2025, 4, 1), _day(2026, 4, 1)),
        ("前年度の予算", CLOCK_NEW_YEAR, _day(2025, 4, 1), _day(2026, 4, 1)),
        ("前年度の予算", CLOCK_FEBRUARY, _day(2025, 4, 1), _day(2026, 4, 1)),
        ("昨年度の予算", CLOCK_END_OF_MARCH, _day(2024, 4, 1), _day(2025, 4, 1)),
        ("昨年度の予算", CLOCK_EARLY_APRIL, _day(2025, 4, 1), _day(2026, 4, 1)),
    ],
)
def test_last_fiscal_year_is_the_closed_year_before_the_current_one(
    text: str, now: datetime, after: datetime, before: datetime
) -> None:
    assert _resolve(text, now=now) == TimeWindow(after=after, before=before)


def test_a_current_period_floor_is_measured_from_the_reference_date() -> None:
    window = _resolve("2026年12月2日時点の今月の物価", now=_day(2027, 1, 5))
    assert window == TimeWindow(after=_day(2026, 11, 25), before=_day(2026, 12, 3))


@pytest.mark.parametrize("now", ALL_CLOCKS)
@pytest.mark.parametrize(
    ("text", "span"),
    [
        ("過去一週間のニュース", timedelta(days=7)),
        ("直近二週間のニュース", timedelta(days=14)),
        ("過去十日のニュース", timedelta(days=10)),
        ("過去十一日のニュース", timedelta(days=11)),
        ("過去二十日のニュース", timedelta(days=20)),
        ("過去二十三日のニュース", timedelta(days=23)),
        ("過去九十九日のニュース", timedelta(days=99)),
        ("過去二十四時間のニュース", timedelta(hours=24)),
        ("過去24時間のニュース", timedelta(hours=24)),
        ("Example Corp news past 48 hours", timedelta(hours=48)),
        ("Example Corp news in the last 72 hours", timedelta(hours=72)),
        ("Example Corp news past three hours", timedelta(hours=24)),
        ("過去3時間のニュース", timedelta(hours=24)),
        ("Example Corp news in the past hour", timedelta(hours=24)),
        ("今日までの1週間のニュース", timedelta(days=7)),
        ("本日までの2週間のニュース", timedelta(days=14)),
        ("今日までの三日間のニュース", timedelta(days=3)),
    ],
)
def test_kanji_counts_hours_and_an_anchor_followed_by_a_span_resolve(text: str, span: timedelta, now: datetime) -> None:
    assert _resolve(text, now=now) == TimeWindow(after=now - span, before=None)


@pytest.mark.parametrize(
    ("text", "after"),
    [
        ("ここ一年の動向", NOW.replace(year=2025)),
        ("この一年の動向", NOW.replace(year=2025)),
        ("過去二か月の動向", NOW.replace(month=9)),
        ("過去三ヶ月の動向", NOW.replace(month=8)),
        ("過去十二か月の動向", NOW.replace(year=2025)),
        ("直近一年間の動向", NOW.replace(year=2025)),
    ],
)
def test_kanji_counts_of_months_and_years_resolve(text: str, after: datetime) -> None:
    assert _resolve(text) == TimeWindow(after=after, before=None)


@pytest.mark.parametrize(
    ("text", "after", "before"),
    [
        ("2026年11月15日までの3か月の動向", _day(2026, 8, 15), _day(2026, 11, 16)),
        ("2026年11月15日までの三か月の動向", _day(2026, 8, 15), _day(2026, 11, 16)),
        ("2026年11月15日までの1週間の動向", _day(2026, 11, 8), _day(2026, 11, 16)),
        ("今日（2026年11月15日）までの1週間の動向", _day(2026, 11, 8), _day(2026, 11, 16)),
    ],
)
def test_a_written_date_followed_by_a_span_closes_the_window_at_that_day(
    text: str, after: datetime, before: datetime
) -> None:
    assert _resolve(text, now=_day(2027, 1, 5)) == TimeWindow(after=after, before=before)


def test_a_span_that_does_not_follow_an_anchor_is_not_a_window() -> None:
    assert _resolve("2020年までの5年間の Example Corp の業績") is None


def test_a_span_shorter_than_the_minimum_is_widened_by_exactly_the_missing_hours() -> None:
    resolution = resolve_time_window(
        time_range=None,
        default_time_range=None,
        request_text="過去1日のニュース",
        now=NOW,
        rules=_rules(min_hours=25),
    )
    assert resolution.window == TimeWindow(after=NOW - timedelta(hours=25), before=None)
    assert resolution.widened
    exact = _resolution("過去1日のニュース")
    assert exact.window == TimeWindow(after=NOW - timedelta(hours=24), before=None)
    assert not exact.widened


@pytest.mark.parametrize(
    "text",
    [
        "Example Corp の過去30分間の動き",
        "Example Corp のここ1.5年の動き",
        "Example Corp の過去百日の動き",
        "Example Corp の過去2四半期の動き",
        "Example Corp 過去半月の動き",
    ],
)
def test_a_recency_cue_before_an_unresolvable_time_word_is_flagged(text: str) -> None:
    assert _resolution(text) == TimeWindowResolution(window=None, unresolved_wording=True)


def test_a_recent_word_with_an_unresolvable_count_is_no_window_and_is_flagged() -> None:
    assert _resolution("Example Corp の直近3四半期の動き") == TimeWindowResolution(window=None, unresolved_wording=True)


@pytest.mark.parametrize("text", ["Example Corp の過去最高益", "Example Corp のこの件について", "ここは Example Corp"])
def test_a_cue_word_without_a_time_word_is_not_flagged(text: str) -> None:
    assert _resolution(text) == TimeWindowResolution(window=None, unresolved_wording=False)


def test_several_spans_give_the_union_of_their_windows() -> None:
    assert _resolve("過去2週間と過去3か月の Example Corp") == TimeWindow(
        after=NOW.replace(month=8, day=30), before=None
    )
    assert _resolve("in the past 3 months and the past 2 weeks") == TimeWindow(
        after=NOW.replace(month=8, day=30), before=None
    )


def test_a_bare_previous_period_is_a_trailing_span() -> None:
    assert _resolve("Example Corp news previous week") == TimeWindow(after=NOW.replace(day=23), before=None)


def test_a_recency_cue_directly_after_a_digit_is_not_a_span() -> None:
    assert _resolution("Example Corp 2この3日間") == TimeWindowResolution(window=None, unresolved_wording=True)


def test_a_now_anchor_word_is_removed_before_the_calendar_words_are_read() -> None:
    assert _resolve("今日まで直近の半導体動向") == TimeWindow(after=NOW.replace(month=10, day=31), before=None)


@pytest.mark.parametrize("value", ["P100Y1D", "P101Y"])
def test_a_duration_just_over_a_century_of_leap_years_is_an_error(value: str) -> None:
    with pytest.raises(InvalidTimeRangeError):
        parse_iso_duration(value)


TODAY_NEWS_NOUNS_JA = [
    "ニュース", "報道", "発表", "動き", "動向", "出来事", "話題", "会見",
    "市場", "相場", "株価", "為替", "決算", "記事", "速報",
]  # fmt: skip
TODAY_NEWS_NOUNS_EN = ["news", "headlines", "announcements", "events", "developments", "market", "markets"]


@pytest.mark.parametrize("noun", TODAY_NEWS_NOUNS_JA)
@pytest.mark.parametrize("word", ["今日", "本日"])
def test_today_followed_by_a_news_noun_is_a_day_window(word: str, noun: str) -> None:
    assert _resolution(f"Example Corp の{word}の{noun}") == TimeWindowResolution(
        window=TimeWindow(after=NOW - timedelta(hours=MIN_HOURS), before=None), unresolved_wording=False, widened=True
    )


@pytest.mark.parametrize("noun", TODAY_NEWS_NOUNS_EN)
def test_english_todays_followed_by_a_news_noun_is_a_day_window(noun: str) -> None:
    assert _resolution(f"Example Corp today's {noun}") == TimeWindowResolution(
        window=TimeWindow(after=NOW - timedelta(hours=MIN_HOURS), before=None), unresolved_wording=False, widened=True
    )


@pytest.mark.parametrize(
    "text",
    [
        "今日の日本経済の課題",
        "本日のテーマはAI規制の動向",
        "Example Corp, today's world",
        "今日の Example Corp の戦略",
    ],
)
def test_present_day_today_is_no_window_and_not_flagged(text: str) -> None:
    assert _resolution(text) == TimeWindowResolution(window=None, unresolved_wording=False)


def test_today_as_a_point_in_time_falls_through_to_the_recent_default() -> None:
    assert _resolution("今日の時点での最新動向") == TimeWindowResolution(
        window=TimeWindow(after=NOW - timedelta(days=DEFAULT_RECENT_DAYS), before=None), unresolved_wording=False
    )


@pytest.mark.parametrize(
    "text",
    [
        "Example Corp の前年度比",
        "Example Corp の昨年度比",
        "昨年同期比の Example Corp",
        "先月比の Example Corp",
        "今月同日の Example Corp",
        "昨年同月比",
        "今年同週比",
    ],
)
def test_a_comparison_form_is_not_a_period(text: str) -> None:
    assert _resolution(text) == TimeWindowResolution(window=None, unresolved_wording=False)


def test_a_comparison_form_beside_a_real_period_leaves_only_the_period() -> None:
    assert _resolution("今年度の売上は前年度比5%増") == TimeWindowResolution(
        window=TimeWindow(after=_day(2026, 4, 1), before=None), unresolved_wording=False
    )


@pytest.mark.parametrize(
    ("text", "after", "before"),
    [
        ("先月と今月の比較", _day(2026, 10, 1), None),
        ("昨年度と今年度の予算比較", _day(2025, 4, 1), None),
        ("昨日と今日のニュースの比較", _day(2026, 11, 29), None),
        ("今年と昨年の比較", _day(2025, 1, 1), None),
        ("昨年以降の利上げと過去3か月の動き", _day(2025, 1, 1), None),
        ("last month and this month", _day(2026, 10, 1), None),
        ("昨日と先週の Example Corp", _day(2026, 11, 23), _day(2026, 11, 30)),
        ("過去3か月と昨年", datetime(2025, 1, 1, tzinfo=UTC), None),
    ],
)
def test_several_period_expressions_give_the_union_of_their_windows(
    text: str, after: datetime, before: datetime | None
) -> None:
    assert _resolution(text) == TimeWindowResolution(
        window=TimeWindow(after=after, before=before), unresolved_wording=False
    )


def test_the_same_period_named_twice_is_that_period() -> None:
    resolution = _resolution("Example Corp 昨日と昨日")
    assert resolution.window == TimeWindow(after=_day(2026, 11, 29), before=_day(2026, 11, 30))
    assert not resolution.widened


@pytest.mark.parametrize(
    "text",
    [
        "Example Corp ここ四日市では",
        "Example Corp 最近四日市で",
        "Example Corp この四日市の工場",
        "Example Corp この三日月湖",
        "Example Corp この十日町",
        "Example Corp ここ五日市",
        "Example Corp この八日市",
        "Example Corp ここ二日市",
    ],
)
def test_a_kanji_count_inside_a_place_name_is_not_a_day_count(text: str) -> None:
    assert _resolution(text) == TimeWindowResolution(window=None, unresolved_wording=False)


def test_a_kanji_day_count_not_followed_by_a_place_suffix_is_still_a_span() -> None:
    assert _resolve("Example Corp この四日の動き") == TimeWindow(after=NOW - timedelta(days=4), before=None)


@pytest.mark.parametrize(
    "text",
    [
        "Example Corp 直近百年",
        "Example Corp 直近1.5年",
        "Example Corp 直近2四半期",
        "Example Corp 直近四半期の決算",
        "最近百年の Example Corp",
    ],
)
def test_a_recent_word_before_an_unreadable_span_is_no_window_and_flagged(text: str) -> None:
    assert _resolution(text) == TimeWindowResolution(window=None, unresolved_wording=True)


@pytest.mark.parametrize("text", ["Example Corp の直近の動き", "Example Corp 最近の動向", "Example Corp の最新動向"])
def test_a_bare_recent_word_keeps_the_recent_default(text: str) -> None:
    assert _resolution(text) == TimeWindowResolution(
        window=TimeWindow(after=NOW - timedelta(days=DEFAULT_RECENT_DAYS), before=None), unresolved_wording=False
    )


@pytest.mark.parametrize(
    ("text", "after"),
    [
        ("Example Corp 過去3ヵ月の動向", datetime(2026, 8, 30, 9, 30, tzinfo=UTC)),
        ("Example Corp 過去2週", NOW - timedelta(days=14)),
        ("Example Corp 過去3カ年", datetime(2023, 11, 30, 9, 30, tzinfo=UTC)),
        ("Example Corp 過去3ヵ年", datetime(2023, 11, 30, 9, 30, tzinfo=UTC)),
        ("Example Corp 過去3箇年", datetime(2023, 11, 30, 9, 30, tzinfo=UTC)),
        ("Example Corp 過去3か年", datetime(2023, 11, 30, 9, 30, tzinfo=UTC)),
        ("Example Corp 過去3ヶ年", datetime(2023, 11, 30, 9, 30, tzinfo=UTC)),
    ],
)
def test_alternative_unit_spellings_resolve_like_the_standard_ones(text: str, after: datetime) -> None:
    assert _resolution(text) == TimeWindowResolution(
        window=TimeWindow(after=after, before=None), unresolved_wording=False
    )


def test_a_span_beyond_the_maximum_does_not_raise_and_is_flagged() -> None:
    resolution = _resolution("0999年1月1日時点で過去999年の動向")
    assert resolution.window == TimeWindow(after=None, before=datetime(999, 1, 2, tzinfo=UTC))
    assert resolution.unresolved_wording


def test_a_span_beyond_the_maximum_is_unreadable_without_a_reference_date() -> None:
    assert _resolution("Example Corp 過去999年の動向") == TimeWindowResolution(window=None, unresolved_wording=True)


_FUZZ_TOKENS = [
    "過去", "直近", "最近", "最新", "ここ", "この", "今日", "本日", "昨日", "今週", "先週", "今月", "先月", "今年", "昨年", "去年",
    "今年度", "昨年度", "前年度", "本年度", "0", "1", "3", "10", "30", "999", "1.5", "０", "三", "九", "十", "百", "半", "数", "何",
    "日", "日間", "週", "週間", "か月", "ヵ月", "ヶ月", "年", "年間", "カ年", "か年", "時間", "分間", "四半期", "半年", "市", "町", "月",
    "の", "と", "は", "から", "以降", "以来", "まで", "までの", "比", "同期", "時点", "現在", " ", "（", "）", "(", ")", "ニュース", "発表", "動向",
    "2026年11月15日", "0001年1月1日", "0999年1月1日", "9999年12月31日", "2026年2月30日", "0100年2月29日", "2026年11月30日時点", "9999年12月31日時点",
    "0001年1月1日時点", "0999年1月1日時点で", "0101年1月1日時点", "過去999年", "過去100年", "過去101年", "今日（2026年11月30日）", "past", "last", "previous", "this", "since", "today", "today's", "yesterday",
    "week", "weeks", "month", "months", "year", "years", "day", "days", "hour", "hours", "three", "twelve", "99", "in the", "recent", "latest", "several",
]  # fmt: skip


def _lcg(seed: int) -> Callable[[], int]:
    state = seed

    def draw() -> int:
        nonlocal state
        state = (state * 6364136223846793005 + 1442695040888963407) % 2**64
        return state >> 33

    return draw


def test_no_wording_raises_or_yields_an_inverted_window() -> None:
    draw = _lcg(20261130)
    for _ in range(20000):
        text = "".join(_FUZZ_TOKENS[draw() % len(_FUZZ_TOKENS)] + " " * (draw() % 2) for _ in range(1 + draw() % 9))
        offset = (0, 9, -5, 14)[draw() % 4]
        window = _resolution(text, offset=offset).window
        if window is not None and window.after is not None and window.before is not None:
            assert window.after <= window.before, text


@pytest.mark.parametrize(
    ("text", "after", "before"),
    [
        ("Example Corp 過去九日", NOW - timedelta(days=9), None),
        ("Example Corp 過去100日", NOW - timedelta(days=100), None),
        ("Example Corp 昨日 から続く", _day(2026, 11, 29), None),
        ("Example Corp 今日までの 1週間", NOW - timedelta(days=7), None),
    ],
)
def test_spacing_and_count_variants_resolve(text: str, after: datetime, before: datetime | None) -> None:
    assert _resolution(text) == TimeWindowResolution(
        window=TimeWindow(after=after, before=before), unresolved_wording=False
    )


def test_today_with_a_space_before_the_particle_is_still_a_day_window() -> None:
    assert _resolution("Example Corp の今日 の発表") == TimeWindowResolution(
        window=TimeWindow(after=NOW - timedelta(hours=MIN_HOURS), before=None), unresolved_wording=False, widened=True
    )


@pytest.mark.parametrize("text", ["2026年11月15日までの動向", "since the company was founded"])
def test_an_until_date_without_a_span_and_an_open_since_are_flagged(text: str) -> None:
    assert _resolution(text) == TimeWindowResolution(window=None, unresolved_wording=True)
