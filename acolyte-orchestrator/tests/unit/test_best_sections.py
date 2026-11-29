"""Best-revision selection: fewer findings first, then the latest body, and never a body built from other claims."""

from __future__ import annotations

from acolyte.usecase.graph.best_sections import BestSections, select_final_sections
from acolyte.usecase.graph.state import SectionCitationDict


def _cite(source_id: str) -> SectionCitationDict:
    return {"claim_id": "c", "source_id": source_id}


def test_first_non_empty_body_is_recorded_with_its_claim_set() -> None:
    best = BestSections.empty().update("analysis", "body", 2, [_cite("a")], ("a-1", "a-2"))
    assert best.sections == {"analysis": "body"}
    assert best.metrics == {"analysis": {"blocking_count": 2, "char_len": 4, "claim_ids": ["a-1", "a-2"]}}
    assert best.citations == {"analysis": [_cite("a")]}


def test_empty_body_is_never_recorded() -> None:
    assert BestSections.empty().update("analysis", "", 0, [], ("a-1",)) == BestSections.empty()


def test_fewer_findings_wins_even_when_shorter() -> None:
    best = BestSections.empty().update("analysis", "long body with a duplicate", 1, [_cite("a")], ("a-1",))
    best = best.update("analysis", "short", 0, [_cite("b")], ("a-1",))
    assert best.sections["analysis"] == "short"
    assert best.citations["analysis"] == [_cite("b")]


def test_more_findings_loses_even_when_longer() -> None:
    best = BestSections.empty().update("analysis", "short", 0, [], ("a-1",))
    best = best.update("analysis", "a much longer body", 1, [], ("a-1",))
    assert best.sections["analysis"] == "short"


def test_equal_findings_prefers_the_latest_body() -> None:
    best = BestSections.empty().update("analysis", "a longer first body", 1, [], ("a-1",))
    best = best.update("analysis", "latest", 1, [], ("a-1",))
    assert best.sections["analysis"] == "latest"


def test_a_body_built_from_other_claims_is_discarded_even_if_it_had_fewer_findings() -> None:
    best = BestSections.empty().update("conclusion", "integrates the dropped claim", 0, [_cite("gone")], ("c-1", "a-2"))
    best = best.update("conclusion", "integrates what is left", 3, [_cite("kept")], ("c-2", "a-1"))
    assert best.sections["conclusion"] == "integrates what is left"
    assert best.metrics["conclusion"]["claim_ids"] == ["a-1", "c-2"]


def test_a_stale_entry_is_removed_when_the_section_is_now_empty() -> None:
    best = BestSections.empty().update("conclusion", "old body", 0, [], ("c-1",))
    best = best.update("conclusion", "", 0, [], ("c-2",))
    assert "conclusion" not in best.sections
    assert "conclusion" not in best.metrics


def test_an_entry_from_an_older_checkpoint_without_a_claim_set_is_compared_by_findings() -> None:
    best = BestSections.from_state(
        {
            "best_sections": {"analysis": "old"},
            "best_section_metrics": {"analysis": {"blocking_count": 0, "char_len": 3}},
            "best_section_citations": {},
        }
    )
    assert best.update("analysis", "worse", 2, [], ("a-1",)).sections["analysis"] == "old"
    assert best.update("analysis", "better", 0, [], ("a-1",)).sections["analysis"] == "better"


def test_state_round_trip() -> None:
    best = BestSections.empty().update("analysis", "body", 0, [_cite("a")], ("a-1",))
    assert BestSections.from_state(best.to_state()) == best


def test_select_final_sections_prefers_best_with_its_citations() -> None:
    sections, citations = select_final_sections(
        {"analysis": "latest"},
        {"analysis": [_cite("latest")]},
        {"analysis": "best"},
        {"analysis": [_cite("best")]},
    )
    assert sections == {"analysis": "best"}
    assert citations == {"analysis": [_cite("best")]}


def test_select_final_sections_without_recorded_citations_keeps_latest_only_when_bodies_match() -> None:
    _, same_cites = select_final_sections({"a": "x"}, {"a": [_cite("s")]}, {"a": "x"}, {})
    assert same_cites == {"a": [_cite("s")]}
    differs, differs_cites = select_final_sections({"a": "x"}, {"a": [_cite("s")]}, {"a": "y"}, {})
    assert differs == {"a": "y"}
    assert differs_cites == {"a": []}


def test_select_final_sections_falls_back_to_latest_when_no_best() -> None:
    sections, citations = select_final_sections({"a": "x", "b": "y"}, {"a": [_cite("s")]}, {"a": "", "b": ""}, {})
    assert sections == {"a": "x", "b": "y"}
    assert citations == {"a": [_cite("s")]}
