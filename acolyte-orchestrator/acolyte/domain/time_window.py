"""Time window of a report: ISO 8601 durations and request wording to explicit bounds."""

from __future__ import annotations

import re
from dataclasses import dataclass, replace
from datetime import UTC, date, datetime, timedelta, timezone

_ISO_DURATION_RE = re.compile(
    r"^P(?:(\d{1,4})Y)?(?:(\d{1,4})M)?(?:(\d{1,4})W)?(?:(\d{1,4})D)?(?:T(?:(\d{1,4})H)?(?:(\d{1,4})M)?(?:(\d{1,4})S)?)?$"
)
# A window longer than a century is a typo, not a request, and cannot be subtracted from a date.
_MAX_SPAN_DAYS = 100 * 366
_DAYS_PER_YEAR_UPPER = 366
_DAYS_PER_MONTH_UPPER = 31
_SECONDS_PER_DAY = 86400
_MONTHS_PER_YEAR = 12
_DAYS_PER_WEEK = 7
_HALF_YEAR_MONTHS = 6

_REFERENCE_DATE_RES = (
    re.compile(r"(?:今日|本日)\s*[（(]\s*(\d{4})年\s*(\d{1,2})月\s*(\d{1,2})日\s*[）)]"),
    re.compile(r"(\d{4})年\s*(\d{1,2})月\s*(\d{1,2})日\s*(?:時点|現在)"),
)
_JA_CUE = "過去|直近|最近|ここ|この"
_JA_SPAN_RE = re.compile(
    rf"(?<!\d)(?:{_JA_CUE})\s*(?P<n>\d{{1,3}})\s*(?P<unit>日間?|週間|か月|ヶ月|カ月|ケ月|箇月|年間?)"
)
_JA_HALF_YEAR_RE = re.compile(rf"(?:{_JA_CUE})\s*半年")
_NOW_ANCHOR_RE = re.compile(r"(?:今日|本日)\s*(?:を起点|時点|現在|まで)")
_WORD_NUMBERS = {
    "one": 1,
    "two": 2,
    "three": 3,
    "four": 4,
    "five": 5,
    "six": 6,
    "seven": 7,
    "eight": 8,
    "nine": 9,
    "ten": 10,
    "eleven": 11,
    "twelve": 12,
}
_EN_SPAN_RE = re.compile(
    rf"\b(?:past|last|previous)\s+(?P<n>\d{{1,3}}|{'|'.join(_WORD_NUMBERS)})\s+(?P<unit>day|week|month|year)s?\b",
    re.IGNORECASE,
)
_EN_PAST_UNIT_RE = re.compile(
    r"\b(?:(?:in|over|during|within)\s+the\s+(?:past|last|previous)|past|previous)\s+(?P<unit>day|week|month|year)\b",
    re.IGNORECASE,
)
_RECENT_RE = re.compile(r"直近|最近|最新|\b(?:recent|recently|latest)\b", re.IGNORECASE)
_VAGUE_RE = re.compile(
    r"数(?:日|週間|か月|ヶ月|カ月|年)|\b(?:several|a\s+few|few|couple\s+of)\s+(?:days|weeks|months|years)\b",
    re.IGNORECASE,
)
_CALENDAR_RE = re.compile(
    r"(?P<ja>今日|本日|昨日|今週|先週|今月|先月|今年|昨年|去年)"
    r"|\b(?P<en>today|yesterday|this\s+(?:week|month|year)|last\s+(?:week|month|year))\b",
    re.IGNORECASE,
)
_TIME_LIKE_RE = re.compile(
    r"今日|本日|昨日|今週|先週|今月|先月|今年|昨年|去年|年初|四半期|\d{4}年|\d{1,2}月"
    r"|\b(?:past|last|since|today|yesterday|quarter)\b|\bthis\s+(?:week|month|year|quarter)\b",
    re.IGNORECASE,
)
_JA_UNIT_FIELDS = {
    "日": "days",
    "週": "weeks",
    "か": "months",
    "ヶ": "months",
    "カ": "months",
    "ケ": "months",
    "箇": "months",
    "年": "years",
}
_EN_UNIT_FIELDS = {"day": "days", "week": "weeks", "month": "months", "year": "years"}


class InvalidTimeRangeError(ValueError):
    """A ``time_range`` value that is not a positive, bounded ISO 8601 duration."""

    def __init__(self, value: str) -> None:
        super().__init__(
            f"time_range {value!r} is not a positive ISO 8601 duration of at most 100 years "
            "(e.g. P7D, P2W, P1M, P1Y, PT36H)"
        )


