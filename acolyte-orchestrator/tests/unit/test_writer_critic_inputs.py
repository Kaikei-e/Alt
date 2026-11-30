"""Writer: how it consumes the critic's remediation (dropped claims, one-shot feedback) and scoped rewrites."""

from __future__ import annotations

from typing import cast

import pytest

from acolyte.domain.source_map import SourceMap
from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.nodes.writer_node import WriterNode
from acolyte.usecase.graph.state import ReportGenerationState
from tests.unit.writer_markers import with_markers

_ES_KEY = "executive_summary"
ANALYSIS_CLAIM_COUNT = 4
CONCLUSION_CLAIM_COUNT = 2
REFORMED_PASS_CALLS = 2


class RecordingLLM:
    def __init__(self) -> None:
        self.prompts: list[str] = []

    async def generate(self, prompt: str, **_: object) -> LLMResponse:
        self.prompts.append(prompt)
        return LLMResponse(text=with_markers(prompt, f"段落{len(self.prompts)}の本文である。"), model="fake")


def _claims() -> list[dict]:
    return [
        {
            "claim_id": f"analysis-{n}",
            "claim": f"分析の知見{n}を述べる。",
            "claim_type": "factual",
            "evidence_ids": [f"uuid-{n}"],
            "supporting_quotes": [f"synthetic quote number {n}"],
            "quote_source_ids": [f"uuid-{n}"],
            "numeric_facts": [],
            "novelty_against": [],
            "must_cite": True,
        }
        for n in range(1, 5)
    ]


def _state() -> dict:
    sm = SourceMap()
    for n in range(1, 5):
        sm.register(f"uuid-{n}", f"Title {n}", language="ja")
    return {
        "outline": [
            {"key": _ES_KEY, "title": "Executive Summary", "section_role": "executive_summary"},
            {"key": "analysis", "title": "Analysis", "section_role": "analysis"},
            {"key": "conclusion", "title": "Conclusion", "section_role": "conclusion", "max_claims": 5},
        ],
        "claim_plans": {"analysis": _claims(), "conclusion": [], _ES_KEY: []},
        "brief": {"topic": "海外の電池リサイクル政策の最新動向について教えてください"},
        "sections": {},
        "source_map": sm.to_dict(),
    }


async def _first_pass() -> tuple[WriterNode, RecordingLLM, dict]:
    llm = RecordingLLM()
    writer = WriterNode(llm)
    state = _state()
    state.update(await writer(cast("ReportGenerationState", state)))
    llm.prompts.clear()
    return writer, llm, state


@pytest.mark.asyncio
async def test_dropped_analysis_claim_is_removed_and_conclusion_is_reformed_without_other_calls() -> None:
    writer, llm, state = await _first_pass()
    state["dropped_claim_ids"] = {"analysis": ["analysis-2"]}

    result = await writer(cast("ReportGenerationState", state))

    assert [p["claim_id"] for p in result["section_paragraphs"]["analysis"]] == [
        "analysis-1",
        "analysis-3",
        "analysis-4",
    ]
    assert [c["claim_id"] for c in result["claim_plans"]["analysis"]] == ["analysis-1", "analysis-3", "analysis-4"]
    analysis_prompts = [p for p in llm.prompts if "<claim>分析の知見" in p]
    assert analysis_prompts == []
    conclusion_sources = {cid for p in result["section_paragraphs"]["conclusion"] for cid in p["source_claim_ids"]}
    assert conclusion_sources == {"analysis-1", "analysis-3", "analysis-4"}
    assert len(llm.prompts) == REFORMED_PASS_CALLS  # the re-formed conclusion paragraph and the summary


@pytest.mark.asyncio
async def test_dropped_conclusion_claim_is_not_rebuilt() -> None:
    writer, _, state = await _first_pass()
    first_ids = [c["claim_id"] for c in state["claim_plans"]["conclusion"]]
    assert len(first_ids) == CONCLUSION_CLAIM_COUNT
    state["dropped_claim_ids"] = {"conclusion": [first_ids[0]]}

    result = await writer(cast("ReportGenerationState", state))

    assert [p["claim_id"] for p in result["section_paragraphs"]["conclusion"]] == [first_ids[1]]
    assert [c["claim_id"] for c in result["claim_plans"]["conclusion"]] == [first_ids[1]]


@pytest.mark.asyncio
async def test_summary_rewrite_feedback_reaches_the_summary_prompt() -> None:
    writer, llm, state = await _first_pass()
    summary_id = f"{_ES_KEY}-summary"
    state["critique"] = {
        "claim_feedbacks": {_ES_KEY: [{"claim_id": summary_id, "action": "regenerate", "reason": "FEEDBACK-MARKER"}]}
    }

    await writer(cast("ReportGenerationState", state))

    assert len(llm.prompts) == 1
    assert "FEEDBACK-MARKER" in llm.prompts[0]


@pytest.mark.asyncio
async def test_writer_leaves_best_revision_selection_to_the_critic() -> None:
    _, _, state = await _first_pass()
    assert "best_sections" not in state
    assert "best_section_metrics" not in state
    assert "best_section_citations" not in state


@pytest.mark.asyncio
async def test_write_sections_regenerates_only_the_requested_section() -> None:
    writer, llm, state = await _first_pass()
    state["section_paragraphs"] = {**state["section_paragraphs"], "analysis": []}
    before_conclusion = state["sections"]["conclusion"]
    before_summary = state["sections"][_ES_KEY]

    result = await writer.write_sections(cast("ReportGenerationState", state), only_sections={"analysis"})

    assert len(llm.prompts) == ANALYSIS_CLAIM_COUNT
    assert all("<claim>分析の知見" in p for p in llm.prompts)
    assert result["sections"]["conclusion"] == before_conclusion
    assert result["sections"][_ES_KEY] == before_summary
    assert len(result["section_paragraphs"]["analysis"]) == ANALYSIS_CLAIM_COUNT


@pytest.mark.asyncio
async def test_missing_claim_plans_fail_loudly() -> None:
    state = _state()
    del state["claim_plans"]
    with pytest.raises(RuntimeError, match="claim_plans"):
        await WriterNode(RecordingLLM())(cast("ReportGenerationState", state))
