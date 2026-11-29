"""SectionPlanner: evidence-bundle analysis claims and integrated conclusion claims."""

from __future__ import annotations

from typing import cast

import pytest

from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.nodes.section_planner_node import (
    CONCLUSION_PLANNER_PROMPT,
    SECTION_PLANNER_PROMPT,
    SectionPlannerNode,
    _deterministic_analysis_claims,
    _deterministic_conclusion_claims,
)
from acolyte.usecase.graph.state import ReportGenerationState

MAX_QUOTES = 3
PAIR = 2


def _fact(source: str, quote: str, claim: str = "fact", **extra: object) -> dict:
    return {
        "claim": claim,
        "source_id": source,
        "verbatim_quote": quote,
        "confidence": "high",
        "data_type": "quote",
        **extra,
    }


def _plan_xml(claims: list[dict]) -> str:
    blocks = []
    for c in claims:
        eids = "".join(f"<evidence_id>{e}</evidence_id>" for e in c["evidence_ids"])
        quotes = "".join(f"<supporting_quote>{q}</supporting_quote>" for q in c.get("quotes", []))
        sources = "".join(f"<source_claim>{s}</source_claim>" for s in c.get("source_claims", []))
        blocks.append(
            f"<claim><text>{c['text']}</text><claim_type>{c.get('type', 'factual')}</claim_type>"
            f"{eids}{quotes}{sources}<must_cite>true</must_cite></claim>"
        )
    return f"<section_plan><reasoning>r</reasoning>{''.join(blocks)}</section_plan>"


class ScriptedLLM:
    def __init__(self, analysis: str, conclusion: str = "") -> None:
        self._analysis = analysis
        self._conclusion = conclusion
        self.prompts: list[str] = []

    async def generate(self, prompt: str, **_: object) -> LLMResponse:
        self.prompts.append(prompt)
        text = self._conclusion if "synthesis planner" in prompt else self._analysis
        return LLMResponse(text=text, model="fake")


def _state(facts: list[dict], outline: list[dict]) -> ReportGenerationState:
    ids = [{"id": f["source_id"]} for f in facts]
    return cast(
        "ReportGenerationState",
        {
            "outline": outline,
            "curated_by_section": {"analysis": ids, "conclusion": ids},
            "extracted_facts": facts,
            "brief": {"topic": "topic"},
        },
    )


_ANALYSIS_ONLY = [{"key": "analysis", "title": "Analysis", "section_role": "analysis"}]
_WITH_CONCLUSION = [*_ANALYSIS_ONLY, {"key": "conclusion", "title": "Conclusion", "section_role": "conclusion"}]


def test_analysis_prompt_asks_for_multi_source_bundles_with_each_fact_used_once() -> None:
    assert SECTION_PLANNER_PROMPT.count("<evidence_id>") >= MAX_QUOTES - 1
    assert SECTION_PLANNER_PROMPT.count("<supporting_quote>") >= MAX_QUOTES - 1
    assert "more than one source" in SECTION_PLANNER_PROMPT
    assert "exactly one claim" in SECTION_PLANNER_PROMPT


def test_conclusion_prompt_references_analysis_claims_by_id() -> None:
    assert "<source_claim>" in CONCLUSION_PLANNER_PROMPT
    assert "recommend" in CONCLUSION_PLANNER_PROMPT.lower()
    assert "open questions" in CONCLUSION_PLANNER_PROMPT


@pytest.mark.asyncio
async def test_analysis_claims_never_share_evidence_ids() -> None:
    facts = [_fact("a1", "qa"), _fact("b2", "qb"), _fact("c3", "qc")]
    llm = ScriptedLLM(
        _plan_xml(
            [
                {"text": "first", "evidence_ids": ["a1", "b2"], "quotes": ["qa", "qb"]},
                {"text": "second", "evidence_ids": ["b2", "c3"], "quotes": ["qb", "qc"]},
                {"text": "third", "evidence_ids": ["a1"], "quotes": ["qa"]},
            ]
        )
    )

    result = await SectionPlannerNode(llm)(_state(facts, _ANALYSIS_ONLY))

    claims = result["claim_plans"]["analysis"]
    assert [c["evidence_ids"] for c in claims] == [["a1", "b2"], ["c3"]]
    assert [c["claim_id"] for c in claims] == ["analysis-1", "analysis-2"]
    assert claims[0]["quote_source_ids"] == ["a1", "b2"]


