"""CuratorNode: rerank, floor, round-robin across facets, language quota, no LLM."""

from __future__ import annotations

from typing import Any, cast

import pytest
from structlog.testing import capture_logs

from acolyte.config.settings import Settings
from acolyte.usecase.graph.nodes.curator_node import RERANK_FAILED_FAILURE_CODE, CuratorNode
from acolyte.usecase.graph.state import ReportGenerationState
from tests.fake_relevance import FakeRelevanceScorer

MAX_EVIDENCE = 4
FLOOR_SURVIVORS = 2
POOL_SIZE = 9
SCORING_CAP = 3
SURVIVORS_IN_SECOND_TRANCHE = 3
TWO_TRANCHES_SCORED = 6
TWO_TRANCHES_UNSCORED = 2
CAPPED_TWICE_SCORED = 4
CAPPED_TWICE_UNSCORED = 5


def _article(
    article_id: str,
    *,
    sections: tuple[str, ...] = ("market",),
    facets: tuple[str, ...] = ("market#0",),
    language: str = "ja",
    **fields: object,
) -> dict:
    item: dict = {
        "type": "article",
        "id": article_id,
        "title": f"title {article_id}",
        "score": 0.01,
        "snippet": "",
        "language": language,
        "published_at": "2026-11-01T00:00:00Z",
        "section_keys": list(sections),
        "facet_ids": list(facets),
        **fields,
    }
    if item["snippet"] is None:
        del item["snippet"]
    return item


def _node(scorer: FakeRelevanceScorer, **settings: object) -> CuratorNode:
    configured = Settings.model_validate({"curator_max_evidence": MAX_EVIDENCE, "language_quota_en": 0.0, **settings})
    return CuratorNode(scorer, configured)


def _state(
    evidence: list[dict], outline: list[dict] | None = None, topic: str = "Example Corp"
) -> ReportGenerationState:
    state: dict[str, Any] = {
        "evidence": evidence,
        "outline": outline if outline is not None else [{"key": "market", "title": "Market"}],
        "brief": {"topic": topic},
    }
    return cast(ReportGenerationState, state)


def _ids(items: list[dict]) -> list[str]:
    return [item["id"] for item in items]


@pytest.mark.asyncio
async def test_every_facet_contributes_before_any_facet_contributes_twice() -> None:
    evidence = [_article(f"a{i}", facets=("market#0",)) for i in range(5)]
    evidence += [_article(f"b{i}", facets=("market#1",)) for i in range(3)]
    scorer = FakeRelevanceScorer(
        {f"title a{i}": 0.9 - i / 100 for i in range(5)} | {f"title b{i}": 0.5 for i in range(3)}
    )

    result = await _node(scorer)(_state(evidence))

    assert _ids(result["curated_by_section"]["market"]) == ["a0", "b0", "a1", "b1"]


@pytest.mark.asyncio
async def test_candidates_under_the_floor_are_dropped_and_the_floor_itself_survives() -> None:
    evidence = [_article("low"), _article("edge"), _article("good")]
    scorer = FakeRelevanceScorer({"title low": 0.04, "title edge": 0.05, "title good": 0.7})

    result = await _node(scorer, rerank_score_floor=0.05)(_state(evidence))

    assert sorted(_ids(result["curated"])) == ["edge", "good"]
    assert result["relevant_evidence_count"] == FLOOR_SURVIVORS


@pytest.mark.asyncio
async def test_the_cap_is_applied_to_survivors_not_to_the_head_of_the_pool() -> None:
    evidence = [_article(f"x{i}") for i in range(10)]
    scores = {f"title x{i}": (0.9 if i >= MAX_EVIDENCE + 2 else 0.01) for i in range(10)}

    result = await _node(FakeRelevanceScorer(scores), rerank_score_floor=0.5)(_state(evidence))

    assert sorted(_ids(result["curated"])) == ["x6", "x7", "x8", "x9"]