@dataclass(frozen=True)
class Duration:
    years: int = 0
    months: int = 0
    days: int = 0
    seconds: int = 0

    def is_zero(self) -> bool:
        return not (self.years or self.months or self.days or self.seconds)

    def upper_bound_days(self) -> int:
        return (
            self.years * _DAYS_PER_YEAR_UPPER
            + self.months * _DAYS_PER_MONTH_UPPER
            + self.days
            + self.seconds // _SECONDS_PER_DAY
        )

    def before(self, instant: datetime) -> datetime:
        """``instant`` minus this duration; a month step lands on the last day of a shorter month."""
        return _shift_months(instant, -(self.years * _MONTHS_PER_YEAR + self.months)) - timedelta(
            days=self.days, seconds=self.seconds
        )


@dataclass(frozen=True)
class TimeWindow:
    after: datetime | None
    before: datetime | None


@dataclass(frozen=True)
class TimeWindowResolution:
    window: TimeWindow | None
    # The request mentions a time-like or vague word and no window was derived from it.
    unresolved_wording: bool
    # The lower bound was moved back because the wording's own span was shorter than ``WindowRules.min_hours``.
    widened: bool = False


@dataclass(frozen=True)
class WindowRules:
    """Deployment settings of window resolution."""

    recent_days: int  # span of "直近" / "recent" when the request gives no number
    utc_offset_hours: int  # where a day, week, month or year starts
    min_hours: int  # a window derived from wording is never shorter than this


def _shift_months(instant: datetime, months: int) -> datetime:
    year, month_index = divmod(instant.year * _MONTHS_PER_YEAR + (instant.month - 1) + months, _MONTHS_PER_YEAR)
    month = month_index + 1
    first_of_next = date(year + (month == _MONTHS_PER_YEAR), month % _MONTHS_PER_YEAR + 1, 1)
    last_day = (first_of_next - timedelta(days=1)).day
    return instant.replace(year=year, month=month, day=min(instant.day, last_day))


def parse_iso_duration(value: str) -> Duration:
    match = _ISO_DURATION_RE.match(value.strip()) if value else None
    if match is None:
        raise InvalidTimeRangeError(value)
    years, months, weeks, days, hours, minutes, seconds = (int(group or 0) for group in match.groups())
    duration = Duration(
        years=years,
        months=months,
        days=weeks * _DAYS_PER_WEEK + days,
        seconds=hours * 3600 + minutes * 60 + seconds,
    )
    if duration.is_zero() or duration.upper_bound_days() > _MAX_SPAN_DAYS:
        raise InvalidTimeRangeError(value)
    return duration


def _duration_of(count: int, field: str) -> Duration:
    if field == "weeks":
        return Duration(days=count * _DAYS_PER_WEEK)
    return Duration(**{field: count})


def _count_of(raw: str) -> int:
    return _WORD_NUMBERS.get(raw.lower()) or int(raw)


def _counted_span(text: str) -> Duration | None:
    candidates = [
        (match.start(), _duration_of(int(match.group("n")), _JA_UNIT_FIELDS[match.group("unit")[0]]))
        for match in _JA_SPAN_RE.finditer(text)
    ]
    candidates.extend((match.start(), Duration(months=_HALF_YEAR_MONTHS)) for match in _JA_HALF_YEAR_RE.finditer(text))
    candidates.extend(
        (match.start(), _duration_of(_count_of(match.group("n")), _EN_UNIT_FIELDS[match.group("unit").lower()]))
        for match in _EN_SPAN_RE.finditer(text)
    )
    candidates.extend(
        (match.start(), _duration_of(1, _EN_UNIT_FIELDS[match.group("unit").lower()]))
        for match in _EN_PAST_UNIT_RE.finditer(text)
    )
    return min(candidates, key=lambda candidate: candidate[0])[1] if candidates else None


def _reference_day(text: str, tz: timezone) -> tuple[datetime | None, bool]:
    """The first written reference date that can anchor a window, and whether one was written but cannot."""
    uncomputable = False
    for pattern in _REFERENCE_DATE_RES:
        match = pattern.search(text)
        if match is None:
            continue
        year, month, day = (int(group) for group in match.groups())
        try:
            anchor = datetime(year, month, day, tzinfo=tz)
            # The bounds are this day plus one day and, at most, the longest span before it.
            anchor - timedelta(days=_MAX_SPAN_DAYS)
            anchor + timedelta(days=2)
            anchor.astimezone(UTC)
        except ValueError, OverflowError:
            uncomputable = True
            continue
        return anchor, uncomputable
    return None, uncomputable


