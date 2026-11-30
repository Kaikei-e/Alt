"""Deterministic synthesis helpers: conclusion integration, ES input, subject, annotations."""

from __future__ import annotations

import pytest

from acolyte.domain.claim_synthesis import (
    build_synthesis_claims,
    derive_source_claim_ids,
    group_analysis_claims,
    select_summary_claims,
)
from acolyte.domain.original_annotation import normalize_original_annotations
from acolyte.domain.report_subject import derive_subject

SUBJECT_MAX = 40
PAIR = 2
GROUP_MAX = 3
QUOTE_MAX = 40


def _analysis(n: int, eids: list[str] | None = None, numeric: list[str] | None = None) -> dict:
    return {
        "claim_id": f"analysis-{n}",
        "claim": f"Analysis finding {n}.",
        "claim_type": "factual",
        "evidence_ids": eids or [f"e{n}"],
        "supporting_quotes": [f"quote {n}"],
        "quote_source_ids": [(eids or [f"e{n}"])[0]],
        "numeric_facts": numeric or [],
        "novelty_against": [],
        "must_cite": True,
    }


def test_group_analysis_claims_pairs_and_triples_with_each_claim_used_once() -> None:
    accepted = [_analysis(i) for i in range(1, 6)]

    result = group_analysis_claims(accepted, section_key="conclusion", max_claims=5)

    sizes = [len(c["source_claim_ids"]) for c in result]
    assert sizes == [3, 2]
    flat = [cid for c in result for cid in c["source_claim_ids"]]
    assert flat == [f"analysis-{i}" for i in range(1, 6)]
    assert [c["claim_id"] for c in result] == [
        "conclusion-analysis-1+analysis-2+analysis-3",
        "conclusion-analysis-4+analysis-5",
    ]
    assert all(c["claim_origin"] == "grouped" for c in result)


def test_group_analysis_claims_merges_evidence_without_duplicates() -> None:
    accepted = [_analysis(1, ["e1", "e2"]), _analysis(2, ["e2", "e3"])]

    [merged] = group_analysis_claims(accepted, section_key="conclusion", max_claims=5)

    assert merged["evidence_ids"] == ["e1", "e2", "e3"]
    assert merged["claim_type"] == "synthesis"
    assert merged["must_cite"] is True
    assert "Analysis finding 1." in merged["claim"]
    assert "Analysis finding 2." in merged["claim"]


def test_group_analysis_claims_respects_max_claims() -> None:
    accepted = [_analysis(i) for i in range(1, 8)]

    result = group_analysis_claims(accepted, section_key="conclusion", max_claims=2)

    assert len(result) == PAIR
    assert all(len(c["source_claim_ids"]) <= GROUP_MAX for c in result)


def test_single_accepted_analysis_claim_yields_one_claim() -> None:
    result = group_analysis_claims([_analysis(1)], section_key="conclusion", max_claims=5)

    assert len(result) == 1
    assert result[0]["source_claim_ids"] == ["analysis-1"]


def test_no_accepted_claims_yields_nothing() -> None:
    assert group_analysis_claims([], section_key="conclusion", max_claims=5) == []


def test_planned_claims_with_two_accepted_sources_are_kept() -> None:
    accepted = [_analysis(1), _analysis(2), _analysis(3)]
    planned = [
        {"claim_id": "conclusion-1", "claim": "Integrated view", "source_claim_ids": ["analysis-1", "analysis-2"]},
    ]

    result = build_synthesis_claims(planned, accepted, section_key="conclusion", max_claims=5)

    assert [c["claim_id"] for c in result] == ["conclusion-analysis-1+analysis-2"]
    assert result[0]["claim_origin"] == "planned"
    assert result[0]["claim"] == "Integrated view"
    assert result[0]["evidence_ids"] == ["e1", "e2"]
    assert result[0]["source_claim_ids"] == ["analysis-1", "analysis-2"]


def test_planned_claim_loses_unaccepted_sources_and_is_dropped_below_two() -> None:
    accepted = [_analysis(1), _analysis(3)]
    planned = [
        {"claim_id": "conclusion-1", "claim": "Needs 1 and 2", "source_claim_ids": ["analysis-1", "analysis-2"]},
        {"claim_id": "conclusion-2", "claim": "Needs 1 and 3", "source_claim_ids": ["analysis-1", "analysis-3"]},
    ]

    result = build_synthesis_claims(planned, accepted, section_key="conclusion", max_claims=5)

    assert [c["claim_id"] for c in result] == ["conclusion-analysis-1+analysis-3"]


def test_each_analysis_claim_feeds_at_most_one_conclusion_claim() -> None:
    accepted = [_analysis(i) for i in range(1, 5)]
    planned = [
        {"claim_id": "conclusion-1", "claim": "A", "source_claim_ids": ["analysis-1", "analysis-2"]},
        {"claim_id": "conclusion-2", "claim": "B", "source_claim_ids": ["analysis-2", "analysis-3", "analysis-4"]},
    ]

    result = build_synthesis_claims(planned, accepted, section_key="conclusion", max_claims=5)

    assert [c["source_claim_ids"] for c in result] == [
        ["analysis-1", "analysis-2"],
        ["analysis-3", "analysis-4"],
    ]


def test_falls_back_to_grouping_when_no_planned_claim_qualifies() -> None:
    accepted = [_analysis(1), _analysis(2), _analysis(3)]
    planned = [{"claim_id": "conclusion-1", "claim": "A", "source_claim_ids": ["analysis-9"]}]

    result = build_synthesis_claims(planned, accepted, section_key="conclusion", max_claims=5)

    assert [c["claim_id"] for c in result] == ["conclusion-analysis-1+analysis-2+analysis-3"]
    assert result[0]["source_claim_ids"] == ["analysis-1", "analysis-2", "analysis-3"]