@pytest.mark.asyncio
async def test_analysis_claim_quotes_are_capped_fairly() -> None:
    facts = [_fact(f"s{i}", f"quote {i}") for i in range(5)]
    llm = ScriptedLLM(
        _plan_xml(
            [
                {
                    "text": "bundle",
                    "evidence_ids": [f"s{i}" for i in range(5)],
                    "quotes": [f"quote {i}" for i in range(5)],
                }
            ]
        )
    )

    result = await SectionPlannerNode(llm)(_state(facts, _ANALYSIS_ONLY))

    [claim] = result["claim_plans"]["analysis"]
    assert len(claim["supporting_quotes"]) == MAX_QUOTES
    assert claim["evidence_ids"] == ["s0", "s1", "s2"]


@pytest.mark.asyncio
async def test_conclusion_claims_record_the_analysis_claims_they_integrate() -> None:
    facts = [_fact("a1", "qa"), _fact("b2", "qb"), _fact("c3", "qc")]
    analysis = _plan_xml(
        [
            {"text": "A", "evidence_ids": ["a1"], "quotes": ["qa"]},
            {"text": "B", "evidence_ids": ["b2"], "quotes": ["qb"]},
            {"text": "C", "evidence_ids": ["c3"], "quotes": ["qc"]},
        ]
    )
    conclusion = _plan_xml(
        [
            {
                "text": "AB integrated",
                "type": "synthesis",
                "evidence_ids": [],
                "source_claims": ["analysis-1", "analysis-2"],
            },
            {"text": "by evidence only", "type": "synthesis", "evidence_ids": ["b2", "c3"]},
        ]
    )
    llm = ScriptedLLM(analysis, conclusion)

    result = await SectionPlannerNode(llm)(_state(facts, _WITH_CONCLUSION))

    first, second = result["claim_plans"]["conclusion"]
    assert first["source_claim_ids"] == ["analysis-1", "analysis-2"]
    assert second["source_claim_ids"] == ["analysis-2", "analysis-3"]
    assert "analysis-1" in llm.prompts[1]


def test_analysis_fallback_makes_one_claim_per_fact_spread_across_sources() -> None:
    facts = [
        _fact("a1", "q1", "first fact"),
        _fact("a1", "q2", "second fact"),
        _fact("a1", "q3", "third fact"),
        _fact("b2", "q4", "fourth fact"),
    ]

    result = _deterministic_analysis_claims(facts, max_claims=3)

    assert len(result) == MAX_QUOTES
    assert all(len(c["supporting_quotes"]) == 1 for c in result)
    assert {eid for c in result for eid in c["evidence_ids"]} == {"a1", "b2"}
    assert len({c["supporting_quotes"][0] for c in result}) == MAX_QUOTES


def test_conclusion_fallback_integrates_analysis_claims() -> None:
    analysis = [
        {
            "claim_id": f"analysis-{i}",
            "claim": f"finding {i}",
            "evidence_ids": [f"e{i}"],
            "supporting_quotes": [f"q{i}"],
        }
        for i in range(1, 5)
    ]

    result = _deterministic_conclusion_claims(analysis, [], max_claims=5)

    assert all(len(c["source_claim_ids"]) >= PAIR for c in result)
    assert sorted(cid for c in result for cid in c["source_claim_ids"]) == [f"analysis-{i}" for i in range(1, 5)]


def test_analysis_prompt_forbids_reusing_a_quote_but_allows_the_same_article() -> None:
    assert "same quote" in SECTION_PLANNER_PROMPT
    assert "same article may support different claims" in SECTION_PLANNER_PROMPT


