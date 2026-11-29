"""Deterministic critic remediation: which finding drops a claim, rewrites once, or only warns."""

from __future__ import annotations

from acolyte.domain.critic_remediation import Assessment, ParagraphInput, assess_paragraphs

_ROLES = {"summary": "executive_summary", "analysis": "analysis", "conclusion": "conclusion"}
_ALPHA = "Example県は2024年度に新しい防災計画を公表し、避難所の数を二倍にする方針を示した。"
_BRAVO = "Example市Bは同じ年に交通網の整備費として三百億円を計上し、鉄道の延伸を優先すると発表した。"
_CHARLIE = "Example市Cは港湾の再開発に着手し、物流拠点の機能を西側の埠頭へ移す工程を公開している。"
_DELTA = "Example市Dは半導体企業の誘致に向けて補助金制度を拡充し、工場用地の造成も並行して進める。"
_ECHO = "Example市Eは冬季の除雪体制を見直し、委託業者との契約を複数年の方式へ切り替えると説明した。"
_ALPHA_CITED = _ALPHA[:-1] + "[S1]。"
_SUMMARY = "summary-summary"


def _para(section: str, claim_id: str, body: str) -> ParagraphInput:
    return ParagraphInput(section=section, claim_id=claim_id, body=body)


def _assess(
    paragraphs: list[ParagraphInput], *, rewritten: frozenset[tuple[str, str]] = frozenset(), can_rewrite: bool = True
) -> Assessment:
    return assess_paragraphs(paragraphs, roles=_ROLES, rewritten=rewritten, can_rewrite=can_rewrite)


def test_clean_paragraphs_produce_no_findings() -> None:
    result = _assess([_para("analysis", "a1", f"{_ALPHA}[S1]"), _para("analysis", "a2", f"{_BRAVO}[S2]")])
    assert result.drops == []
    assert result.rewrites == {}
    assert result.warnings == []


def test_cross_section_duplicate_drops_the_claim_written_later() -> None:
    paragraphs = [
        _para("analysis", "a1", f"{_ALPHA}[S1]"),
        _para("analysis", "a2", f"{_BRAVO}[S2]"),
        _para("conclusion", "c1", f"{_ALPHA}これは今後の見通しを左右する。[S1]"),
        _para("conclusion", "c2", f"{_CHARLIE}[S3]"),
    ]
    result = _assess(paragraphs)
    assert [(d.section, d.claim_id) for d in result.drops] == [("conclusion", "c1")]
    assert result.rewrites == {}


def test_intra_section_duplicate_drops_the_later_paragraph() -> None:
    paragraphs = [
        _para("analysis", "a1", f"{_ALPHA}[S1]"),
        _para("analysis", "a2", f"{_ALPHA}さらに対象地域が広がった。[S1]"),
        _para("analysis", "a3", f"{_BRAVO}[S2]"),
    ]
    assert [d.claim_id for d in _assess(paragraphs).drops] == ["a2"]


def test_the_last_live_claim_of_a_section_is_rewritten_not_dropped() -> None:
    paragraphs = [
        _para("analysis", "a1", f"{_ALPHA}[S1]"),
        _para("conclusion", "c1", f"{_ALPHA}これは今後の見通しを左右する。[S1]"),
    ]
    result = _assess(paragraphs)
    assert result.drops == []
    assert set(result.rewrites) == {("conclusion", "c1")}
    feedback = result.rewrites[("conclusion", "c1")].feedback
    assert "Example県は2024年度に新しい防災計画" in feedback
    assert "c1" not in feedback


def test_a_paragraph_that_is_not_live_does_not_count_as_a_remaining_claim() -> None:
    paragraphs = [
        _para("analysis", "a1", f"{_ALPHA}[S1]"),
        _para("conclusion", "c1", ""),
        _para("conclusion", "c2", f"{_ALPHA}これは重要である。[S1]"),
    ]
    result = _assess(paragraphs)
    assert result.drops == []
    assert set(result.rewrites) == {("conclusion", "c2")}


