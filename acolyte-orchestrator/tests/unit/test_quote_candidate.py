"""Deterministic candidate filter for quotes (synthetic text only)."""

from __future__ import annotations

import pytest

from acolyte.domain.quote_candidate import QuoteCandidatePolicy, is_quotable, is_quotable_as_fallback

POLICY = QuoteCandidatePolicy(
    max_chars=200, max_symbol_ratio=0.2, preamble_max_chars=40, min_chars=8, fallback_min_chars=20
)


@pytest.mark.parametrize(
    "sentence",
    [
        "…the company announced a new product in 2026 for the market.",
        "...the company announced a new product in 2026 for the market.",
        "the company announced a new product in 2026 for the market…",
        "the company announced a new product in 2026 for the market...",
        "the company announced a new product in 2026 for the market‥",
    ],
)
def test_ellipsis_at_either_end_is_dropped(sentence: str) -> None:
    assert not is_quotable(sentence, POLICY)


def test_html_fragments_are_dropped() -> None:
    assert not is_quotable('<img src="https://example.com/a.png" alt="Example Corp 2026">', POLICY)
    assert not is_quotable("Example Corp 2026 results &nbsp; are out", POLICY)


def test_symbol_heavy_sentence_is_dropped() -> None:
    assert not is_quotable("https://example.com/a/b/c?x=1&y=2 = {}", POLICY)


@pytest.mark.parametrize(
    "fragment",
    [
        "それでは、具体的な事例を紹介する前に、",
        "ツイート",
        "シェア",
        "プロフィール",
        "Share on Example Social",
        "Home > News > Politics",
    ],
)
def test_short_unterminated_fragments_are_dropped(fragment: str) -> None:
    assert not is_quotable(fragment, POLICY)


def test_short_boilerplate_in_brackets_without_terminator_is_dropped() -> None:
    assert not is_quotable("（写真はイメージ", POLICY)


@pytest.mark.parametrize(
    "sentence",
    [
        "Example銀行は金利を据え置いた。",
        "政府は補正予算案を閣議決定した。",
        "首相は会見で辞任を否定した。",
        "The company cut its forecast.",
        "The court rejected the appeal.",
        "市場は大きく下落した！",
        "「値上げは避けられない」と社長は語った。",
    ],
)
def test_short_terminated_sentences_are_kept(sentence: str) -> None:
    assert is_quotable(sentence, POLICY)


def test_short_unterminated_text_with_a_digit_and_words_is_kept() -> None:
    assert is_quotable("2026年3月に新製品を発表", POLICY)
    assert is_quotable("Revenue 120 million", POLICY)


@pytest.mark.parametrize(
    "line",
    [
        "2026年11月30日 10時00分",
        "2026/11/30 10:00",
        "2026-11-30",
        "Nov. 30, 2026",
        "© 2026 Example Media",
        "(c) 2026 Example Media Inc.",
        "Copyright text. All rights reserved.",
        "本記事の無断転載を禁じます。",
    ],
)
def test_datelines_and_copyright_lines_are_dropped(line: str) -> None:
    assert not is_quotable(line, POLICY)


@pytest.mark.parametrize("sentence", ["こんにちは。", "短い。", "はい。", "OK."])
def test_one_word_sentences_and_greetings_are_dropped(sentence: str) -> None:
    assert not is_quotable(sentence, POLICY)


def test_minimum_length_counts_characters_that_are_not_punctuation() -> None:
    assert not is_quotable("あいうえおかき。。。。。。。", POLICY)
    assert is_quotable("あいうえおかきく。", POLICY)


def test_fallback_threshold_is_stricter_and_separate() -> None:
    assert is_quotable("まずは背景から見ていこう。", POLICY)
    assert not is_quotable_as_fallback("まずは背景から見ていこう。", POLICY)
    assert is_quotable_as_fallback("The court rejected the appeal in 2026.", POLICY)


def test_known_limitation_unterminated_headlines_and_list_items_are_dropped() -> None:
    assert not is_quotable("次期総裁にサンプル氏を指名", POLICY)
    assert not is_quotable("Example Bank holds rates steady", POLICY)


def test_long_unterminated_sentence_is_kept() -> None:
    sentence = "the committee reviewed the proposal and agreed to continue discussing the details next month"
    assert len(sentence) > POLICY.preamble_max_chars
    assert is_quotable(sentence, POLICY)


def test_sentence_longer_than_the_cap_is_dropped_not_truncated() -> None:
    assert not is_quotable("Example Corp " + "word " * 100, POLICY)
