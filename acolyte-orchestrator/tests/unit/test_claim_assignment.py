"""Deterministic claim assignment: per-fact ownership and fair quote caps."""

from __future__ import annotations

from acolyte.domain.claim_assignment import (
    assign_claim_evidence,
    resolve_quote_facts,
)

MAX_QUOTES = 3
MIN_OVERLAP = 0.4
ARTICLE_COUNT = 10
FACTS_PER_ARTICLE = 2
BUNDLE_COUNT = 5
KEPT_AFTER_CAP = 18


def _facts() -> list[dict]:
    return [
        {"source_id": "a1", "quote": "Quote about alpha"},
        {"source_id": "b2", "quote": "Quote about beta"},
        {"source_id": "c3", "verbatim_quote": "Quote about gamma"},
    ]


def _claim(text: str, eids: list[str], quotes: list[str], **extra: object) -> dict:
    return {
        "claim": text,
        "claim_type": "factual",
        "evidence_ids": eids,
        "supporting_quotes": quotes,
        "numeric_facts": [],
        "novelty_against": [],
        "must_cite": True,
        **extra,
    }


def test_resolve_quote_facts_returns_fact_indexes() -> None:
    result = resolve_quote_facts(["Quote about alpha", "about gamma", "unknown text"], _facts(), ["a1", "c3"])
    assert result == [0, 2, None]


def test_resolve_quote_facts_ignores_facts_outside_named_sources() -> None:
    assert resolve_quote_facts(["Quote about beta"], _facts(), ["a1", "c3"]) == [None]


def test_resolve_quote_facts_searches_all_facts_without_named_sources() -> None:
    assert resolve_quote_facts(["Quote about beta"], _facts(), []) == [1]


def test_resolve_quote_facts_prefers_unowned_duplicate_quotes() -> None:
    facts = [{"source_id": "a1", "quote": "same"}, {"source_id": "a1", "quote": "same"}]
    assert resolve_quote_facts(["same"], facts, ["a1"], skip={0}) == [1]


def test_same_article_can_support_different_claims_with_different_facts() -> None:
    facts = [
        {"source_id": "a1", "quote": "first point"},
        {"source_id": "a1", "quote": "second point"},
    ]
    claims = [
        _claim("one", ["a1"], ["first point"]),
        _claim("two", ["a1"], ["second point"]),
    ]

    result = assign_claim_evidence(claims, facts, max_quotes=MAX_QUOTES, min_overlap=MIN_OVERLAP)

    assert [c["claim"] for c in result] == ["one", "two"]
    assert [c["supporting_quotes"] for c in result] == [["first point"], ["second point"]]
    assert [c["evidence_ids"] for c in result] == [["a1"], ["a1"]]


def test_a_fact_belongs_to_the_earliest_claim_and_a_claim_without_facts_is_dropped() -> None:
    claims = [
        _claim("first", ["a1", "b2"], ["Quote about alpha", "Quote about beta"]),
        _claim("duplicate", ["a1"], ["Quote about alpha"]),
        _claim("second", ["b2", "c3"], ["Quote about beta", "Quote about gamma"]),
    ]

    result = assign_claim_evidence(claims, _facts(), max_quotes=MAX_QUOTES, min_overlap=MIN_OVERLAP)

    assert [c["claim"] for c in result] == ["first", "second"]
    assert result[1]["evidence_ids"] == ["c3"]
    assert result[1]["quote_source_ids"] == ["c3"]


def test_claim_without_evidence_from_the_start_is_kept() -> None:
    result = assign_claim_evidence(
        [_claim("overview", [], [], must_cite=False)], _facts(), max_quotes=MAX_QUOTES, min_overlap=MIN_OVERLAP
    )
    assert [c["claim"] for c in result] == ["overview"]


def test_evidence_ids_are_rebuilt_from_the_kept_facts() -> None:
    facts = [{"source_id": f"s{i}", "quote": f"quote {i}"} for i in range(5)]
    claim = _claim("bundle", [f"s{i}" for i in range(5)], [f"quote {i}" for i in range(5)])

    [result] = assign_claim_evidence([claim], facts, max_quotes=MAX_QUOTES, min_overlap=MIN_OVERLAP)

    assert result["evidence_ids"] == ["s0", "s1", "s2"]
    assert result["supporting_quotes"] == ["quote 0", "quote 1", "quote 2"]
    assert result["quote_source_ids"] == ["s0", "s1", "s2"]


def test_facts_cut_by_the_cap_stay_available_to_later_claims() -> None:
    facts = [{"source_id": f"s{i}", "quote": f"quote {i}"} for i in range(4)]
    claims = [
        _claim("first", [f"s{i}" for i in range(4)], [f"quote {i}" for i in range(4)]),
        _claim("second", ["s3"], ["quote 3"]),
    ]

    result = assign_claim_evidence(claims, facts, max_quotes=MAX_QUOTES, min_overlap=MIN_OVERLAP)

    assert [c["evidence_ids"] for c in result] == [["s0", "s1", "s2"], ["s3"]]


def test_cap_is_spread_across_sources() -> None:
    facts = [
        {"source_id": "a1", "quote": "a-1"},
        {"source_id": "a1", "quote": "a-2"},
        {"source_id": "a1", "quote": "a-3"},
        {"source_id": "b2", "quote": "b-1"},
    ]
    claim = _claim("bundle", ["a1", "b2"], ["a-1", "a-2", "a-3", "b-1"])

    [result] = assign_claim_evidence([claim], facts, max_quotes=MAX_QUOTES, min_overlap=MIN_OVERLAP)

    assert result["supporting_quotes"] == ["a-1", "b-1", "a-2"]
    assert result["evidence_ids"] == ["a1", "b2"]