@pytest.mark.asyncio
async def test_language_quota_runs_after_the_floor_and_never_admits_a_dropped_candidate() -> None:
    evidence = [_article(f"ja{i}") for i in range(4)]
    evidence += [_article("en-ok", language="en"), _article("en-bad", language="en")]
    scores = {f"title ja{i}": 0.9 - i / 100 for i in range(4)} | {"title en-ok": 0.2, "title en-bad": 0.001}

    result = await _node(FakeRelevanceScorer(scores), language_quota_en=0.25)(_state(evidence))

    ids = _ids(result["curated"])
    assert "en-ok" in ids
    assert "en-bad" not in ids
    assert len(ids) == MAX_EVIDENCE


@pytest.mark.asyncio
async def test_equal_scores_keep_the_gatherer_order() -> None:
    evidence = [_article(f"t{i}") for i in range(6)]

    result = await _node(FakeRelevanceScorer(default=0.5))(_state(evidence))

    assert _ids(result["curated"]) == ["t0", "t1", "t2", "t3"]


@pytest.mark.asyncio
async def test_query_is_the_request_subject_and_candidate_is_title_plus_the_snippet_from_state() -> None:
    scorer = FakeRelevanceScorer()
    evidence = [_article("a1", snippet="snippet of a1"), _article("a2", snippet="")]

    await _node(scorer)(_state(evidence, topic="Example Corp について直近の動向を教えて"))

    query, candidates = scorer.calls[0]
    assert query == "Example Corp"
    assert candidates == ["title a1\nsnippet of a1", "title a2"]


@pytest.mark.asyncio
async def test_the_snippet_is_cut_at_a_sentence_boundary_within_the_candidate_limit() -> None:
    scorer = FakeRelevanceScorer()
    snippet = "First sentence is here. Second sentence is longer than the limit allows for."

    await _node(scorer, rerank_candidate_max_chars=30)(_state([_article("a1", snippet=snippet)]))

    assert scorer.calls[0][1] == ["title a1\nFirst sentence is here."]


@pytest.mark.asyncio
async def test_evidence_without_a_snippet_fails_the_run_and_never_scores_by_title() -> None:
    scorer = FakeRelevanceScorer()

    result = await _node(scorer)(_state([_article("a1", snippet=None), _article("a2")]))

    assert result["failure_code"] == RERANK_FAILED_FAILURE_CODE
    assert "new run" in result["error"]
    assert scorer.calls == []


@pytest.mark.asyncio
async def test_query_falls_back_to_the_request_text_truncated_to_the_limit() -> None:
    scorer = FakeRelevanceScorer()
    topic = "ください、まとめて、これを、" * 50

    await _node(scorer, rerank_query_max_chars=100)(_state([_article("a1")], topic=topic))

    assert scorer.calls[0][0] == topic[:100]


@pytest.mark.asyncio
async def test_an_article_in_two_sections_is_scored_once() -> None:
    evidence = [_article("shared", sections=("market", "tech"), facets=("market#0", "tech#0"))]
    scorer = FakeRelevanceScorer()
    outline = [{"key": "market", "title": "Market"}, {"key": "tech", "title": "Tech"}]

    result = await _node(scorer)(_state(evidence, outline))

    assert len(scorer.calls) == 1
    assert len(scorer.calls[0][1]) == 1
    assert _ids(result["curated_by_section"]["tech"]) == ["shared"]


@pytest.mark.asyncio
async def test_non_article_evidence_is_neither_scored_nor_selected() -> None:
    recap = {"type": "recap", "id": "recap-1", "title": "Recap", "score": 1.0, "section_keys": ["market"]}
    scorer = FakeRelevanceScorer()

    result = await _node(scorer)(_state([_article("a1"), recap]))

    assert _ids(result["curated"]) == ["a1"]
    assert len(scorer.calls[0][1]) == 1


@pytest.mark.asyncio
async def test_scores_stay_on_the_curated_items() -> None:
    result = await _node(FakeRelevanceScorer({"title a1": 0.63}))(_state([_article("a1")]))

    assert result["curated"][0]["relevance_score"] == pytest.approx(0.63)
    assert result["curated_by_section"]["market"][0]["relevance_score"] == pytest.approx(0.63)


