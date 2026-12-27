"""Repetition detection utility for LLM-generated text."""

import logging
import math
import re
from dataclasses import dataclass

logger = logging.getLogger(__name__)


@dataclass(frozen=True)
class _RepetitionRule:
    pattern: str
    weight: float
    label: str
    flags: int = 0


_REPETITION_RULES: tuple[_RepetitionRule, ...] = (
    _RepetitionRule(r"\b(\w+)(?:\s+\1){2,}\b", 0.2, "Word repetition", re.IGNORECASE),
)

_COMMON_SHORT_WORDS = frozenset(
    {"the", "and", "or", "but", "in", "on", "at", "to", "for", "of", "with"}
)
_MIN_TEXT_LENGTH = 10
_MIN_URL_REPETITIONS = 3
_HTTP_PREFIX = "http://"
_HTTPS_PREFIX = "https://"
_CITATION_MARKER_RE = re.compile(r"\[\d+\]")
_HTML_TAG_START_RE = re.compile(r"</?\w+")
_WS_RE = re.compile(r"\s*")
_WORD_RUN_RE = re.compile(r"\w+")
_PROBE_CHARS = 14
# Three copies, where the last item of a JSON list lacks the separator.
_MIN_CONSECUTIVE_UNITS = 2.5
# Wider than any indentation of recap JSON, which nests three levels deep.
_MIN_CONSECUTIVE_CHARS = 40
_MAX_UNIT_CHARS = 2000


def _is_url_token(token: str) -> bool:
    """Return True if token starts with http(s):// followed by at least one char."""
    if token.startswith(_HTTP_PREFIX):
        return len(token) > len(_HTTP_PREFIX)
    if token.startswith(_HTTPS_PREFIX):
        return len(token) > len(_HTTPS_PREFIX)
    return False


def _find_repeated_urls(text: str) -> list[str]:
    """Find ``(https?://[^\\s]+)(?:\\s+\\1){2,}`` matches in linear time."""
    if _HTTP_PREFIX not in text and _HTTPS_PREFIX not in text:
        return []
    tokens = re.findall(r"\S+", text)
    count = len(tokens)
    if count < _MIN_URL_REPETITIONS:
        return []

    matches: list[str] = []
    idx = 0
    offset = 0
    while idx + 2 < count:
        candidate = tokens[idx + 1]
        head = tokens[idx][offset:] if offset else tokens[idx]
        if (
            _is_url_token(candidate)
            and head.endswith(candidate)
            and tokens[idx + 2].startswith(candidate)
        ):
            matches.append(candidate)
            end_idx = idx + 2
            while end_idx < count and tokens[end_idx] == candidate:
                end_idx += 1
            if end_idx < count and tokens[end_idx].startswith(candidate):
                idx = end_idx
                offset = len(candidate)
            else:
                idx = end_idx
                offset = 0
            continue
        idx += 1
        offset = 0
    return matches


def _skip_ws(text: str, pos: int) -> int:
    match = _WS_RE.match(text, pos)
    return match.end() if match is not None else pos


def _find_repeated_html_tags(text: str) -> list[str]:
    """Find ``(</?\\w+[^>]*>)(?:\\s*\\1){2,}`` matches in linear time."""
    if "<" not in text or ">" not in text:
        return []
    matches: list[str] = []
    prev_gt = -1
    gt = text.find(">")
    while gt != -1:
        cur = _skip_ws(text, gt + 1)
        gt2 = text.find(">", cur)
        if gt2 == -1:
            break
        # A tag has no internal '>', so gt2 fixes its only possible start.
        expected_pos = gt - (gt2 - cur)
        if (
            expected_pos > prev_gt
            and text[expected_pos] == "<"
            and _HTML_TAG_START_RE.match(text, expected_pos) is not None
        ):
            tag_len = gt2 - cur + 1
            tag = text[expected_pos : gt + 1]
            if text[cur : gt2 + 1] == tag:
                cur3 = _skip_ws(text, gt2 + 1)
                gt3 = text.find(">", cur3)
                if (
                    gt3 != -1
                    and gt3 - cur3 + 1 == tag_len
                    and text[cur3 : gt3 + 1] == tag
                ):
                    matches.append(tag)
                    end_gt = gt3
                    while True:
                        nxt = _skip_ws(text, end_gt + 1)
                        nxt_gt = text.find(">", nxt)
                        if (
                            nxt_gt != -1
                            and nxt_gt - nxt + 1 == tag_len
                            and text[nxt : nxt_gt + 1] == tag
                        ):
                            end_gt = nxt_gt
                        else:
                            break
                    prev_gt = end_gt
                    gt = text.find(">", end_gt + 1)
                    continue
        prev_gt = gt
        gt = gt2
    return matches


def _find_repeated_attributes(text: str) -> list[str]:
    """Find ``(\\w+=\"[^\"]*\")(?:\\s*\\1){2,}`` matches in linear time."""
    if '="' not in text:
        return []
    matches: list[str] = []
    eq = text.find('="')
    while eq != -1:
        close_q = text.find('"', eq + 2)
        if close_q == -1:
            break
        cur = _skip_ws(text, close_q + 1)
        word_match = _WORD_RUN_RE.match(text, cur)
        if word_match is not None:
            word_end = word_match.end()
            if text[word_end : word_end + 2] == '="':
                close_q2 = text.find('"', word_end + 2)
                pos = eq - (word_end - cur)
                if (
                    close_q2 != -1
                    and close_q2 - word_end == close_q - eq
                    and pos >= 0
                    and text[pos : close_q + 1] == text[cur : close_q2 + 1]
                ):
                    attr = text[pos : close_q + 1]
                    attr_len = len(attr)
                    cur3 = _skip_ws(text, close_q2 + 1)
                    if text.startswith(attr, cur3):
                        matches.append(attr)
                        end = cur3 + attr_len
                        while True:
                            nxt = _skip_ws(text, end)
                            if not text.startswith(attr, nxt):
                                break
                            end = nxt + attr_len
                        eq = text.find('="', end)
                        continue
        eq = text.find('="', eq + 2)
    return matches


