"""Unit tests for an unparseable LLM critic answer: recorded as such, never an accept, never a rewrite of everything."""

from __future__ import annotations

import pytest

from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.nodes.critic_node import CriticNode


class BadLLM:
    """Always returns unparseable output."""

    async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
        return LLMResponse(text="not xml at all {{{", model="fake")


@pytest.mark.asyncio
async def test_parse_failure_is_recorded_and_does_not_revise_everything() -> None:
    """A parse failure is not an accept verdict and nothing consumes it as a send-back."""
    node = CriticNode(BadLLM())
    state = {
        "sections": {"summary": "Some content here."},
        "brief": {"topic": "AI"},
    }
    result = await node(state)
    critique = result["critique"]
    assert critique["llm_critic"]["status"] == "parse_failed"
    assert critique["llm_critic"]["verdict"] is None
    assert critique["revise_sections"] == []
    assert result["claim_feedbacks"] == {}


class AcceptLLM:
    async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
        return LLMResponse(
            text="<critic><reasoning>Quality is good</reasoning><verdict>accept</verdict></critic>",
            model="fake",
        )


@pytest.mark.asyncio
async def test_valid_accept_passes_through() -> None:
    node = CriticNode(AcceptLLM())
    state = {
        "sections": {"summary": "Good content about AI semiconductor market."},
        "brief": {"topic": "AI semiconductor"},
    }
    result = await node(state)
    assert result["critique"]["verdict"] == "accept"
