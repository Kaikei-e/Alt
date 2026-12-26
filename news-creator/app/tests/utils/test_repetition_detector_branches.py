"""Branch coverage tests for detect_repetition patterns."""

from __future__ import annotations

import time
from collections.abc import Callable

import pytest

from news_creator.utils.repetition_detector import (
    detect_repetition,
    detect_repetition_ignoring_layout,
)

ADVERSARIAL_REPETITIONS = 50_000
MAX_ADVERSARIAL_SECONDS = 2.0

REPETITION_THRESHOLD = 0.3


def test_detect_repetition_all_pattern_types() -> None:
    has_rep, score, patterns = detect_repetition("short")
    assert has_rep is False
    assert score == 0.0
    assert patterns == []

    has_html, _, html_patterns = detect_repetition("<div> <div> <div> content")
    assert has_html is True
    assert any("HTML tag repetition" in p for p in html_patterns)

    has_attr, _, attr_patterns = detect_repetition(
        'id="box" id="box" id="box" src="x" src="x" src="x"'
    )
    assert has_attr is True
    assert any("Attribute repetition" in p for p in attr_patterns)

    has_url, _, url_patterns = detect_repetition(
        "https://example.com https://example.com https://example.com"
    )
    assert has_url is True
    assert any("URL repetition" in p for p in url_patterns)

    has_common, common_score, common_patterns = detect_repetition(
        "the the the extra padding text"
    )
    assert has_common is False
    assert common_score < REPETITION_THRESHOLD
    assert not any("Short string repetition" in p for p in common_patterns)


@pytest.mark.parametrize(
    ("text", "expected"),
    [
        ("", (False, 0.0, [])),
        ("   ", (False, 0.0, [])),
        ("short", (False, 0.0, [])),
        (
            "https://example.com https://example.com https://example.com",
            (True, 0.3, ["URL repetition: 1 patterns found"]),
        ),
        (
            "http://example.com http://example.com http://example.com",
            (True, 0.3, ["URL repetition: 1 patterns found"]),
        ),
        ("http://a http://a", (False, 0.0, [])),
        (
            "http:// http:// http://",
            (True, 0.15, ["Short string repetition: 1 patterns found"]),
        ),
        (
            "https:// https:// https://",
            (True, 0.15, ["Short string repetition: 1 patterns found"]),
        ),
        (
            "http://a  http://a\nhttp://a\thttp://a",
            (
                True,
                0.3,
                [
                    "Short string repetition: 1 patterns found",
                    "URL repetition: 1 patterns found",
                ],
            ),
        ),
        (
            "http://a http://a http://a http://b http://b http://b",
            (
                True,
                0.6,
                [
                    "Short string repetition: 2 patterns found",
                    "URL repetition: 2 patterns found",
                ],
            ),
        ),
        (
            "prefixhttp://a http://a http://a",
            (
                True,
                0.3,
                [
                    "Short string repetition: 1 patterns found",
                    "URL repetition: 1 patterns found",
                ],
            ),
        ),
        (
            "prefixhttp://example-a http://example-a http://example-a",
            (True, 0.3, ["URL repetition: 1 patterns found"]),
        ),
        (
            "http://a http://a http://ahttp://b http://b http://b",
            (
                True,
                0.6,
                [
                    "Short string repetition: 2 patterns found",
                    "URL repetition: 2 patterns found",
                ],
            ),
        ),
        (
            "http://a http://a http://afoo",
            (
                True,
                0.3,
                [
                    "Short string repetition: 1 patterns found",
                    "URL repetition: 1 patterns found",
                ],
            ),
        ),
        (
            "http://日本語.jp/パス http://日本語.jp/パス http://日本語.jp/パス",
            (True, 0.3, ["URL repetition: 1 patterns found"]),
        ),
        ("http://" * 50, (False, 0.0, [])),
        (
            "http://a\nhttp://a\nhttp://a extra",
            (
                True,
                0.3,
                [
                    "Short string repetition: 1 patterns found",
                    "URL repetition: 1 patterns found",
                ],
            ),
        ),
    ],
)
def test_detect_repetition_url_characterization(
    text: str, expected: tuple[bool, float, list[str]]
) -> None:
    """Pin current detect_repetition output across ordinary, edge, and URL inputs."""
    assert detect_repetition(text, threshold=0.1) == expected


