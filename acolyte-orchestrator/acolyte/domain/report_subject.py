"""Short subject noun phrase derived from the user's raw report request."""

from __future__ import annotations

import re

_LEADING_TIME_RES = (
    re.compile(
        r"^(?:今日|本日|現在)(?=[（(、,\s]|を起点|時点|の)"
        r"(?:[（(][^）)]*[）)])?(?:を起点(?:に(?:して)?)?|時点(?:で(?:は)?)?)?の?[、,\s]*"
    ),
    re.compile(r"^\d{4}年\d{1,2}月(?:\d{1,2}日)?(?:時点(?:で(?:は)?)?|現在|以降)?の?[、,\s]*"),
    re.compile(r"^(?:直近|最近)(?:\d+(?:日|週間|か月|ヶ月|年)間?)?(?:の|における)?[、,\s]*"),
)
_TOPIC_MARKER_RE = re.compile(r"について|に関して|に関する|をめぐ(?:る|って)|に関連(?:して|する)")
_REQUEST_VERBS = "教えて|調べて|まとめて|分析して|解説して|整理して|説明して|要約して|紹介して|レポートして|報告して|知りたい|おしえて"
_REQUEST_TAIL_RE = re.compile(
    rf"(?:について|に関して|に関する)?[をはがも]?(?:{_REQUEST_VERBS})"
    r"(?:ください|下さい|ほしい|欲しい|くれ|もらえますか|ほしいです|いただけますか)?[、。.!！?？\s]*$"
)
_REQUEST_REQUEST_RE = re.compile(
    r"(?:分析|調査|整理|まとめ|解説)?を?お願い(?:します|いたします|できますか)?[、。.!！?？\s]*$"
)
_TOPIC_TAIL_RE = re.compile(r"(?:とは|について|に関して|の概要|の件)[。.!！?？\s]*$")
_EN_REQUEST_HEAD_RE = re.compile(
    r"^(?:please\s+)?(?:(?:tell|show)\s+me\s+about|summari[sz]e|explain|analy[sz]e|research|write\s+(?:a\s+)?report\s+on)\s+",
    re.IGNORECASE,
)
_TRIM = "、,，。.!！?？;； 　"
_FRAGMENT_ENDINGS = "かてでをにがはのともやへ"
_INSTRUCTION_MARKERS = (
    "ください",
    "下さい",
    "まとめ",
    "教えて",
    "分析し",
    "調べ",
    "解説",
    "整理し",
    "知りたい",
    "してほしい",
    "お願い",
)
_EN_INSTRUCTION_RE = re.compile(r"\b(?:please|summari[sz]e|explain|analy[sz]e|tell me)\b", re.IGNORECASE)
_DATE_RE = re.compile(r"\d{1,2}月\d{1,2}日|\d{4}-\d{2}-\d{2}|今日|本日")
_FRAGMENT_SUFFIXES = ("から", "つつ", "ながら", "より", "ため")


def _strip_leading_time(text: str) -> str:
    changed = True
    while changed:
        changed = False
        for pattern in _LEADING_TIME_RES:
            stripped = pattern.sub("", text, count=1)
            if stripped != text:
                text, changed = stripped, True
    return text


def _strip_request_tail(text: str) -> str:
    for pattern in (_REQUEST_TAIL_RE, _REQUEST_REQUEST_RE, _TOPIC_TAIL_RE):
        text = pattern.sub("", text)
    return text.strip(_TRIM)


def _is_clean(subject: str, max_chars: int, *, has_marker: bool) -> bool:
    return (
        bool(subject)
        and len(subject) <= max_chars
        and subject[-1] not in _FRAGMENT_ENDINGS
        and not subject.endswith(_FRAGMENT_SUFFIXES)
        and (has_marker or "、" not in subject)
        and not any(marker in subject for marker in _INSTRUCTION_MARKERS)
        and not _EN_INSTRUCTION_RE.search(subject)
        and not _DATE_RE.search(subject)
    )


def derive_subject(topic: str, *, max_chars: int) -> str:
    """Topic noun phrase of a raw request, or ``""`` when no clean one can be derived."""
    lines = topic.strip().splitlines()
    text = _EN_REQUEST_HEAD_RE.sub("", _strip_leading_time(lines[0].strip() if lines else ""))
    if text.rstrip().endswith(("?", "？")) and not _REQUEST_TAIL_RE.search(text):
        return ""
    marker = _TOPIC_MARKER_RE.search(text)
    if marker:
        text = text[: marker.start()]
    subject = _strip_request_tail(text)
    return subject if _is_clean(subject, max_chars, has_marker=marker is not None) else ""
