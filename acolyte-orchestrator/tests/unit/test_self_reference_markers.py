"""Model self-reference: the only wording that rejects a paragraph outright."""

from __future__ import annotations

import pytest

from acolyte.domain.report_quality import SELF_REFERENCE_MARKERS, find_self_reference_markers


@pytest.mark.parametrize("marker", SELF_REFERENCE_MARKERS)
def test_every_self_reference_marker_is_found(marker: str) -> None:
    assert find_self_reference_markers(f"前置きの文である。{marker}。後続の文である。") == [marker]


@pytest.mark.parametrize(
    "sentence",
    [
        "警察から提供された情報によると、Example県の被害は拡大している。[S1]",
        "両社は全く無関係だと説明した。[S1]",
        "利用者はアカウントを作成できませんでした。[S1]",
        "運営側は具体的な情報がありませんと述べた。[S1]",
        "一般的な知識として知られる手順である。[S1]",
    ],
)
def test_legitimate_prose_that_shares_a_phrase_with_the_wider_lists_is_not_self_reference(sentence: str) -> None:
    assert find_self_reference_markers(sentence) == []


@pytest.mark.parametrize(
    "text",
    [
        "担当者は「執筆は不可能です」と答えた。",
        "担当者は『データを提供してください』と求めた。",
        '資料は（原文: "As an AI model, I cannot..."）と述べている。',
    ],
)
def test_a_marker_inside_a_quote_or_an_original_annotation_is_ignored(text: str) -> None:
    assert find_self_reference_markers(text) == []


def test_english_markers_are_case_insensitive() -> None:
    assert find_self_reference_markers("as an ai assistant I will not write this.") == ["As an AI"]
