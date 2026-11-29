"""Sentence boundaries keep quoted speech whole."""

from __future__ import annotations

from acolyte.domain.compressed_evidence import split_sentences


def _texts(body: str) -> list[str]:
    return [t for t, _ in split_sentences(body)]


def test_japanese_terminator_inside_a_closing_bracket_does_not_split() -> None:
    assert _texts("「値上げは避けられない。」と社長は語った。次の文です。") == [
        "「値上げは避けられない。」と社長は語った。",
        "次の文です。",
    ]


def test_japanese_terminator_before_closing_paren_does_not_split() -> None:
    assert _texts("会社は発表した（詳細は後日。）続報を待つ。") == ["会社は発表した（詳細は後日。）続報を待つ。"]


def test_english_sentence_before_an_opening_quote_splits() -> None:
    assert _texts('The minister said. "Policy will change." Markets fell.') == [
        "The minister said.",
        '"Policy will change."',
        "Markets fell.",
    ]


def test_english_terminator_followed_by_closing_quote_then_capital_splits() -> None:
    assert _texts('He called it "done." Markets fell.') == ['He called it "done."', "Markets fell."]


def test_plain_boundaries_still_split() -> None:
    assert _texts("First one。Second one！Third one？") == ["First one。", "Second one！", "Third one？"]
    assert _texts("Revenue was 3.14% higher. Costs fell.") == ["Revenue was 3.14% higher.", "Costs fell."]
