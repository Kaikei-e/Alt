"""Deterministic filter deciding which sentences may become quotes.

Quotes become facts, so a sentence that is a crop remnant, markup, or a bare
lead-in must never reach them.
"""

from __future__ import annotations

import re
import unicodedata
from dataclasses import dataclass

_ELLIPSIS_PREFIXES = ("…", "...", "‥", "。。。")
_MARKUP = re.compile(r"</?[A-Za-z][^>]*>?|&[A-Za-z#0-9]+;")
_SYMBOLS = frozenset("<>[]{}|\\=_#*^~@&/")
_SYMBOL_CATEGORIES = frozenset({"Sm", "Sc", "Sk", "So"})
_ELLIPSIS_SUFFIXES = ("…", "...", "‥")
_DIGIT = re.compile(r"\d")
# What is left of a short unterminated line once digits, date/time units and
# separators are removed; a dateline leaves nothing, a real clause leaves words.
_DATE_TIME_FILLER = re.compile(r"[\d０-９年月日時分秒/\-:.,\s]")
_MIN_WORDS_AFTER_DIGITS = 4
_COPYRIGHT = re.compile(r"^\s*(©|\(c\))|all rights reserved|無断転載", re.IGNORECASE)
_TERMINATORS = ("。", "！", "？", ".", "!", "?", "」", "』", "）", '"', "”")


@dataclass(frozen=True)
class QuoteCandidatePolicy:
    max_chars: int
    max_symbol_ratio: float
    preamble_max_chars: int
    min_chars: int
    fallback_min_chars: int


def _symbol_ratio(sentence: str) -> float:
    symbols = sum(1 for ch in sentence if ch in _SYMBOLS or unicodedata.category(ch) in _SYMBOL_CATEGORIES)
    return symbols / len(sentence)


def _content_length(text: str) -> int:
    return sum(1 for ch in text if not unicodedata.category(ch).startswith("P"))


def is_quotable(sentence: str, policy: QuoteCandidatePolicy, *, is_lead: bool = False) -> bool:
    text = sentence.strip()
    if not text or len(text) > policy.max_chars or _content_length(text) < policy.min_chars:
        return False
    if _COPYRIGHT.search(text):
        return False
    # Some sites deliver only the opening of an article, so a cut-off lead may be its only sentence.
    if text.startswith(_ELLIPSIS_PREFIXES) or (text.endswith(_ELLIPSIS_SUFFIXES) and not is_lead):
        return False
    if _MARKUP.search(text) or _symbol_ratio(text) > policy.max_symbol_ratio:
        return False
    is_short_fragment = len(text) <= policy.preamble_max_chars and not text.endswith(_TERMINATORS)
    if not is_short_fragment:
        return True
    words_left = len(_DATE_TIME_FILLER.sub("", text))
    return bool(_DIGIT.search(text)) and words_left >= _MIN_WORDS_AFTER_DIGITS


def is_quotable_as_fallback(sentence: str, policy: QuoteCandidatePolicy) -> bool:
    """Stricter bar for quotable sentences picked by position alone, with no relevance to the query."""
    return _content_length(sentence.strip()) >= policy.fallback_min_chars
