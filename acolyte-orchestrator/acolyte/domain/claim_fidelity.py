"""Deterministic check that a claim names exactly what its quotes name.

The planner rewrites quotes into one sentence, and a small model turns a named
person into "some analysts" or adds a place the source never mentions. The
conclusion and the summary only see the claim, so one that drifted is replaced
by its quotes. Splitting is coarse on purpose: a false alarm only costs the
paraphrase.
"""

from __future__ import annotations

import re
import unicodedata

_THOUSANDS_SEPARATOR = re.compile(r"(?<=\d),(?=\d{3})")
_INITIALISM = re.compile(r"(?:[A-Za-z]\.){2,}")
_NUMBER = re.compile(r"(?<![A-Za-z\d.])\d+(?:\.\d+)?")
_LATIN_WORD = re.compile(r"[A-Za-zÀ-ɏ][A-Za-z0-9À-ɏ]+")
_KATAKANA_WORD = re.compile(r"[ァ-ヴー]{2,}")
# A kanji name is recognised by the title or unit that closes it.
_KANJI_NAME = re.compile(
    r"(?<![一-龥々])([一-龥々]+?)"
    r"(?:大統領|首相|大臣|長官|知事|市長|議員|社長|会長|教授|大学|銀行|裁判所|病院|空港|海峡"
    r"|氏|国|人|省|庁|社|党|都|道|府|県|市|区|町|村|州)"
    r"(?![一-龥々])"
)
_KANJI_REFERENCE_STEMS = frozenset("同各両数当本全他諸外")
_KANJI_COMMON_NOUNS = frozenset(
    {
        "政府", "首都", "都市", "地区", "会社", "支社", "与党", "野党", "個人", "法人", "大人", "商社", "報道", "鉄道", "水道", "国会議員",
    }
)  # fmt: skip
_SENTENCE_OPENERS = frozenset(
    {
        "a", "after", "although", "an", "and", "as", "at", "because", "but", "by", "for", "from", "he", "her",
        "his", "how", "however", "if", "in", "instead", "it", "its", "many", "meanwhile", "more", "most", "my",
        "on", "one", "our", "she", "since", "some", "that", "the", "their", "then", "there", "these", "they",
        "this", "those", "though", "to", "under", "we", "what", "when", "where", "while", "who", "why", "with",
        "you",
    }
)  # fmt: skip


def _normalize(text: str) -> str:
    text = _THOUSANDS_SEPARATOR.sub("", unicodedata.normalize("NFKC", text))
    return _INITIALISM.sub(lambda match: match[0].replace(".", ""), text)


def _names_and_numbers(text: str) -> set[str]:
    capitalised = {word.lower() for word in _LATIN_WORD.findall(text) if word != word.lower()}
    kanji = {match[0] for match in _KANJI_NAME.finditer(text) if match[1] not in _KANJI_REFERENCE_STEMS}
    return {
        *_NUMBER.findall(text),
        *(capitalised - _SENTENCE_OPENERS),
        *_KATAKANA_WORD.findall(text),
        *(kanji - _KANJI_COMMON_NOUNS),
    }


def _missing_names(text: str, other: str) -> set[str]:
    """Names and numbers of ``other`` that ``text`` does not mention."""
    return _names_and_numbers(other) - _names_and_numbers(text) - {word.lower() for word in _LATIN_WORD.findall(text)}


def claim_or_quotes(claim: str, quotes: list[str]) -> str:
    """Return ``claim`` when it names exactly what ``quotes`` name, otherwise the quotes verbatim."""
    source = " ".join(quotes)
    claim_text, source_text = _normalize(claim), _normalize(source)
    if source and (_missing_names(claim_text, source_text) or _missing_names(source_text, claim_text)):
        return source
    return claim