@pytest.mark.asyncio
async def test_source_map_carries_published_at() -> None:
    result = await _node(FakeRelevanceScorer())(_state([_article("a1")]))

    entries = list(result["source_map"]["entries"].values())
    assert [e["published_at"] for e in entries] == ["2026-11-01T00:00:00Z"]


@pytest.mark.asyncio
async def test_score_distribution_is_logged() -> None:
    evidence = [_article("a"), _article("b"), _article("c")]
    scorer = FakeRelevanceScorer({"title a": 0.9, "title b": 0.5, "title c": 0.01}, default=0.0)

    with capture_logs() as logs:
        await _node(scorer, rerank_score_floor=0.05)(_state(evidence))

    entry = next(e for e in logs if e["event"] == "curator_relevance_scores")
    assert (entry["count"], entry["min"], entry["median"], entry["max"], entry["dropped"]) == (3, 0.01, 0.5, 0.9, 1)
    assert entry["floor"] == pytest.approx(0.05)


@pytest.mark.asyncio
async def test_a_scorer_failure_fails_the_run_with_its_own_code() -> None:
    result = await _node(FakeRelevanceScorer(fail=True))(_state([_article("a1")]))

    assert result["failure_code"] == RERANK_FAILED_FAILURE_CODE
    assert "scorer unavailable" in result["error"]
    assert not result.get("curated")


@pytest.mark.asyncio
async def test_no_article_candidates_make_no_scoring_call() -> None:
    scorer = FakeRelevanceScorer()

    result = await _node(scorer)(_state([]))

    assert scorer.calls == []
    assert result["relevant_evidence_count"] == 0
    assert result["curated"] == []


@pytest.mark.asyncio
async def test_without_an_outline_evidence_is_curated_as_one_global_section() -> None:
    evidence = [_article(f"g{i}", sections=("_global",), facets=("_global#0",)) for i in range(6)]

    result = await _node(FakeRelevanceScorer())(_state(evidence, outline=[]))

    assert len(result["curated_by_section"]["_global"]) == MAX_EVIDENCE
    assert len(result["curated"]) == MAX_EVIDENCE


@pytest.mark.asyncio
async def test_evidence_without_facet_ids_from_an_older_checkpoint_still_curates() -> None:
    legacy = [{k: v for k, v in _article(f"o{i}").items() if k != "facet_ids"} for i in range(3)]

    result = await _node(FakeRelevanceScorer())(_state(legacy))

    assert sorted(_ids(result["curated"])) == ["o0", "o1", "o2"]


@pytest.mark.asyncio
async def test_relevant_count_is_taken_before_the_cap() -> None:
    evidence = [_article(f"x{i}") for i in range(POOL_SIZE)]

    result = await _node(FakeRelevanceScorer())(_state(evidence))

    assert result["relevant_evidence_count"] == POOL_SIZE
    assert len(result["curated"]) == MAX_EVIDENCE


@pytest.mark.asyncio
async def test_language_quota_is_chosen_by_the_report_type_in_the_brief_not_the_state() -> None:
    evidence = [_article(f"ja{i}", sections=("analysis",), facets=("analysis#0",)) for i in range(4)]
    evidence += [_article("en1", sections=("analysis",), facets=("analysis#0",), language="en")]
    scores = {f"title ja{i}": 0.9 - i / 100 for i in range(4)} | {"title en1": 0.3}
    node = _node(
        FakeRelevanceScorer(scores),
        section_language_quota_json='{"weekly_briefing:analysis": {"en": 0.25}, "_default": {"en": 0.0}}',
    )
    state: dict[str, Any] = {
        "evidence": evidence,
        "outline": [{"key": "analysis", "title": "Analysis", "section_role": "analysis"}],
        "brief": {"topic": "Example Corp", "report_type": "weekly_briefing"},
        "report_type": "evil",
    }

    result = await node(cast(ReportGenerationState, state))

    assert "en1" in _ids(result["curated"])


