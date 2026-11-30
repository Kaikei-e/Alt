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

_JA_DATE = r"(\d{4})年\s*(\d{1,2})月\s*(\d{1,2})日"
_JA_CUE = "過去|直近|最近|ここ|この"
_KANJI_DIGITS: dict[str, int] = {digit: value for value, digit in enumerate("一二三四五六七八九", start=1)}
_JA_COUNT = r"\d{1,3}|[二三四五六七八九]?十[一二三四五六七八九]?|[一二三四五六七八九]"
_JA_UNITS = r"日間?|週間?|[かヵカヶケ箇]月|[かヵカヶケ箇]年|年間?|時間"
_JA_SPAN_BODY = rf"(?P<n>{_JA_COUNT})\s*(?P<unit>{_JA_UNITS})"
_JA_SPAN_RE = re.compile(rf"(?<!\d)(?:{_JA_CUE})\s*{_JA_SPAN_BODY}")
_JA_HALF_YEAR_RE = re.compile(rf"(?:{_JA_CUE})\s*半年")
# A cue directly followed by a count and a time word that no span pattern understood, or by a bare quarter.
_JA_UNREADABLE_SPAN_RE = re.compile(
    rf"(?:{_JA_CUE})\s*(?:[\d０-９〇一二三四五六七八九十百千半数何]+(?:[.．]\d+)?\s*"
    r"(?:日|週|月|年|時間|分間|秒間|四半期)|四半期)"
)
_REFERENCE_DATE_RES = (
    re.compile(rf"(?:今日|本日)\s*[（(]\s*{_JA_DATE}\s*[）)]"),
    re.compile(rf"{_JA_DATE}\s*(?:時点|現在)"),
    re.compile(rf"{_JA_DATE}\s*まで(?=\s*の\s*(?:{_JA_COUNT})\s*(?:{_JA_UNITS}))"),
)
# "今日までの1週間", "2026年11月15日までの3か月": the span counts back from the anchor.
_ANCHORED_SPAN_RE = re.compile(
    rf"(?:(?:今日|本日)\s*(?:[（(]\s*{_JA_DATE}\s*[）)])?|{_JA_DATE})\s*まで\s*の\s*(?=(?:{_JA_COUNT})\s*(?:{_JA_UNITS}))"
)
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
_EN_UNITS = "hour|day|week|month|year"
_EN_SPAN_RE = re.compile(
    rf"\b(?:past|last|previous)\s+(?P<n>\d{{1,3}}|{'|'.join(_WORD_NUMBERS)})\s+(?P<unit>{_EN_UNITS})s?\b",
    re.IGNORECASE,
)
_EN_PAST_UNIT_RE = re.compile(
    rf"\b(?:(?:in|over|during|within)\s+the\s+(?:past|last|previous)|past|previous)\s+(?P<unit>{_EN_UNITS})\b",
    re.IGNORECASE,
)
_RECENT_RE = re.compile(r"直近|最近|最新|\b(?:recent|recently|latest)\b", re.IGNORECASE)
_VAGUE_RE = re.compile(
    r"数(?:日|週間|か月|ヶ月|カ月|年)|\b(?:several|a\s+few|few|couple\s+of)\s+(?:days|weeks|months|years)\b",
    re.IGNORECASE,
)
_TODAY_NEWS_NOUNS = "ニュース|報道|発表|動き|動向|出来事|話題|会見|市場|相場|株価|為替|決算|記事|速報"
# "今日" and "today" are a day window only as an attributive on a news noun ("今日のニュース", "today's news").
_CALENDAR_RE = re.compile(
    rf"(?P<ja>(?:今日|本日)(?=\s*の\s*(?:{_TODAY_NEWS_NOUNS}))|昨日|今週|先週|今月|先月|今年度|本年度|昨年度|前年度|今年|昨年|去年)"
    r"(?P<ja_since>\s*(?:から|以降|以来|より))?"
    r"|\b(?:(?P<since>since)\s+)?"
    r"(?P<en>today(?=['\u2019]s\s+(?:news|headlines|announcements|events|developments|markets?)\b)|yesterday|this\s+(?:week|month|year)|last\s+(?:week|month|year))\b",
    re.IGNORECASE,
)
# "ここ四日市", "この三日月湖": a day count that is the start of a place name or a word.
_PLACE_NAME_RE = re.compile(rf"(?:{_JA_CUE})\s*(?:{_JA_COUNT})日(?=[市町月])")
# "前年度比", "昨年同期比", "先月比": the calendar word names what is compared with, not the period asked about.
_COMPARISON_RE = re.compile(
    r"(?:今日|本日|昨日|今週|先週|今月|先月|今年度|本年度|昨年度|前年度|今年|昨年|去年|前年)\s*(?:同期|同月|同週|同日|比(?!較))"
)
_TIME_LIKE_RE = re.compile(
    r"昨日|今週|先週|今月|先月|今年|昨年|去年|年初|四半期|\d{4}年|\d{1,2}月"
    r"|\b(?:past|last|since|yesterday|quarter)\b|\bthis\s+(?:week|month|year|quarter)\b",
    re.IGNORECASE,
)
_EN_UNIT_FIELDS = {"hour": "hours", "day": "days", "week": "weeks", "month": "months", "year": "years"}
_SECONDS_PER_HOUR = 3600
_FISCAL_YEAR_START_MONTH = 4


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
    month_min_days: int  # "今月" / "this month" is never shorter than this
    year_min_days: int  # "今年" / "this year" and the fiscal year are never shorter than this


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


