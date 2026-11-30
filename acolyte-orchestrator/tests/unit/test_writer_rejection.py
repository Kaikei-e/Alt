"""Writer-side rejection: a paragraph that talks about the task never becomes an accepted claim."""

from __future__ import annotations

from typing import cast

import pytest

from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.nodes.critic_node import CriticNode
from acolyte.usecase.graph.nodes.writer_node import WriterNode
from acolyte.usecase.graph.state import ReportGenerationState
from tests.unit.test_writer_critic_inputs import _state
from tests.unit.writer_markers import with_markers

_REFUSAL = "提供された証拠に基づいた執筆は不可能です。"


class ScriptedLLM:
    """Answers with ``refusal`` for claims listed in ``refuse``, plain prose otherwise."""

    def __init__(self, refuse: set[int] | None = None, refusal: str = _REFUSAL) -> None:
        self.refuse = refuse or set()
        self.refusal = refusal
        self.prompts: list[str] = []

    async def generate(self, prompt: str, **_: object) -> LLMResponse:
        self.prompts.append(prompt)
        for n in self.refuse:
            if f"<claim>分析の知見{n}" in prompt:
                return LLMResponse(text=self.refusal, model="fake")
        return LLMResponse(text=with_markers(prompt, "段落の本文である。"), model="fake")


@pytest.mark.asyncio
async def test_self_reference_paragraph_is_rejected_and_its_claim_feeds_nothing_downstream() -> None:
    llm = ScriptedLLM(refuse={2})

    result = await WriterNode(llm)(cast("ReportGenerationState", _state()))

    analysis = {p["claim_id"]: p for p in result["section_paragraphs"]["analysis"]}
    assert analysis["analysis-2"]["status"] == "rejected"
    assert analysis["analysis-2"]["body"] == ""
    assert analysis["analysis-2"]["revision_feedback"].startswith("self_reference:")
    integrated = {cid for p in result["section_paragraphs"]["conclusion"] for cid in p["source_claim_ids"]}
    assert integrated == {"analysis-1", "analysis-3", "analysis-4"}
    summary_prompt = next(p for p in llm.prompts if "<accepted_claims>" in p)
    assert "分析の知見2" not in summary_prompt


@pytest.mark.asyncio
async def test_a_rejected_paragraph_is_not_listed_among_the_claims_the_section_already_made() -> None:
    llm = ScriptedLLM(refuse={1})

    await WriterNode(llm)(cast("ReportGenerationState", _state()))

    for n in (2, 3, 4):
        prompt = next(p for p in llm.prompts if f"<claim>分析の知見{n}" in p)
        prior = prompt.split("<prior_claims>")[1].split("</prior_claims>")[0] if "<prior_claims>" in prompt else ""
        assert "分析の知見1" not in prior, n


@pytest.mark.asyncio
@pytest.mark.parametrize("rejected_claim", [1, 4])
async def test_a_kept_rejected_paragraph_is_not_listed_among_the_claims_the_section_already_made(
    rejected_claim: int,
) -> None:
    llm = ScriptedLLM()
    writer = WriterNode(llm)
    state = _state()
    state.update(await writer(cast("ReportGenerationState", state)))
    kept = state["section_paragraphs"]["analysis"][rejected_claim - 1]
    kept["status"] = "rejected"
    kept["body"] = "stale text"
    llm.prompts.clear()
    state["critique"] = {
        "claim_feedbacks": {"analysis": [{"claim_id": "analysis-3", "action": "regenerate", "reason": "retry"}]}
    }

    await writer(cast("ReportGenerationState", state))

    prompt = next(p for p in llm.prompts if "<claim>分析の知見3" in p)
    prior = prompt.split("<prior_claims>")[1].split("</prior_claims>")[0]
    assert f"分析の知見{rejected_claim}" not in prior
    assert "分析の知見2" in prior


@pytest.mark.asyncio
async def test_retry_of_a_rejected_paragraph_goes_through_the_critic_and_carries_a_concrete_reason() -> None:
    llm = ScriptedLLM(refuse={2})
    writer = WriterNode(llm)
    state = _state()
    state.update(await writer(cast("ReportGenerationState", state)))
    state.update(await CriticNode(llm)(cast("ReportGenerationState", state)))
    llm.refuse = set()
    llm.prompts.clear()

    await writer(cast("ReportGenerationState", state))

    retry = next(p for p in llm.prompts if "<claim>分析の知見2" in p)
    delta = retry.split("<delta_feedback>")[1].split("</delta_feedback>")[0]
    assert "執筆できない" in delta
    assert "analysis-2" not in delta


@pytest.mark.parametrize(
    "body",
    [
        "以下の分析ポイントについて述べる。",
        "この分析ポイント1件を整理した。",
        "supporting_quotes に基づいて述べる。",
        "分析ポイントに基づくと、市は計画を公表した。",
        "分析ポイントについて、市は計画を公表した。",
        "分析ポイントを踏まえ、市は計画を公表した。",
        "分析ポイントに従い、市は計画を公表した。",
        "分析ポイントは以下の通りである。",
    ],
)
@pytest.mark.asyncio
async def test_prompt_structure_leaks_are_rejected_by_shape(body: str) -> None:
    result = await WriterNode(ScriptedLLM(refuse={1}, refusal=f"{body}[S1]"))(cast("ReportGenerationState", _state()))

    first = result["section_paragraphs"]["analysis"][0]
    assert first["status"] == "rejected"
    assert first["revision_feedback"].startswith("citation_format_violation: prompt_structure_in_body")


@pytest.mark.parametrize(
    "body",
    [
        "市場の分析ポイントは供給網の安定である。",
        "市場の分析ポイントは三つある。",
        "警察から提供された情報によると、被害は拡大している。",
        "両社は全く無関係だと説明した。",
        "担当者は「執筆は不可能です」と答えた。",
    ],
)
@pytest.mark.asyncio
async def test_legitimate_prose_with_similar_wording_is_accepted(body: str) -> None:
    result = await WriterNode(ScriptedLLM(refuse={1}, refusal=f"{body}[S1]"))(cast("ReportGenerationState", _state()))

    assert result["section_paragraphs"]["analysis"][0]["status"] == "accepted"


@pytest.mark.asyncio
async def test_refused_summary_falls_back_to_one_deterministic_paragraph_under_the_summary_claim() -> None:
    class RefusingSummary(ScriptedLLM):
        async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
            if "<accepted_claims>" in prompt:
                self.prompts.append(prompt)
                return LLMResponse(text=_REFUSAL, model="fake")
            return await super().generate(prompt, **kwargs)

    result = await WriterNode(RefusingSummary())(cast("ReportGenerationState", _state()))

    [paragraph] = result["section_paragraphs"]["executive_summary"]
    assert paragraph["claim_id"] == "executive_summary-summary"
    assert paragraph["body"] == result["sections"]["executive_summary"]
    assert "執筆は不可能" not in paragraph["body"]
    assert "分析の知見1を述べる。" in paragraph["body"]
    assert paragraph["citations"]
    assert result["section_citations"]["executive_summary"] == paragraph["citations"]