@pytest.mark.asyncio
async def test_each_section_curates_only_the_evidence_tagged_for_it() -> None:
    evidence = [
        _article("market-only", sections=("market",), facets=("market#0",)),
        _article("tech-only", sections=("tech",), facets=("tech#0",)),
        _article("both", sections=("market", "tech"), facets=("market#0", "tech#0")),
    ]
    outline = [{"key": "market", "title": "Market"}, {"key": "tech", "title": "Tech"}]

    result = await _node(FakeRelevanceScorer())(_state(evidence, outline))

    assert sorted(_ids(result["curated_by_section"]["market"])) == ["both", "market-only"]
    assert sorted(_ids(result["curated_by_section"]["tech"])) == ["both", "tech-only"]


@pytest.mark.asyncio
async def test_only_the_facets_of_the_section_being_curated_form_lanes() -> None:
    evidence = [
        _article("d", sections=("market", "tech"), facets=("tech#0",)),
        _article("c", sections=("market", "tech"), facets=("market#0", "tech#0")),
        _article("e", sections=("market",), facets=("market#0",)),
        _article("d2", sections=("market", "tech"), facets=("tech#0",)),
    ]
    scores = {"title c": 0.9, "title e": 0.8, "title d": 0.7, "title d2": 0.6}
    outline = [{"key": "market", "title": "Market"}, {"key": "tech", "title": "Tech"}]

    result = await _node(FakeRelevanceScorer(scores))(_state(evidence, outline))

    assert _ids(result["curated_by_section"]["market"]) == ["d", "c", "d2", "e"]


@pytest.mark.asyncio
async def test_the_quota_swaps_by_relevance_not_by_search_score() -> None:
    evidence = [
        _article("a", score=0.001),
        _article("b", score=0.5),
        _article("c", score=0.5),
        _article("d", score=0.9),
        _article("e-low", language="en", score=0.9),
        _article("e-high", language="en", score=0.001),
    ]
    scores = {
        "title a": 0.95,
        "title b": 0.8,
        "title c": 0.7,
        "title d": 0.6,
        "title e-high": 0.5,
        "title e-low": 0.3,
    }

    result = await _node(FakeRelevanceScorer(scores), language_quota_en=0.25)(_state(evidence))

    assert sorted(_ids(result["curated"])) == ["a", "b", "c", "e-high"]


class _ShortScorer:
    async def score(self, query: str, candidates: list[str]) -> list[float]:
        return [0.9]


@pytest.mark.asyncio
async def test_a_scorer_that_returns_too_few_scores_fails_the_run() -> None:
    node = CuratorNode(_ShortScorer(), Settings.model_validate({"curator_max_evidence": MAX_EVIDENCE}))

    result = await node(_state([_article("a1"), _article("a2")]))

    assert result["failure_code"] == RERANK_FAILED_FAILURE_CODE
    assert "1 of 2" in result["error"]


_REQUEST_WITHOUT_SUBJECT = "まとめてください"
_FACETED_OUTLINE = [
    {
        "key": "market",
        "title": "Market",
        "query_facets": [{"raw_query": "alpha query"}, {"raw_query": "beta query"}],
    }
]


@pytest.mark.asyncio
async def test_without_a_derivable_subject_each_candidate_is_scored_once_against_the_first_facet_that_found_it() -> (
    None
):
    evidence = [
        _article("only-a", facets=("market#0",)),
        _article("shared", facets=("market#1", "market#0")),
        _article("from-hyde", facets=("hyde",)),
    ]
    scorer = FakeRelevanceScorer(
        by_query={
            ("alpha query", "title only-a"): 0.6,
            ("beta query", "title shared"): 0.8,
            ("alpha query", "title from-hyde"): 0.7,
        },
        default=0.0,
    )

    result = await _node(scorer)(_state(evidence, _FACETED_OUTLINE, topic=_REQUEST_WITHOUT_SUBJECT))

    assert sorted((query, sorted(c.split("\n")[0] for c in texts)) for query, texts in scorer.calls) == [
        ("alpha query", ["title from-hyde", "title only-a"]),
        ("beta query", ["title shared"]),
    ]
    scores = {item["id"]: item["relevance_score"] for item in result["curated"]}
    assert scores == {"only-a": pytest.approx(0.6), "shared": pytest.approx(0.8), "from-hyde": pytest.approx(0.7)}