def _ja_unit_field(unit: str) -> str:
    for marker, field in (("月", "months"), ("年", "years"), ("週", "weeks"), ("時", "hours")):
        if marker in unit:
            return field
    return "days"


def _duration_of(count: int, field: str) -> Duration:
    if field == "weeks":
        return Duration(days=count * _DAYS_PER_WEEK)
    if field == "hours":
        return Duration(seconds=count * _SECONDS_PER_HOUR)
    return Duration(**{field: count})


def _count_of(raw: str) -> int:
    if raw.isdecimal():
        return int(raw)
    if raw.lower() in _WORD_NUMBERS:
        return _WORD_NUMBERS[raw.lower()]
    tens, ten, ones = raw.partition("十")
    if not ten:
        return _KANJI_DIGITS[raw]
    return (_KANJI_DIGITS[tens] if tens else 1) * 10 + (_KANJI_DIGITS[ones] if ones else 0)


def _counted_spans(text: str) -> list[tuple[int, int, Duration]]:
    """Every counted span in ``text`` as (start, end, duration)."""
    spans = [
        (match.start(), match.end(), _duration_of(_count_of(match.group("n")), _ja_unit_field(match.group("unit"))))
        for match in _JA_SPAN_RE.finditer(text)
    ]
    spans.extend(
        (match.start(), match.end(), Duration(months=_HALF_YEAR_MONTHS)) for match in _JA_HALF_YEAR_RE.finditer(text)
    )
    spans.extend(
        (
            match.start(),
            match.end(),
            _duration_of(_count_of(match.group("n")), _EN_UNIT_FIELDS[match.group("unit").lower()]),
        )
        for match in _EN_SPAN_RE.finditer(text)
    )
    spans.extend(
        (match.start(), match.end(), _duration_of(1, _EN_UNIT_FIELDS[match.group("unit").lower()]))
        for match in _EN_PAST_UNIT_RE.finditer(text)
    )
    return spans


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
    **dict.fromkeys(("今年度", "本年度"), "this_fiscal_year"),
    **dict.fromkeys(("昨年度", "前年度"), "last_fiscal_year"),
}