@pytest.mark.asyncio
async def test_two_claims_from_one_article_keep_their_own_facts() -> None:
    facts = [_fact("a1", "first point"), _fact("a1", "second point")]
    llm = ScriptedLLM(
        _plan_xml(
            [
                {"text": "one", "evidence_ids": ["a1"], "quotes": ["first point"]},
                {"text": "two", "evidence_ids": ["a1"], "quotes": ["second point"]},
            ]
        )
    )

    result = await SectionPlannerNode(llm)(_state(facts, _ANALYSIS_ONLY))

    assert [c["supporting_quotes"] for c in result["claim_plans"]["analysis"]] == [["first point"], ["second point"]]


@pytest.mark.asyncio
async def test_executive_summary_is_planned_without_an_llm_call() -> None:
    facts = [_fact("a1", "qa"), _fact("b2", "qb")]
    analysis = _plan_xml(
        [
            {"text": "A", "evidence_ids": ["a1"], "quotes": ["qa"]},
            {"text": "B", "evidence_ids": ["b2"], "quotes": ["qb"]},
        ]
    )
    conclusion = _plan_xml(
        [{"text": "AB", "type": "synthesis", "evidence_ids": [], "source_claims": ["analysis-1", "analysis-2"]}]
    )
    llm = ScriptedLLM(analysis, conclusion)
    outline = [*_WITH_CONCLUSION, {"key": "executive_summary", "title": "Summary", "section_role": "executive_summary"}]

    result = await SectionPlannerNode(llm)(_state(facts, outline))

    assert len(llm.prompts) == PAIR
    assert result["claim_plans"]["executive_summary"]


@pytest.mark.asyncio
async def test_planner_keeps_its_conclusion_plan_in_its_own_state_key() -> None:
    facts = [_fact("a1", "qa"), _fact("b2", "qb")]
    analysis = _plan_xml(
        [
            {"text": "A", "evidence_ids": ["a1"], "quotes": ["qa"]},
            {"text": "B", "evidence_ids": ["b2"], "quotes": ["qb"]},
        ]
    )
    conclusion = _plan_xml(
        [{"text": "AB", "type": "synthesis", "evidence_ids": [], "source_claims": ["analysis-1", "analysis-2"]}]
    )

    result = await SectionPlannerNode(ScriptedLLM(analysis, conclusion))(_state(facts, _WITH_CONCLUSION))

    planned = result["planned_synthesis_claims"]["conclusion"]
    assert planned == result["claim_plans"]["conclusion"]
    assert planned[0]["source_claim_ids"] == ["analysis-1", "analysis-2"]


@pytest.mark.asyncio
async def test_conclusion_planner_gets_the_derived_subject_not_the_raw_request() -> None:
    facts = [_fact("a1", "qa"), _fact("b2", "qb")]
    analysis = _plan_xml(
        [
            {"text": "A", "evidence_ids": ["a1"], "quotes": ["qa"]},
            {"text": "B", "evidence_ids": ["b2"], "quotes": ["qb"]},
        ]
    )
    state = _state(facts, _WITH_CONCLUSION)
    state["brief"] = {"topic": "海外の電池リサイクル政策について教えてください"}
    llm = ScriptedLLM(analysis, "")

    await SectionPlannerNode(llm)(state)

    prompt = next(p for p in llm.prompts if "synthesis planner" in p)
    assert "<subject>海外の電池リサイクル政策</subject>" in prompt
    assert "教えてください" not in prompt
    assert "<topic>" not in prompt


@pytest.mark.asyncio
async def test_conclusion_planner_omits_the_subject_when_none_can_be_derived() -> None:
    facts = [_fact("a1", "qa"), _fact("b2", "qb")]
    analysis = _plan_xml(
        [
            {"text": "A", "evidence_ids": ["a1"], "quotes": ["qa"]},
            {"text": "B", "evidence_ids": ["b2"], "quotes": ["qb"]},
        ]
    )
    state = _state(facts, _WITH_CONCLUSION)
    state["brief"] = {"topic": "海外の電池リサイクル政策が変わっているか"}
    llm = ScriptedLLM(analysis, "")

    await SectionPlannerNode(llm)(state)

    prompt = next(p for p in llm.prompts if "synthesis planner" in p)
    assert "<subject>" not in prompt
    assert "電池リサイクル" not in prompt


def test_conclusion_without_any_input_stays_empty() -> None:
    assert _deterministic_conclusion_claims([], [], topic="") == []
