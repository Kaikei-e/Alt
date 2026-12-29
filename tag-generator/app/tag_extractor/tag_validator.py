"""
Shared tag validation utilities for Japanese text.

This module provides unified tag validation logic used across all extractors
(extract.py, hybrid_extractor.py, ginza_extractor.py) to ensure consistent
quality filtering of Japanese tags.

Key functions:
- is_valid_japanese_tag: Validate a tag for quality
- clean_noun_phrase: Remove trailing particles/verbs from noun phrases
- canonical_tag: Reduce a tag to the one spelling it is stored under
"""

import re
import unicodedata

# Default tag length bounds (characters)
DEFAULT_MIN_TAG_LENGTH = 2
DEFAULT_MAX_TAG_LENGTH = 15

# Verb/auxiliary verb endings that indicate sentence fragments
VERB_ENDINGS_PATTERN = re.compile(
    r"(です|ます|ました|ている|した|する|ない|ある|いる|れる|られる|います|ています|しょう|でしょう)$"
)

# Particle endings (Japanese grammatical particles)
# These at the end of a phrase indicate incomplete noun phrases
PARTICLE_ENDINGS_PATTERN = re.compile(r"[はがをにでとのへやもかな]$")

# URL/HTML fragments that should not be tags
URL_HTML_FRAGMENTS_PATTERN = re.compile(
    r"^(https?|ftp|mailto|www|com|org|net|edu|gov|html?|gt|lt|amp|nbsp|quot|apos|copy|reg|mdash|ndash|hellip)$",
    re.IGNORECASE,
)

# Number-only pattern (ASCII/Unicode digits, formatted numbers, or kanji-only numerals)
NUMBER_ONLY_PATTERN = re.compile(r"^\d+(?:[.,:/\-_]\d+)*%?$|^[〇零一二三四五六七八九十百千万億兆]+$")

# Bare date, time, or quantity counter expressions (e.g. 2026年, 10月, 午前10時, 0件)
NUMERIC_COUNTER_PATTERN = re.compile(
    r"^(?:(?:午前|午後)?[\d〇零一二三四五六七八九十百千万億兆]+[年月日週時分秒回件人個つ度倍割%間半前後目]+)+[\d〇零一二三四五六七八九十百千万億兆]*$"
)


def is_valid_japanese_tag(tag: str, max_length: int = DEFAULT_MAX_TAG_LENGTH) -> bool:
    """
    Validate a Japanese tag for quality.

    This function filters out:
    - Tags too short (<2 chars) or too long (>max_length chars)
    - Tags ending with verbs/auxiliary verbs (sentence fragments)
    - Tags ending with particles (incomplete phrases)
    - Tags that are numbers only
    - URL/HTML fragments

    Args:
        tag: The candidate tag to validate
        max_length: Maximum allowed tag length (default: 15)

    Returns:
        True if the tag is valid, False otherwise
    """
    # Length check
    if not (DEFAULT_MIN_TAG_LENGTH <= len(tag) <= max_length):
        return False

    # Verb/auxiliary verb endings (sentence fragments)
    if VERB_ENDINGS_PATTERN.search(tag):
        return False

    # Particle endings (incomplete phrases) - apply to ALL lengths
    if PARTICLE_ENDINGS_PATTERN.search(tag):
        return False

    # Number-only or bare date/counter tags
    if NUMBER_ONLY_PATTERN.fullmatch(tag) or NUMERIC_COUNTER_PATTERN.fullmatch(tag):
        return False

    # URL/HTML fragments
    return not URL_HTML_FRAGMENTS_PATTERN.fullmatch(tag)


def _has_valid_english_surface(cleaned: str, min_length: int, max_length: int) -> bool:
    return (
        min_length <= len(cleaned) <= max_length
        and any(ch.isalpha() for ch in cleaned)
        and not NUMBER_ONLY_PATTERN.fullmatch(cleaned)
        and not URL_HTML_FRAGMENTS_PATTERN.fullmatch(cleaned)
    )


def is_valid_english_tag(
    tag: str,
    stopwords: set[str] | None = None,
    min_length: int = 2,
    max_length: int = 50,
) -> bool:
    """Validate an English single-word or phrase tag candidate."""
    cleaned = tag.strip()
    if not _has_valid_english_surface(cleaned, min_length, max_length):
        return False

    words = cleaned.lower().split()
    if not words:
        return False

    active_stopwords = stopwords or set()
    if len(words) == 1:
        word = words[0]
        return not (word in active_stopwords or NUMBER_ONLY_PATTERN.fullmatch(word))

    # Reject multi-word phrases bounded by stopwords/reporting verbs or composed solely of stopwords/numbers/fragments
    if words[0] in active_stopwords or words[-1] in active_stopwords:
        return False
    return not all(
        word in active_stopwords or NUMBER_ONLY_PATTERN.fullmatch(word) or URL_HTML_FRAGMENTS_PATTERN.fullmatch(word)
        for word in words
    )


def canonical_tag(tag: str) -> str:
    """Return the spelling a tag is stored under: NFKC, and lowercase when it is ASCII only."""
    normalized = unicodedata.normalize("NFKC", tag)
    return normalized.lower() if normalized.isascii() else normalized


def clean_noun_phrase(phrase: str) -> str:
    """
    Clean a noun phrase by removing trailing particles and verb endings.

    This is used to post-process noun phrases extracted by GiNZA or other
    methods that may include trailing grammatical elements.

    Args:
        phrase: The noun phrase to clean

    Returns:
        Cleaned noun phrase with trailing particles/verbs removed
    """
    phrase = phrase.strip()

    if not phrase:
        return phrase

    # Remove trailing particles
    phrase = PARTICLE_ENDINGS_PATTERN.sub("", phrase)

    # Remove verb/auxiliary verb endings
    phrase = VERB_ENDINGS_PATTERN.sub("", phrase)

    return phrase.strip()
