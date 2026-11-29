"""Unit tests for CriticNode's forced_accept flag.

The loop ends when nothing is left to send back or the pass limit is reached.
CriticNode stamps critique["forced_accept"] = True when it accepts a report
that still carries findings (a paragraph still rejected, a defect that
survived its one rewrite), so FinalizerNode can mark the persisted version
instead of recording it identically to a clean accept.
"""

from __future__ import annotations

from typing import cast

from acolyte.domain.source_map import SourceMap
from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.nodes.critic_node import MAX_REVISIONS, CriticNode
from acolyte.usecase.graph.state import ReportGenerationState

_ACCEPT_XML = "<critic><reasoning>ok</reasoning><verdict>accept</verdict></critic>"
_BODY = "ある技術の導入によって処理時間が半分に短縮された事例が報告されている。[S1]"
_OTHER_BODY = "Example市Bは同じ年に交通網の整備費として三百億円を計上し、鉄道の延伸を優先すると発表した。[S1]"


class FakeLLM:
    def __init__(self, text: str = _ACCEPT_XML) -> None:
        self._text = text
        self.call_count = 0

    async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
        self.call_count += 1
        return LLMResponse(text=self._text, model="fake")


def _state(*, revision_count: int, second_paragraph_status: str) -> ReportGenerationState:
    sm = SourceMap()
    sm.register("uuid-1", "Title 1")
    citation = {"claim_id": "a-1", "source_id": "uuid-1", "source_type": "article", "quote": "q"}
    second_body = _OTHER_BODY if second_paragraph_status == "accepted" else ""
    return cast(
        "ReportGenerationState",
        {
            "sections": {"analysis": _BODY},
            "brief": {"topic": "AI trends"},
            "outline": [{"key": "analysis", "title": "Analysis", "section_role": "analysis"}],
            "claim_plans": {"analysis": [{"claim_id": "a-1"}, {"claim_id": "a-2"}]},
            "section_paragraphs": {
                "analysis": [
                    {"claim_id": "a-1", "body": _BODY, "status": "accepted", "citations": [citation]},
                    {"claim_id": "a-2", "body": second_body, "status": second_paragraph_status, "citations": []},
                ]
            },
            "section_citations": {"analysis": [citation]},
            "source_map": sm.to_dict(),
            "revision_count": revision_count,
        },
    )


async def test_forced_accept_stamped_when_the_limit_is_reached_with_a_paragraph_still_rejected() -> None:
    llm = FakeLLM()

    result = await CriticNode(llm)(_state(revision_count=MAX_REVISIONS, second_paragraph_status="rejected"))

    assert result["critique"]["verdict"] == "accept"
    assert result["critique"]["forced_accept"] is True
    assert result["critic_warnings"] == [{"section": "analysis", "claim_id": "a-2", "code": "rejected_paragraph"}]
    assert llm.call_count == 1


async def test_forced_accept_not_stamped_while_passes_remain() -> None:
    result = await CriticNode(FakeLLM())(_state(revision_count=1, second_paragraph_status="rejected"))

    assert result["critique"]["verdict"] == "revise"
    assert "forced_accept" not in result["critique"]


async def test_forced_accept_not_stamped_when_nothing_is_left_to_fix() -> None:
    """Hitting MAX_REVISIONS on a clean report is not a forced accept."""
    result = await CriticNode(FakeLLM())(_state(revision_count=MAX_REVISIONS, second_paragraph_status="accepted"))

    assert result["critique"]["verdict"] == "accept"
    assert "forced_accept" not in result["critique"]