@pytest.mark.asyncio
async def test_the_pairs_sent_never_exceed_the_candidates_scored_across_many_facets_and_sections() -> None:
    outline = [
        {
            "key": "market",
            "title": "Market",
            "query_facets": [{"raw_query": "m0"}, {"raw_query": "m1"}, {"raw_query": "m2"}],
        },
        {"key": "tech", "title": "Tech", "query_facets": [{"raw_query": "t0"}, {"raw_query": "t1"}]},
    ]
    both = ("market", "tech")
    evidence = [
        _article("a", sections=both, facets=("market#0", "market#1", "market#2", "tech#0", "tech#1")),
        _article("b", sections=both, facets=("tech#1", "market#2", "hyde")),
        _article("c", sections=both, facets=("hyde",)),
        _article("d", sections=("tech",), facets=("tech#0", "hyde")),
        _article("e", sections=("market",), facets=("market#1",)),
    ]
    scorer = FakeRelevanceScorer()

    await _node(scorer)(_state(evidence, outline, topic=_REQUEST_WITHOUT_SUBJECT))

    assert sum(len(texts) for _, texts in scorer.calls) == len(evidence)
    queried = {c.split("\n")[0]: query for query, texts in scorer.calls for c in texts}
    assert queried == {
        "title a": "m0",
        "title b": "t1",
        "title c": "m0",
        "title d": "t0",
        "title e": "m1",
    }


@pytest.mark.asyncio
async def test_with_a_subject_every_candidate_is_one_pair_against_the_subject() -> None:
    evidence = [_article(f"a{i}", facets=("market#0", "market#1")) for i in range(3)]
    scorer = FakeRelevanceScorer()

    await _node(scorer)(_state(evidence, _FACETED_OUTLINE, topic="Example Corp"))

    assert [(query, len(texts)) for query, texts in scorer.calls] == [("Example Corp", 3)]


@pytest.mark.asyncio
async def test_without_a_subject_or_a_facet_query_the_request_text_is_the_query() -> None:
    scorer = FakeRelevanceScorer()

    await _node(scorer)(_state([_article("a1", facets=())], topic=_REQUEST_WITHOUT_SUBJECT))

    assert [query for query, _ in scorer.calls] == [_REQUEST_WITHOUT_SUBJECT]


@pytest.mark.asyncio
async def test_an_empty_query_is_never_sent() -> None:
    scorer = FakeRelevanceScorer()

    result = await _node(scorer)(_state([_article("a1")], topic="   "))

    assert result["failure_code"] == RERANK_FAILED_FAILURE_CODE
    assert scorer.calls == []


@pytest.mark.asyncio
async def test_candidates_beyond_the_scoring_cap_are_chosen_round_robin_across_facets_and_left_unscored() -> None:
    evidence = [_article(f"a{i}", facets=("market#0",)) for i in range(4)]
    evidence += [_article(f"b{i}", facets=("market#1",)) for i in range(2)]
    scorer = FakeRelevanceScorer()

    with capture_logs() as logs:
        result = await _node(scorer, rerank_max_candidates=3)(_state(evidence))

    assert [c.split("\n")[0] for c in scorer.calls[0][1]] == ["title a0", "title a1", "title b0"]
    assert sorted(_ids(result["curated"])) == ["a0", "a1", "b0"]
    assert result["relevant_evidence_count"] == SCORING_CAP
    unscored = next(e for e in logs if e["event"] == "curator_candidates_unscored")
    assert unscored["unscored"] == len(evidence) - SCORING_CAP


@pytest.mark.asyncio
async def test_the_hyde_lane_is_one_lane_inside_the_scoring_cap() -> None:
    evidence = [_article(f"a{i}", facets=("market#0",)) for i in range(4)]
    evidence += [_article("h0", facets=("hyde",)), _article("h1", facets=("hyde",))]
    scorer = FakeRelevanceScorer()

    await _node(scorer, rerank_max_candidates=3, min_relevant_evidence=1)(_state(evidence))

    assert [c.split("\n")[0] for c in scorer.calls[0][1]] == ["title a0", "title a1", "title h0"]