_CALENDAR_PERIODS = {
    **dict.fromkeys(("今日", "本日", "today"), "today"),
    **dict.fromkeys(("昨日", "yesterday"), "yesterday"),
    **dict.fromkeys(("今週", "this week"), "this_week"),
    **dict.fromkeys(("先週", "last week"), "last_week"),
    **dict.fromkeys(("今月", "this month"), "this_month"),
    **dict.fromkeys(("先月", "last month"), "last_month"),
    **dict.fromkeys(("今年", "this year"), "this_year"),
    **dict.fromkeys(("昨年", "去年", "last year"), "last_year"),
}


def _calendar_window(word: str, today: datetime, upper: datetime | None) -> TimeWindow:
    monday = today - timedelta(days=today.weekday())
    month_start = today.replace(day=1)
    year_start = today.replace(month=1, day=1)
    windows = {
        "today": TimeWindow(after=today, before=upper),
        "yesterday": TimeWindow(after=today - timedelta(days=1), before=today),
        "this_week": TimeWindow(after=monday, before=upper),
        "last_week": TimeWindow(after=monday - timedelta(days=_DAYS_PER_WEEK), before=monday),
        "this_month": TimeWindow(after=month_start, before=upper),
        "last_month": TimeWindow(after=_shift_months(month_start, -1), before=month_start),
        "this_year": TimeWindow(after=year_start, before=upper),
        "last_year": TimeWindow(after=year_start.replace(year=year_start.year - 1), before=year_start),
    }
    return windows[_CALENDAR_PERIODS[re.sub(r"\s+", " ", word.lower())]]


def resolve_time_window(
    *,
    time_range: str | None,
    default_time_range: str | None,
    request_text: str,
    now: datetime,
    rules: WindowRules,
) -> TimeWindowResolution:
    """Bounds for a report; an explicit ``time_range`` beats the request wording, which beats the default span.

    A reference date written in the request ("今日（2026年11月30日）", "2026年11月30日時点")
    anchors the window to that day and closes it at the end of that day, even when the
    request gives no span. Without one the window ends at ``now`` and has no upper bound.
    "今日を起点に", "本日時点で" and the like anchor at ``now`` and leave the span to the rest of
    the wording. Day, week, month and year boundaries are taken in the configured UTC offset.
    A window taken from the wording is widened to at least ``rules.min_hours``; an explicit
    ``time_range`` is not.
    """
    tz = timezone(timedelta(hours=rules.utc_offset_hours))
    anchor, bad_reference = _reference_day(request_text, tz)
    upper = anchor + timedelta(days=1) if anchor is not None else None
    today = anchor if anchor is not None else now.astimezone(tz).replace(hour=0, minute=0, second=0, microsecond=0)
    base = anchor if anchor is not None else now
    text = _NOW_ANCHOR_RE.sub(" ", request_text)
    for pattern in _REFERENCE_DATE_RES:
        text = pattern.sub(" ", text)

    window = _window_from(time_range, text, base, (today, upper), rules.recent_days)
    from_wording = window is not None
    if window is None and default_time_range:
        window = TimeWindow(after=parse_iso_duration(default_time_range).before(base), before=upper)
    if window is None and upper is not None:
        window = TimeWindow(after=None, before=upper)
    widened = False
    if not time_range and window is not None and window.after is not None:
        earliest = (window.before or now) - timedelta(hours=rules.min_hours)
        if window.after > earliest:
            window = replace(window, after=earliest)
            widened = True
    unresolved = bad_reference or (not from_wording and bool(_TIME_LIKE_RE.search(text) or _VAGUE_RE.search(text)))
    return TimeWindowResolution(window=window, unresolved_wording=unresolved, widened=widened)


def _window_from(
    time_range: str | None,
    text: str,
    base: datetime,
    day: tuple[datetime, datetime | None],
    recent_days: int,
) -> TimeWindow | None:
    today, upper = day
    if time_range:
        return TimeWindow(after=parse_iso_duration(time_range).before(base), before=upper)
    span = _counted_span(text)
    if span is not None:
        return TimeWindow(after=span.before(base), before=upper)
    calendar = _CALENDAR_RE.search(text)
    if calendar is not None:
        return _calendar_window(calendar.group(0), today, upper)
    if _VAGUE_RE.search(text):
        return None
    if _RECENT_RE.search(text):
        return TimeWindow(after=Duration(days=recent_days).before(base), before=upper)
    return None