def test_unknown_evidence_id_is_discarded_and_claim_without_facts_dropped() -> None:
    claims = [
        _claim("copied from example", ["src_1"], ["no such quote"]),
        _claim("real", ["src_1", "a1"], ["Quote about alpha"]),
    ]

    result = assign_claim_evidence(claims, _facts(), max_quotes=MAX_QUOTES, min_overlap=MIN_OVERLAP)

    assert [c["claim"] for c in result] == ["real"]
    assert result[0]["evidence_ids"] == ["a1"]


def test_claim_naming_quotes_but_no_ids_gets_ids_from_the_resolved_facts() -> None:
    result = assign_claim_evidence(
        [_claim("q only", [], ["Quote about beta"])], _facts(), max_quotes=MAX_QUOTES, min_overlap=MIN_OVERLAP
    )

    assert result[0]["evidence_ids"] == ["b2"]
    assert result[0]["quote_source_ids"] == ["b2"]


def test_named_source_without_a_quote_contributes_the_fact_that_matches_the_claim_text() -> None:
    facts = [
        {"source_id": "a1", "quote": "Battery recycling plant opens in the northern region"},
        {"source_id": "b2", "quote": "Currency traders hedge exchange rate risk this quarter"},
    ]
    claim = _claim("A battery recycling plant opened in the north", ["a1", "b2"], [])

    [result] = assign_claim_evidence([claim], facts, max_quotes=MAX_QUOTES, min_overlap=MIN_OVERLAP)

    assert result["evidence_ids"] == ["a1"]
    assert result["supporting_quotes"] == ["Battery recycling plant opens in the northern region"]


def test_realistic_plan_loses_no_fact_except_by_the_cap() -> None:
    facts = [
        {"source_id": f"art-{a}", "quote": f"article {a} point {p}"}
        for a in range(ARTICLE_COUNT)
        for p in range(FACTS_PER_ARTICLE)
    ]
    claims: list[dict] = []
    for i in range(BUNDLE_COUNT):
        first, second = 2 * i, 2 * i + 1
        names = [(first, 0), (second, 0), (first, 1), (second, 1)]
        claims.append(
            _claim(
                f"bundle {i}",
                [f"art-{first}", f"art-{second}"],
                [f"article {a} point {p}" for a, p in names],
            )
        )
    leftovers = [2 * i + 1 for i in range(BUNDLE_COUNT)]
    claims.append(
        _claim(
            "leftovers",
            [f"art-{a}" for a in leftovers],
            [f"article {a} point 1" for a in leftovers],
        )
    )

    result = assign_claim_evidence(claims, facts, max_quotes=MAX_QUOTES, min_overlap=MIN_OVERLAP)

    kept = [q for c in result for q in c["supporting_quotes"]]
    assert len(kept) == len(set(kept))
    assert len(kept) == KEPT_AFTER_CAP
    assert len(result) == BUNDLE_COUNT + 1
    for claim in result:
        assert len(claim["supporting_quotes"]) <= MAX_QUOTES
        assert set(claim["quote_source_ids"]) <= set(claim["evidence_ids"])
        assert set(claim["evidence_ids"]) == set(claim["quote_source_ids"])


_TWO_FACT_SOURCE = [
    {"source_id": "a1", "quote": "Battery recycling plant opens in the northern region"},
    {"source_id": "a1", "quote": "Currency traders hedge exchange rate risk this quarter"},
]


def test_second_claim_citing_an_owned_quote_is_dropped_not_given_another_fact() -> None:
    claims = [
        _claim("A battery recycling plant opened", ["a1"], ["Battery recycling plant opens in the northern region"]),
        _claim("The plant opening again", ["a1"], ["Battery recycling plant opens in the northern region"]),
    ]

    result = assign_claim_evidence(claims, _TWO_FACT_SOURCE, max_quotes=MAX_QUOTES, min_overlap=MIN_OVERLAP)

    assert [c["claim"] for c in result] == ["A battery recycling plant opened"]


def test_paraphrased_quote_resolves_to_the_matching_fact_of_its_source() -> None:
    claim = _claim(
        "Currency traders are hedging exchange rate risk",
        ["a1"],
        ["traders hedge the exchange-rate risk in this quarter"],
    )

    [result] = assign_claim_evidence([claim], _TWO_FACT_SOURCE, max_quotes=MAX_QUOTES, min_overlap=MIN_OVERLAP)

    assert result["supporting_quotes"] == ["Currency traders hedge exchange rate risk this quarter"]
    assert result["quote_source_ids"] == ["a1"]


def test_quote_less_claim_is_dropped_when_the_remaining_fact_is_unrelated() -> None:
    claims = [
        _claim("A battery recycling plant opened", ["a1"], ["Battery recycling plant opens in the northern region"]),
        _claim("Weather stays mild across the weekend", ["a1"], []),
    ]

    result = assign_claim_evidence(claims, _TWO_FACT_SOURCE, max_quotes=MAX_QUOTES, min_overlap=MIN_OVERLAP)

    assert [c["claim"] for c in result] == ["A battery recycling plant opened"]


def test_numeric_facts_are_kept_only_when_a_kept_quote_contains_them() -> None:
    facts = [
        {"source_id": "a1", "quote": "Output grew 42% last year"},
        {"source_id": "a1", "quote": "Costs fell sharply"},
    ]
    claim = _claim("Output grew", ["a1"], ["Output grew 42% last year"], numeric_facts=["42%", "7%"])

    [result] = assign_claim_evidence([claim], facts, max_quotes=MAX_QUOTES, min_overlap=MIN_OVERLAP)

    assert result["numeric_facts"] == ["42%"]