def test_the_executive_summary_is_exempt_from_duplicate_remediation() -> None:
    paragraphs = [_para("analysis", "a1", f"{_ALPHA}[S1]"), _para("summary", _SUMMARY, f"{_ALPHA}[S1]")]
    result = _assess(paragraphs)
    assert result.drops == []
    assert result.rewrites == {}
    assert result.warnings == []


def test_a_summary_that_shares_a_sentence_with_a_second_summary_paragraph_is_never_dropped() -> None:
    paragraphs = [_para("summary", _SUMMARY, f"{_ALPHA}[S1]"), _para("summary", "summary-extra", f"{_ALPHA}[S1]")]
    result = _assess(paragraphs)
    assert result.drops == []


def test_other_summary_checks_still_apply() -> None:
    result = _assess([_para("analysis", "a1", f"{_BRAVO}[S2]"), _para("summary", _SUMMARY, f"## 概要\n{_ALPHA}[S1]")])
    assert set(result.rewrites) == {("summary", _SUMMARY)}


def test_two_duplicates_never_drop_the_whole_section() -> None:
    paragraphs = [
        _para("analysis", "a1", f"{_ALPHA}[S1]"),
        _para("conclusion", "c1", f"{_ALPHA}これは重要な動きである。[S1]"),
        _para("conclusion", "c2", f"{_ALPHA}そのため対象が広がる。[S1]"),
    ]
    result = _assess(paragraphs)
    assert [d.claim_id for d in result.drops] == ["c1"]
    assert set(result.rewrites) == {("conclusion", "c2")}


def test_duplicate_that_survived_its_one_rewrite_is_only_a_warning() -> None:
    paragraphs = [
        _para("analysis", "a1", f"{_ALPHA}[S1]"),
        _para("conclusion", "c1", f"{_ALPHA}これは今後の見通しを左右する。[S1]"),
    ]
    result = _assess(paragraphs, rewritten=frozenset({("conclusion", "c1")}))
    assert result.rewrites == {}
    assert ("c1", "duplicate_sentence") in [(w.claim_id, w.code) for w in result.warnings]


def test_the_rewrite_budget_is_per_section_and_claim() -> None:
    paragraphs = [_para("analysis", "x", f"## 概要\n{_ALPHA}[S1]")]
    result = _assess(paragraphs, rewritten=frozenset({("conclusion", "x")}))
    assert set(result.rewrites) == {("analysis", "x")}


def test_similar_opening_rewrites_the_later_paragraph_once() -> None:
    opening = "Example県は2024年度に新しい防災計画を公表し"
    paragraphs = [
        _para(
            "analysis", "a1", f"{opening}、避難所の数を二倍にしたうえで、受け入れ人数の上限を見直す方針を示した。[S1]"
        ),
        _para(
            "analysis",
            "a2",
            f"{opening}、備蓄倉庫の整備を前倒しし、食料と飲料水の保管量を段階的に増やす計画も明らかにした。[S2]",
        ),
    ]
    result = _assess(paragraphs)
    assert set(result.rewrites) == {("analysis", "a2")}
    assert "Example県は2024年度に新しい防災計画" in result.rewrites[("analysis", "a2")].feedback
    assert result.drops == []


def test_boilerplate_final_sentence_without_citation_is_rewritten() -> None:
    body = f"{_ALPHA_CITED}対策の強化が不可欠であると示唆されている。"
    result = _assess([_para("analysis", "a1", body)])
    assert set(result.rewrites) == {("analysis", "a1")}
    assert "対策の強化が不可欠であると示唆されている" in result.rewrites[("analysis", "a1")].feedback


def test_boilerplate_final_sentence_with_citation_is_accepted() -> None:
    body = f"{_ALPHA}対策の強化が不可欠であると示唆されている。[S1]"
    assert _assess([_para("analysis", "a1", body)]).rewrites == {}


def test_a_marker_that_belongs_to_the_previous_sentence_does_not_cite_the_final_one() -> None:
    body = f"{_ALPHA[:-1]}と発表した。[S2]今後も対策の強化が不可欠であると示唆されている。"
    result = _assess([_para("analysis", "a1", body)])
    assert set(result.rewrites) == {("analysis", "a1")}