def _calendar_window(
    word: str, day: tuple[datetime, datetime], upper: datetime | None, rules: WindowRules
) -> TimeWindow:
    """The period a calendar word names; ``day`` is the start of today and the instant the wording counts back from.

    The current week, month and year reach back to at least a week, ``month_min_days`` and ``year_min_days``,
    so the first hours of a period do not leave a window with nothing in it.
    """
    today, base = day
    monday = today - timedelta(days=today.weekday())
    month_start = today.replace(day=1)
    year_start = today.replace(month=1, day=1)
    fiscal_start = today.replace(
        year=today.year - (today.month < _FISCAL_YEAR_START_MONTH), month=_FISCAL_YEAR_START_MONTH, day=1
    )
    windows = {
        "today": TimeWindow(after=today, before=upper),
        "yesterday": TimeWindow(after=today - timedelta(days=1), before=today),
        "this_week": TimeWindow(after=Duration(days=_DAYS_PER_WEEK).before(base), before=upper),
        "last_week": TimeWindow(after=monday - timedelta(days=_DAYS_PER_WEEK), before=monday),
        "this_month": TimeWindow(after=min(month_start, base - timedelta(days=rules.month_min_days)), before=upper),
        "last_month": TimeWindow(after=_shift_months(month_start, -1), before=month_start),
        "this_year": TimeWindow(after=min(year_start, base - timedelta(days=rules.year_min_days)), before=upper),
        "last_year": TimeWindow(after=year_start.replace(year=year_start.year - 1), before=year_start),
        "this_fiscal_year": TimeWindow(
            after=min(fiscal_start, base - timedelta(days=rules.year_min_days)), before=upper
        ),
        "last_fiscal_year": TimeWindow(after=fiscal_start.replace(year=fiscal_start.year - 1), before=fiscal_start),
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

    A reference date written in the request ("今日（2026年11月30日）", "2026年11月30日時点",
    "2026年11月30日までの3か月") anchors the window to that day and closes it at the end of that day,
    even when the request gives no span. Without one the window ends at ``now`` and has no upper bound.
    "今日までの1週間" counts back from ``now``. Day, week, month and year boundaries are taken in the
    configured UTC offset. A window taken from the wording is widened to at least ``rules.min_hours``;
    an explicit ``time_range`` is not.
    """
    tz = timezone(timedelta(hours=rules.utc_offset_hours))
    anchor, bad_reference = _reference_day(request_text, tz)
    upper = anchor + timedelta(days=1) if anchor is not None else None
    today = anchor if anchor is not None else now.astimezone(tz).replace(hour=0, minute=0, second=0, microsecond=0)
    base = anchor if anchor is not None else now
    text = _PLACE_NAME_RE.sub(" ", _COMPARISON_RE.sub(" ", request_text))
    text = _ANCHORED_SPAN_RE.sub("過去", text)
    for pattern in _REFERENCE_DATE_RES:
        text = pattern.sub(" ", text)

    window, understood = _window_from(time_range, text, (today, base), upper, rules)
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
    unresolved = (
        bad_reference
        or not understood
        or (
            not from_wording
            and bool(_TIME_LIKE_RE.search(text) or _VAGUE_RE.search(text) or _JA_UNREADABLE_SPAN_RE.search(text))
        )
    )
    return TimeWindowResolution(window=window, unresolved_wording=unresolved, widened=widened)


def _window_from(
    time_range: str | None,
    text: str,
    day: tuple[datetime, datetime],
    upper: datetime | None,
    rules: WindowRules,
) -> tuple[TimeWindow | None, bool]:
    """The window the wording gives and whether all of its time wording was understood."""
    base = day[1]
    if time_range:
        return TimeWindow(after=parse_iso_duration(time_range).before(base), before=upper), True
    spans = _counted_spans(text)
    readable = [span for span in spans if span[2].upper_bound_days() <= _MAX_SPAN_DAYS]
    windows = [TimeWindow(after=duration.before(base), before=upper) for _, _, duration in readable]
    for calendar in _CALENDAR_RE.finditer(text):
        if any(start < calendar.end() and calendar.start() < end for start, end, _ in spans):
            continue
        window = _calendar_window(calendar.group("ja") or calendar.group("en"), day, upper, rules)
        if calendar.group("ja_since") or calendar.group("since"):
            window = replace(window, before=upper)
        windows.append(window)
    if windows:
        return _union(windows), len(readable) == len(spans)
    if spans:
        return None, False
    return _recent_window(text, base, upper, rules)


def _recent_window(
    text: str, base: datetime, upper: datetime | None, rules: WindowRules
) -> tuple[TimeWindow | None, bool]:
    """The window of wording without any period: a bare recency word spans ``rules.recent_days``."""
    if _VAGUE_RE.search(text) or not _RECENT_RE.search(text):
        return None, True
    if _JA_UNREADABLE_SPAN_RE.search(text):
        return None, False
    return TimeWindow(after=Duration(days=rules.recent_days).before(base), before=upper), True


def _union(windows: list[TimeWindow]) -> TimeWindow:
    """The earliest lower bound and the latest upper bound; a missing bound on either side stays missing."""
    afters = [window.after for window in windows]
    befores = [window.before for window in windows]
    return TimeWindow(
        after=None if None in afters else min(after for after in afters if after is not None),
        before=None if None in befores else max(before for before in befores if before is not None),
    )
