"""Unit tests for the Critic's informational detectors and its feedback contract.

Minimum section length from the claims' evidence, paragraph citation check,
and the guarantee that accumulating warnings never turns into a send-back.
"""

from __future__ import annotations

import pytest

from acolyte.domain.critic_taxonomy import FailureMode
from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.nodes.critic_node import (
    CriticNode,
    detect_incomplete_sections,
    detect_paragraph_missing_citation,
)
from acolyte.usecase.graph.state import PlannedClaimDict, ReportGenerationState, SectionParagraphDict


class FakeLLM:
    def __init__(self, text: str = '{"reasoning":"ok","verdict":"accept","revise_sections":[],"feedback":{}}') -> None:
        self._text = text
        self.call_count = 0

    async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
        self.call_count += 1
        return LLMResponse(text=self._text, model="fake")


# --- Minimum section length ---


def test_minimum_length_is_the_one_given_per_section() -> None:
    """A section is short only against the minimum its own claims imply."""
    sections: dict[str, str] = {"analysis": "a" * 150, "executive_summary": "b" * 80}
    outline = [
        {"key": "analysis", "title": "Analysis", "section_role": "analysis"},
        {"key": "executive_summary", "title": "ES", "section_role": "executive_summary"},
    ]
    detections = detect_incomplete_sections(sections, outline, {"analysis": 151, "executive_summary": 80})
    assert [d.section_key for d in detections] == ["analysis"]
    assert detections[0].mode == FailureMode.FM3_INCOMPLETE_INFORMATION
    assert detect_incomplete_sections(sections, outline, {"analysis": 150, "executive_summary": 80}) == []


def test_missing_section_is_reported_regardless_of_minimum() -> None:
    detections = detect_incomplete_sections({}, [{"key": "analysis", "section_role": "analysis"}], {"analysis": 0})
    assert [d.description for d in detections] == ["Section 'analysis' is missing"]


# --- Paragraph-level citation check (FM13) ---


def test_paragraph_missing_citation_must_cite() -> None:
    """must_cite=True + no citation in paragraph → FM13 warning."""
    section_paragraphs: dict[str, list[SectionParagraphDict]] = {
        "analysis": [
            {"claim_id": "a-1", "body": "Some text.", "citations": []},
        ],
    }
    claim_plans: dict[str, list[PlannedClaimDict]] = {
        "analysis": [
            {"claim_id": "a-1", "must_cite": True, "evidence_ids": ["art-1"]},
        ],
    }
    detections = detect_paragraph_missing_citation(section_paragraphs, claim_plans)
    assert len(detections) == 1
    assert detections[0].mode == FailureMode.FM13_PARAGRAPH_MISSING_CITATION
    assert detections[0].severity == "warning"


def test_paragraph_missing_citation_not_triggered_when_cited() -> None:
    """must_cite=True + citation present → no FM13."""
    section_paragraphs: dict[str, list[SectionParagraphDict]] = {
        "analysis": [
            {"claim_id": "a-1", "body": "Some text [1].", "citations": [{"source_id": "art-1"}]},
        ],
    }
    claim_plans: dict[str, list[PlannedClaimDict]] = {
        "analysis": [
            {"claim_id": "a-1", "must_cite": True, "evidence_ids": ["art-1"]},
        ],
    }
    detections = detect_paragraph_missing_citation(section_paragraphs, claim_plans)
    assert len(detections) == 0


# --- Feedback contract ---


@pytest.mark.asyncio
async def test_writer_rejected_paragraph_gets_regenerate_feedback_with_a_concrete_reason() -> None:
    node = CriticNode(FakeLLM())
    state: ReportGenerationState = {
        "sections": {"analysis": ""},
        "brief": {"topic": "AI trends"},
        "outline": [{"key": "analysis", "title": "Analysis", "section_role": "analysis"}],
        "claim_plans": {"analysis": [{"claim_id": "a-1", "must_cite": True}]},
        "section_paragraphs": {
            "analysis": [
                {
                    "claim_id": "a-1",
                    "body": "",
                    "status": "rejected",
                    "citations": [],
                    "revision_feedback": "empty_response",
                }
            ],
        },
    }
    result = await node(state)
    [feedback] = result["claim_feedbacks"]["analysis"]
    assert feedback["claim_id"] == "a-1"
    assert feedback["action"] == "regenerate"
    assert "空" in feedback["reason"]
    assert "a-1" not in feedback["reason"]


@pytest.mark.asyncio
async def test_accumulating_warnings_are_never_promoted_to_a_send_back() -> None:
    llm = FakeLLM()
    node = CriticNode(llm)
    state: ReportGenerationState = {
        "sections": {"analysis": "短い本文である。"},
        "brief": {"topic": "AI trends"},
        "outline": [{"key": "analysis", "title": "Analysis", "section_role": "analysis", "min_citations": 3}],
        "claim_plans": {"analysis": [{"claim_id": "a-1", "must_cite": True, "supporting_quotes": ["q"] * 3}]},
        "section_paragraphs": {
            "analysis": [{"claim_id": "a-1", "body": "短い本文である。", "status": "accepted", "citations": []}],
        },
        "section_citations": {"analysis": []},
        "revision_count": 1,
    }
    result = await node(state)
    modes = [fm["mode"] for fm in result["failure_modes"]]
    assert {"incomplete_info", "insufficient_citations", "paragraph_missing_citation"} <= set(modes)
    assert result["critique"]["verdict"] == "accept"


@pytest.mark.asyncio
async def test_llm_critic_is_deferred_while_remediation_is_pending_and_runs_on_the_final_body() -> None:
    llm = FakeLLM()
    node = CriticNode(llm)
    state: ReportGenerationState = {
        "sections": {"analysis": ""},
        "brief": {"topic": "AI trends"},
        "outline": [{"key": "analysis", "title": "Analysis", "section_role": "analysis"}],
        "claim_plans": {"analysis": [{"claim_id": "a-1", "must_cite": True}]},
        "section_paragraphs": {
            "analysis": [
                {
                    "claim_id": "a-1",
                    "body": "",
                    "status": "rejected",
                    "citations": [],
                    "revision_feedback": "empty_response",
                }
            ],
        },
        "revision_count": 1,
    }
    first = await node(state)
    assert llm.call_count == 0
    assert first["critique"]["verdict"] == "revise"