def test_detect_repetition_url_linear_on_adversarial_input() -> None:
    """Adversarial repeated 'http://' prefixes must complete in linear time."""
    payload = "http://" * ADVERSARIAL_REPETITIONS
    start = time.perf_counter()
    result = detect_repetition(payload)
    elapsed = time.perf_counter() - start

    assert result == (False, 0.0, [])
    assert elapsed < MAX_ADVERSARIAL_SECONDS


def _min_elapsed(fn: Callable[[str], object], payload: str, repeats: int = 1) -> float:
    best = float("inf")
    for _ in range(3):
        start = time.perf_counter()
        for _ in range(repeats):
            fn(payload)
        best = min(best, time.perf_counter() - start)
    return best


@pytest.mark.parametrize(
    "factory",
    [
        lambda n: "a" * n,
        lambda n: "あいうえおかきくけこ" * (n // 10),
        lambda n: "<" + "a" * (n - 1),
        lambda n: "<a" * (n // 2),
        lambda n: 'a="' + "x" * n,
    ],
)
def test_detect_repetition_scales_linearly_on_long_unspaced_inputs(
    factory: Callable[[int], str],
) -> None:
    """Comparing 8*f(n) with f(8n) is ~1x for linear time and ~8x for quadratic time."""
    n = 2_500
    small_payload = factory(n)
    large_payload = factory(n * 8)

    t_small_x8 = _min_elapsed(detect_repetition, small_payload, repeats=8)
    t_large = _min_elapsed(detect_repetition, large_payload, repeats=1)

    assert t_large < 3.5 * t_small_x8


def test_detect_repetition_html_and_attr_edge_cases() -> None:
    """Pin tricky overlap and prefix cases for HTML tag and attribute repetition."""
    assert detect_repetition('aaa="x" a="x" a="x"', threshold=0.1) == (
        True,
        0.25,
        [
            "Attribute repetition: 1 patterns found",
            "Short string repetition: 1 patterns found",
        ],
    )
    assert detect_repetition('x="a="1" a="1" a="1"', threshold=0.1) == (
        True,
        0.25,
        [
            "Attribute repetition: 1 patterns found",
            "Short string repetition: 1 patterns found",
        ],
    )
    assert detect_repetition('ab="1"ab="1"ab="1"', threshold=0.1) == (
        True,
        0.25,
        ["Attribute repetition: 1 patterns found"],
    )
    assert detect_repetition("<a<b > <b > <b >", threshold=0.1) == (
        True,
        0.3,
        ["HTML tag repetition: 1 patterns found"],
    )
    assert detect_repetition("<a><a><x><a><a><a>", threshold=0.1) == (
        True,
        0.3,
        ["HTML tag repetition: 1 patterns found"],
    )
    assert detect_repetition("<a><b><b><b>", threshold=0.1) == (
        True,
        0.3,
        ["HTML tag repetition: 1 patterns found"],
    )


def test_ignoring_layout_is_linear_on_distant_copies() -> None:
    """A long passage that appears twice must not cost a comparison per position."""
    passage = "".join(
        f"企業{chr(0x4E00 + i)}は新製品を発表した。\n"
        for i in range(ADVERSARIAL_REPETITIONS // 5)
    )
    start = time.perf_counter()
    result = detect_repetition_ignoring_layout(passage * 2)
    elapsed = time.perf_counter() - start

    assert result == (False, 0.0, [])
    assert elapsed < MAX_ADVERSARIAL_SECONDS