def _find_consecutive_unit(text: str) -> str | None:
    """Return a unit that ``text`` repeats with nothing in between, in linear time."""
    last_seen: dict[str, int] = {}
    for start in range(len(text) - _PROBE_CHARS + 1):
        probe = text[start : start + _PROBE_CHARS]
        previous = last_seen.get(probe)
        last_seen[probe] = start
        if previous is None or start - previous > _MAX_UNIT_CHARS:
            continue
        unit = text[previous:start]
        span = max(_MIN_CONSECUTIVE_CHARS, int(len(unit) * _MIN_CONSECUTIVE_UNITS))
        if text.startswith((unit * math.ceil(span / len(unit)))[:span], previous):
            return unit
    return None


def _apply_rule(
    text: str,
    rule: _RepetitionRule,
    scores: list[float],
    patterns: list[str],
) -> None:
    matches = re.findall(rule.pattern, text, rule.flags)
    if matches:
        scores.append(min(1.0, len(matches) * rule.weight))
        patterns.append(f"{rule.label}: {len(matches)} patterns found")
        logger.debug("%s detected: %s", rule.label, matches[:5])


def detect_repetition(
    text: str, threshold: float = 0.3
) -> tuple[bool, float, list[str]]:
    """
    Detect repetitive patterns in text.

    Args:
        text: Text to analyze
        threshold: Repetition score threshold (0.0-1.0). If score >= threshold, repetition is detected.

    Returns:
        Tuple of (has_repetition: bool, score: float, patterns: list[str])
        - has_repetition: True if repetition is detected
        - score: Repetition score (0.0-1.0), higher means more repetition
        - patterns: List of detected repetitive patterns
    """
    if not text or len(text.strip()) < _MIN_TEXT_LENGTH:
        return False, 0.0, []

    patterns: list[str] = []
    scores: list[float] = []

    for rule in _REPETITION_RULES:
        _apply_rule(text, rule, scores, patterns)

    html_matches = _find_repeated_html_tags(text)
    if html_matches:
        scores.append(min(1.0, len(html_matches) * 0.3))
        patterns.append(f"HTML tag repetition: {len(html_matches)} patterns found")
        logger.debug("HTML tag repetition detected: %s", html_matches[:5])

    attr_matches = _find_repeated_attributes(text)
    if attr_matches:
        scores.append(min(1.0, len(attr_matches) * 0.25))
        patterns.append(f"Attribute repetition: {len(attr_matches)} patterns found")
        logger.debug("Attribute repetition detected: %s", attr_matches[:5])

    # Short string repetition excluding common stopwords
    short_matches = re.findall(r"([^\s]{1,10})(?:\s+\1){2,}", text)
    if short_matches:
        filtered_matches = [
            m for m in short_matches if m.lower() not in _COMMON_SHORT_WORDS
        ]
        if filtered_matches:
            scores.append(min(1.0, len(filtered_matches) * 0.15))
            patterns.append(
                f"Short string repetition: {len(filtered_matches)} patterns found"
            )
            logger.debug("Short string repetition detected: %s", filtered_matches[:5])

    url_matches = _find_repeated_urls(text)
    if url_matches:
        scores.append(min(1.0, len(url_matches) * 0.3))
        patterns.append(f"URL repetition: {len(url_matches)} patterns found")
        logger.debug("URL repetition detected: %s", url_matches[:3])

    char_matches = re.findall(r"(.)\1{3,}", text)
    if char_matches:
        scores.append(min(1.0, len(char_matches) * 0.1))
        patterns.append(f"Character repetition: {len(char_matches)} patterns found")

    if not scores:
        return False, 0.0, []

    # Use maximum score rather than average (if any pattern is severe, flag it)
    return _judge(text, max(scores), threshold, patterns)


def _judge(
    text: str, score: float, threshold: float, patterns: list[str]
) -> tuple[bool, float, list[str]]:
    has_repetition = score >= threshold

    if has_repetition:
        logger.warning(
            "Repetition detected in text",
            extra={
                "score": score,
                "threshold": threshold,
                "patterns": patterns,
                "text_preview": text[:200],
            },
        )

    return has_repetition, score, patterns


def detect_repetition_ignoring_layout(
    text: str, threshold: float = 0.3
) -> tuple[bool, float, list[str]]:
    """
    Detect repetition in text that is indented, such as pretty-printed JSON.

    Indentation never counts. Any unit repeated back to back does, from a single
    character to a whole JSON string, and so does whitespace that fills the output.
    Arguments and return value are those of ``detect_repetition``.
    """
    for candidate in (text, _CITATION_MARKER_RE.sub("", text)):
        unit = _find_consecutive_unit(candidate)
        if unit is not None:
            return _judge(
                text, 1.0, threshold, [f"Consecutive repetition: {unit[:40]!r}"]
            )
    return detect_repetition(" ".join(text.split()), threshold)


def has_severe_repetition(text: str, threshold: float = 0.3) -> bool:
    """
    Quick check if text has severe repetition.

    Args:
        text: Text to check
        threshold: Repetition score threshold

    Returns:
        True if repetition is detected
    """
    has_rep, _, _ = detect_repetition(text, threshold)
    return has_rep
