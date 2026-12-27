"""A planned claim keeps the names and numbers of its quotes, or becomes the quotes (synthetic text only)."""

from __future__ import annotations

from typing import cast

import pytest
from structlog.testing import capture_logs

from acolyte.domain.claim_assignment import assign_claim_evidence
from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.nodes.section_planner_node import SectionPlannerNode
from acolyte.usecase.graph.state import ReportGenerationState

_NAMED_QUOTE = "アナリストの例山例子氏は、Example国の政権が対立を体制の争いと見ていると述べた。"
_NAMELESS_CLAIM = "一部のアナリストは、政権が対立を体制の争いと見ていると述べている。"


def _planned_text(claim: str, quotes: list[str]) -> str:
    facts = [{"source_id": f"s{i}", "quote": quote} for i, quote in enumerate(quotes)]
    planned = {"claim": claim, "evidence_ids": [f["source_id"] for f in facts], "supporting_quotes": quotes}
    [result] = assign_claim_evidence([planned], facts, max_quotes=3, min_overlap=0.4)
    return result["claim"]


@pytest.mark.parametrize(
    ("quote", "claim"),
    [
        pytest.param(_NAMED_QUOTE, _NAMELESS_CLAIM, id="person-and-country-lost"),
        pytest.param("サンプル県の工場で火災が起きた。", "工場で火災が起きた。", id="katakana-place-lost"),
        pytest.param("例示市の議会が予算を可決した。", "議会が予算を可決した。", id="kanji-place-lost"),
        pytest.param("この事故で30人が負傷した。", "この事故で多くの負傷者が出た。", id="number-lost"),
        pytest.param("この事故で30人が負傷した。", "この事故で300人が負傷した。", id="number-changed"),
        pytest.param(
            "Example Corp recalled 12,000 cars in Exampleville.",
            "An automaker recalled 12,000 cars.",
            id="english-lost",
        ),
        pytest.param("The U.S. delayed the vote.", "The government delayed the vote.", id="initialism-lost"),
        pytest.param("Officials met on Monday.", "US officials met on Monday.", id="country-added"),
        pytest.param(
            "AIが書いたコードにも同じ穴がある。", "AIが書いたコードは新しい攻撃のパターンを生む。", id="notion-added"
        ),
        pytest.param("Example Corp opened a plant.", "例示社は工場を開いた。", id="other-language"),
    ],
)
def test_claim_that_drifted_from_its_quote_becomes_the_quote(quote: str, claim: str) -> None:
    assert _planned_text(claim, [quote]) == quote


@pytest.mark.parametrize(
    ("quote", "claim"),
    [
        pytest.param(
            "Example Corp recalled 12,000 cars in Exampleville.",
            "In Exampleville, 12000 cars were recalled by Example Corp.",
            id="reordered",
        ),
        pytest.param("売上は３０％増えた。", "売上が30%増加した。", id="full-width-number"),
        pytest.param("The U.S. and the EU signed the pact.", "US and EU sign a pact", id="initialism"),
        pytest.param(
            "政府は同市の要請を受けて、都市の支援を決めた。",
            "要請に応じた支援が決まった。",
            id="common-nouns-are-not-names",
        ),
        pytest.param("However, the vote was delayed.", "The vote was delayed.", id="sentence-opener-is-not-a-name"),
    ],
)
def test_claim_that_keeps_every_name_and_number_is_left_alone(quote: str, claim: str) -> None:
    assert _planned_text(claim, [quote]) == claim


def test_claim_over_two_quotes_must_keep_the_names_of_both() -> None:
    quotes = ["サンプル県は休校を決めた。", "モデル県は授業を続ける。"]

    assert _planned_text("サンプル県は休校、モデル県は授業継続と判断が分かれた。", quotes).startswith(
        "サンプル県は休校、"
    )
    assert _planned_text("サンプル県などで対応が分かれた。", quotes) == " ".join(quotes)


class _ScriptedLLM:
    def __init__(self, analysis: str) -> None:
        self._analysis = analysis
        self.prompts: list[str] = []

    async def generate(self, prompt: str, **_: object) -> LLMResponse:
        self.prompts.append(prompt)
        return LLMResponse(text="" if "synthesis planner" in prompt else self._analysis, model="fake")


def _state() -> ReportGenerationState:
    return cast(
        "ReportGenerationState",
        {
            "outline": [
                {"key": "analysis", "title": "Analysis", "section_role": "analysis"},
                {"key": "conclusion", "title": "Conclusion", "section_role": "conclusion"},
                {"key": "es", "title": "Summary", "section_role": "executive_summary"},
            ],
            "curated_by_section": {"analysis": [{"id": "a1"}]},
            "extracted_facts": [{"claim": _NAMELESS_CLAIM, "source_id": "a1", "quote": _NAMED_QUOTE}],
            "brief": {"topic": "topic"},
        },
    )


_DRIFTED_PLAN = (
    f"<section_plan><reasoning>r</reasoning><claim><text>{_NAMELESS_CLAIM}</text><claim_type>factual</claim_type>"
    f"<evidence_id>a1</evidence_id><supporting_quote>{_NAMED_QUOTE}</supporting_quote></claim></section_plan>"
)


@pytest.mark.asyncio
async def test_conclusion_and_summary_are_planned_from_the_restored_claim() -> None:
    llm = _ScriptedLLM(_DRIFTED_PLAN)

    with capture_logs() as logs:
        result = await SectionPlannerNode(llm)(_state())

    plans = result["claim_plans"]
    assert [c["claim"] for c in plans["analysis"]] == [_NAMED_QUOTE]
    assert {c["claim"] for c in [*plans["conclusion"], *plans["es"]]} == {_NAMED_QUOTE}
    [event] = [e for e in logs if e["event"] == "section_claims_restored"]
    assert (event["section_key"], event["restored"], event["claims"]) == ("analysis", 1, 1)


@pytest.mark.asyncio
async def test_conclusion_planner_is_not_shown_a_restored_claim_twice() -> None:
    llm = _ScriptedLLM(_DRIFTED_PLAN)

    await SectionPlannerNode(llm)(_state())

    conclusion_prompt = next(p for p in llm.prompts if "synthesis planner" in p)
    assert conclusion_prompt.count(_NAMED_QUOTE) == 1


@pytest.mark.asyncio
async def test_fallback_plan_built_from_facts_also_keeps_the_names() -> None:
    result = await SectionPlannerNode(_ScriptedLLM("not xml"))(_state())

    assert [c["claim"] for c in result["claim_plans"]["analysis"]] == [_NAMED_QUOTE]
