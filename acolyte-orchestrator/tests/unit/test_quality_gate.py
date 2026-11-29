"""Content gate: what may never be persisted as a report version."""

from __future__ import annotations

from acolyte.domain.quality_gate import GateFailure, evaluate_quality_gate, visible_citation_count

_ROLES = {"summary": "executive_summary", "analysis": "analysis", "conclusion": "conclusion"}
TWO_MARKERS = 2
_GOOD = "ある技術の導入によって処理時間が半分に短縮された事例が報告されている。[S1]"
_UNRELATED = "市は両社の取引と今回の事故は全く無関係だと説明した。"


def _evaluate(
    bodies: dict[str, str], citations: dict[str, int], required: frozenset[str] | None = None
) -> list[GateFailure]:
    if required is None:
        return evaluate_quality_gate(bodies, citations, _ROLES)
    return evaluate_quality_gate(bodies, citations, _ROLES, citation_required_roles=required)


def test_clean_report_passes() -> None:
    bodies = {"summary": _GOOD, "analysis": _GOOD, "conclusion": _GOOD}
    assert _evaluate(bodies, {"summary": 1, "analysis": 1, "conclusion": 1}) == []


def test_empty_body_fails_for_every_section() -> None:
    bodies = {"summary": "", "analysis": "  \n", "conclusion": _GOOD}
    failures = _evaluate(bodies, {"analysis": 1, "conclusion": 1})
    assert GateFailure("summary", "empty_body") in failures
    assert GateFailure("analysis", "empty_body") in failures


def test_missing_section_counts_as_empty() -> None:
    failures = _evaluate({"summary": _GOOD, "analysis": _GOOD}, {"analysis": 1})
    assert failures == [GateFailure("conclusion", "empty_body")]


def test_a_legitimate_section_that_mentions_irrelevance_passes() -> None:
    bodies = {"summary": _GOOD, "analysis": _GOOD, "conclusion": _UNRELATED}
    assert _evaluate(bodies, {"analysis": 1, "conclusion": 0}) == []


def test_analysis_without_citations_fails_but_other_roles_do_not() -> None:
    bodies = {"summary": _GOOD, "analysis": _GOOD, "conclusion": _GOOD}
    assert _evaluate(bodies, {"analysis": 0, "conclusion": 0}) == [GateFailure("analysis", "missing_citations")]


def test_required_roles_can_be_widened() -> None:
    bodies = {"summary": _GOOD, "analysis": _GOOD, "conclusion": _GOOD}
    failures = _evaluate(bodies, {"analysis": 1, "conclusion": 0}, frozenset({"analysis", "conclusion"}))
    assert failures == [GateFailure("conclusion", "missing_citations")]


def test_visible_citation_count_counts_short_id_markers_present_in_the_text() -> None:
    assert visible_citation_count("出典のない文である。") == 0
    assert visible_citation_count("文である。[S1]") == 1
    assert visible_citation_count("文である。[S1, S2]") == TWO_MARKERS
    assert visible_citation_count("文である。[S1]別の文である。[S1]") == 1


def test_visible_citation_count_ignores_legacy_markers_and_markers_inside_quotes() -> None:
    assert visible_citation_count("文である。[1]") == 0
    assert visible_citation_count('資料は（原文: "see [S3] for details"）と述べる。') == 0