def test_derive_source_claim_ids_prefers_declared_ids() -> None:
    analysis = [_analysis(1), _analysis(2), _analysis(3)]
    claim = {"evidence_ids": ["e3"], "source_claim_ids": ["analysis-1", "analysis-2", "ghost"]}

    assert derive_source_claim_ids(claim, analysis) == ["analysis-1", "analysis-2"]


def test_derive_source_claim_ids_falls_back_to_evidence_ownership() -> None:
    analysis = [_analysis(1), _analysis(2), _analysis(3)]
    claim = {"evidence_ids": ["e3", "e1"], "source_claim_ids": []}

    assert derive_source_claim_ids(claim, analysis) == ["analysis-1", "analysis-3"]


def test_derive_source_claim_ids_handles_several_owners_of_one_source() -> None:
    analysis = [_analysis(1, ["shared"]), _analysis(2, ["shared"]), _analysis(3, ["other"])]
    claim = {"evidence_ids": ["shared"], "source_claim_ids": []}

    assert derive_source_claim_ids(claim, analysis) == ["analysis-1", "analysis-2"]


def test_select_summary_claims_spreads_across_sections_and_prefers_numeric() -> None:
    first = [_analysis(1), _analysis(2, numeric=["42%"]), _analysis(3)]
    second = [_analysis(4), _analysis(5)]

    result = select_summary_claims([first, second], limit=3)

    ids = [c["claim_id"] for c in result]
    assert ids == ["analysis-2", "analysis-4", "analysis-1"]


def test_select_summary_claims_returns_all_below_limit() -> None:
    assert len(select_summary_claims([[_analysis(1)], [_analysis(2)]], limit=8)) == PAIR


@pytest.mark.parametrize(
    ("request_text", "expected"),
    [
        (
            "半導体の輸出規制について、今日（2026年11月30日）を起点にして、直近の動向を整理してください",
            "半導体の輸出規制",
        ),
        (
            "今日（2026年11月30日）を起点にして、再生可能エネルギーの蓄電池市場についてまとめてください",
            "再生可能エネルギーの蓄電池市場",
        ),
        ("2026年11月30日時点での国内EV充電網の整備状況に関して教えて", "国内EV充電網の整備状況"),
        ("2026年11月の半導体市場に関する分析をお願いします", "半導体市場"),
        ("直近の洋上風力発電の入札動向をまとめて、", "洋上風力発電の入札動向"),
        ("直近1週間の宇宙ビジネスの資金調達について教えてください", "宇宙ビジネスの資金調達"),
        ("最近のAI規制をめぐる各国の動き", "AI規制"),
        ("Aの市場を分析して", "Aの市場"),
        ("Please summarize recent battery recycling policy", "recent battery recycling policy"),
        ("Tell me about solid-state batteries", "solid-state batteries"),
        ("2026年の世界経済見通し", "2026年の世界経済見通し"),
        ("Q2 2026 semiconductor outlook", "Q2 2026 semiconductor outlook"),
        ("Rust", "Rust"),
        ("半導体", "半導体"),
    ],
)
def test_subject_is_the_topic_noun_phrase(request_text: str, expected: str) -> None:
    assert derive_subject(request_text, max_chars=SUBJECT_MAX) == expected


@pytest.mark.parametrize(
    "request_text",
    [
        "海外の電池リサイクル政策が変わっているか",
        "既存の流れから、憶測はせずに事実やライターの予測を引用しつつ",
        "中東情勢と原油価格の関係を、過去1か月のニュースから",
        "株価の動きを確認するため",
        "どうなっていますか",
        "まとめてください",
        "教えてください",
        "いい感じにまとめて",
        "What is happening with battery recycling?",
        "量子コンピュータの誤り訂正技術とその産業応用と国内外の研究開発動向と今後の課題の網羅的な整理",
        "",
    ],
)
def test_subject_is_empty_when_no_clean_noun_phrase_can_be_derived(request_text: str) -> None:
    assert derive_subject(request_text, max_chars=SUBJECT_MAX) == ""


def test_original_annotation_is_cut_at_word_boundary() -> None:
    body = '概要である。（原文: "The committee announced a new framework for review of all pending applications"）[S5]'

    out = normalize_original_annotations(body, max_chars=QUOTE_MAX)

    inner = out.split('（原文: "')[1].split('"）')[0]
    assert len(inner.removesuffix("…")) <= QUOTE_MAX
    assert inner.endswith("…")
    assert not inner.removesuffix("…").endswith("applic")
    assert out.endswith("）[S5]")


def test_original_annotation_short_quote_is_untouched() -> None:
    body = '概要である。（原文: "Short quote"）[S5]'

    assert normalize_original_annotations(body, max_chars=QUOTE_MAX) == body


def test_original_annotation_accepts_fullwidth_colon_and_curly_quotes() -> None:
    body = "概要。（原文：“Short quote”）[S5]"

    assert normalize_original_annotations(body, max_chars=QUOTE_MAX) == '概要。（原文: "Short quote"）[S5]'


def test_original_annotation_ignores_a_space_before_half_the_limit() -> None:
    body = '概要。（原文: "A committeeannouncedanewframeworkforreviewofallpendingapplications"）[S5]'

    out = normalize_original_annotations(body, max_chars=QUOTE_MAX)

    inner = out.split('（原文: "')[1].split('"）')[0]
    assert inner != "A…"
    assert len(inner.removesuffix("…")) == QUOTE_MAX
