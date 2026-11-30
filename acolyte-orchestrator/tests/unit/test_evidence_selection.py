"""Fair selection across facets: each facet takes turns, best score first."""

from __future__ import annotations

from acolyte.domain.evidence_selection import RankedCandidate, select_across_facets

LIMIT = 3


def _c(candidate_id: str, score: float, *lanes: str) -> RankedCandidate:
    return RankedCandidate(id=candidate_id, score=score, lanes=lanes)


def test_every_facet_gets_a_turn_before_any_facet_gets_a_second() -> None:
    candidates = [
        _c("a1", 0.9, "a"),
        _c("a2", 0.8, "a"),
        _c("a3", 0.7, "a"),
        _c("b1", 0.6, "b"),
        _c("c1", 0.5, "c"),
    ]
    assert select_across_facets(candidates, limit=4) == ["a1", "b1", "c1", "a2"]


def test_within_a_facet_the_higher_score_goes_first_regardless_of_input_order() -> None:
    candidates = [_c("low", 0.2, "a"), _c("high", 0.9, "a"), _c("mid", 0.5, "a")]
    assert select_across_facets(candidates, limit=3) == ["high", "mid", "low"]


def test_equal_scores_keep_input_order() -> None:
    candidates = [_c("first", 0.5, "a"), _c("second", 0.5, "a"), _c("third", 0.5, "a")]
    assert select_across_facets(candidates, limit=3) == ["first", "second", "third"]


def test_a_candidate_found_by_two_facets_is_taken_once() -> None:
    candidates = [_c("shared", 0.9, "a", "b"), _c("a2", 0.8, "a"), _c("b2", 0.7, "b")]
    assert select_across_facets(candidates, limit=3) == ["shared", "b2", "a2"]


def test_facet_order_is_the_order_in_which_facets_first_appear() -> None:
    candidates = [_c("b1", 0.1, "b"), _c("a1", 0.9, "a")]
    assert select_across_facets(candidates, limit=2) == ["b1", "a1"]


def test_limit_caps_the_result_and_fewer_candidates_return_all() -> None:
    candidates = [_c(f"x{i}", 1 - i / 10, "a") for i in range(5)]
    assert len(select_across_facets(candidates, limit=3)) == LIMIT
    assert select_across_facets(candidates[:2], limit=10) == ["x0", "x1"]


def test_a_candidate_without_a_facet_still_competes_in_its_own_lane() -> None:
    candidates = [_c("a1", 0.9, "a"), _c("orphan", 0.4)]
    assert select_across_facets(candidates, limit=2) == ["a1", "orphan"]


def test_no_candidates_select_nothing() -> None:
    assert select_across_facets([], limit=5) == []


def test_a_facet_whose_next_item_is_already_taken_takes_its_next_one_in_the_same_round() -> None:
    candidates = [_c("x", 0.9, "a", "b"), _c("y", 0.8, "a"), _c("z", 0.7, "b")]
    assert select_across_facets(candidates, limit=2) == ["x", "z"]
    assert select_across_facets(candidates, limit=3) == ["x", "z", "y"]


def test_every_lane_is_exhausted_before_the_result_comes_up_short() -> None:
    candidates = [_c("x", 0.9, "a", "b"), _c("y", 0.8, "a", "b"), _c("z", 0.7, "b")]
    assert select_across_facets(candidates, limit=10) == ["x", "y", "z"]