@pytest.mark.asyncio
async def test_a_second_tranche_is_scored_when_the_first_leaves_too_few_survivors() -> None:
    evidence = [_article(f"x{i}") for i in range(8)]
    scores = {f"title x{i}": (0.01 if i < SCORING_CAP else 0.9) for i in range(8)}
    scorer = FakeRelevanceScorer(scores)

    result = await _node(scorer, rerank_max_candidates=3, min_relevant_evidence=3, rerank_score_floor=0.5)(
        _state(evidence)
    )

    assert [len(texts) for _, texts in scorer.calls] == [3, 3]
    assert result["relevant_evidence_count"] == SURVIVORS_IN_SECOND_TRANCHE
    assert result["scored_evidence_count"] == TWO_TRANCHES_SCORED
    assert result["unscored_evidence_count"] == TWO_TRANCHES_UNSCORED


@pytest.mark.asyncio
async def test_no_second_tranche_when_the_first_has_enough_survivors() -> None:
    evidence = [_article(f"x{i}") for i in range(8)]
    scorer = FakeRelevanceScorer()

    result = await _node(scorer, rerank_max_candidates=3, min_relevant_evidence=3)(_state(evidence))

    assert [len(texts) for _, texts in scorer.calls] == [3]
    assert result["scored_evidence_count"] == SCORING_CAP
    assert result["unscored_evidence_count"] == len(evidence) - SCORING_CAP


@pytest.mark.asyncio
async def test_never_more_than_two_tranches() -> None:
    evidence = [_article(f"x{i}") for i in range(9)]
    scorer = FakeRelevanceScorer(default=0.0)

    result = await _node(scorer, rerank_max_candidates=2, min_relevant_evidence=3)(_state(evidence))

    assert [len(texts) for _, texts in scorer.calls] == [2, 2]
    assert result["relevant_evidence_count"] == 0
    assert result["scored_evidence_count"] == CAPPED_TWICE_SCORED
    assert result["unscored_evidence_count"] == CAPPED_TWICE_UNSCORED


@pytest.mark.asyncio
async def test_the_second_tranche_is_round_robin_over_the_candidates_left() -> None:
    evidence = [_article(f"a{i}", facets=("market#0",)) for i in range(4)]
    evidence += [_article(f"b{i}", facets=("market#1",)) for i in range(4)]
    scorer = FakeRelevanceScorer(default=0.0)

    await _node(scorer, rerank_max_candidates=2, min_relevant_evidence=1)(_state(evidence))

    assert [[c.split("\n")[0] for c in texts] for _, texts in scorer.calls] == [
        ["title a0", "title b0"],
        ["title a1", "title b1"],
    ]


@pytest.mark.asyncio
async def test_candidates_scored_on_the_title_alone_are_counted_once_per_run() -> None:
    evidence = [_article("a1", snippet="has text"), _article("a2", snippet=""), _article("a3", snippet="")]

    with capture_logs() as logs:
        await _node(FakeRelevanceScorer())(_state(evidence))

    entries = [e for e in logs if e["event"] == "curator_candidates_title_only"]
    assert [(e["title_only"], e["scored"]) for e in entries] == [(2, 3)]


@pytest.mark.asyncio
async def test_an_english_candidate_under_the_floor_is_not_admitted_by_the_quota_even_listed_first() -> None:
    evidence = [_article("en-bad", language="en")] + [_article(f"ja{i}") for i in range(4)]
    scores = {"title en-bad": 0.001} | {f"title ja{i}": 0.9 - i / 100 for i in range(4)}

    result = await _node(FakeRelevanceScorer(scores), language_quota_en=0.25, rerank_score_floor=0.05)(_state(evidence))

    assert sorted(_ids(result["curated"])) == ["ja0", "ja1", "ja2", "ja3"]