def test_boilerplate_in_the_middle_is_accepted() -> None:
    body = f"対策の強化が不可欠であると示唆されている。{_ALPHA}[S1]"
    assert _assess([_para("analysis", "a1", body)]).rewrites == {}


def test_mixed_polite_and_plain_style_rewrites_the_polite_paragraph() -> None:
    paragraphs = [
        _para("analysis", "a1", f"{_ALPHA}[S1]"),
        _para("analysis", "a2", f"{_BRAVO}[S2]"),
        _para(
            "analysis",
            "a3",
            "Example市Cは港湾の再開発に着手しました。物流拠点を西側の埠頭へ移す工程を公開しています。[S3]",
        ),
        _para("analysis", "a4", f"{_DELTA}[S4]"),
        _para("analysis", "a5", f"{_ECHO}[S5]"),
    ]
    result = _assess(paragraphs)
    assert set(result.rewrites) == {("analysis", "a3")}
    assert "着手しました" in result.rewrites[("analysis", "a3")].feedback


def test_uniformly_plain_style_is_accepted() -> None:
    paragraphs = [_para("analysis", "a1", f"{_ALPHA}[S1]"), _para("analysis", "a2", f"{_BRAVO}[S2]")]
    assert _assess(paragraphs).rewrites == {}


def test_markdown_heading_rewrites_the_paragraph() -> None:
    result = _assess([_para("analysis", "a1", f"## 概要\n{_ALPHA}[S1]")])
    assert set(result.rewrites) == {("analysis", "a1")}
    assert "## 概要" in result.rewrites[("analysis", "a1")].feedback


def test_defects_after_the_one_rewrite_are_warnings_not_resends() -> None:
    result = _assess([_para("analysis", "a1", f"## 概要\n{_ALPHA}[S1]")], rewritten=frozenset({("analysis", "a1")}))
    assert result.rewrites == {}
    assert [(w.claim_id, w.code) for w in result.warnings] == [("a1", "markdown_heading")]


def test_without_rewrite_budget_findings_become_warnings() -> None:
    result = _assess([_para("analysis", "a1", f"## 概要\n{_ALPHA}[S1]")], can_rewrite=False)
    assert result.rewrites == {}
    assert [w.code for w in result.warnings] == ["markdown_heading"]


def test_one_paragraph_with_several_defects_gets_one_combined_rewrite() -> None:
    body = f"## 概要\n{_ALPHA_CITED}対策の強化が不可欠であると示唆されている。"
    result = _assess([_para("analysis", "a1", body)])
    assert set(result.rewrites) == {("analysis", "a1")}
    assert "## 概要" in result.rewrites[("analysis", "a1")].feedback
    assert "示唆されている" in result.rewrites[("analysis", "a1")].feedback


def test_a_suspect_phrase_is_only_a_warning_never_a_rewrite_or_a_drop() -> None:
    body = f"警察から提供された情報によると、{_ALPHA}[S1]"
    result = _assess([_para("analysis", "a1", body)])
    assert result.rewrites == {}
    assert result.drops == []
    assert [(w.claim_id, w.code) for w in result.warnings] == [("a1", "suspect_phrase")]
    assert result.findings_by_section == {}


def test_a_suspect_phrase_inside_a_quote_is_ignored() -> None:
    body = f"担当者は「提供された情報は不足している」と述べた。{_ALPHA}[S1]"
    assert _assess([_para("analysis", "a1", body)]).warnings == []


def test_findings_count_every_actionable_finding_per_section() -> None:
    paragraphs = [
        _para("analysis", "a1", f"{_ALPHA}[S1]"),
        _para("analysis", "a2", f"## 概要\n{_BRAVO}[S2]"),
        _para("conclusion", "c1", f"{_ALPHA}これは重要である。[S1]"),
        _para("conclusion", "c2", f"{_CHARLIE}[S3]"),
    ]
    assert _assess(paragraphs).findings_by_section == {"analysis": 1, "conclusion": 1}
