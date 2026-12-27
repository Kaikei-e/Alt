"""The writer sees when each quoted article was published, so "this week" of an old article is not repeated as today."""

from __future__ import annotations

from typing import cast

import pytest

from acolyte.config.settings import Settings
from acolyte.domain.source_map import SourceMap
from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.nodes.writer_node import WriterNode
from acolyte.usecase.graph.state import ReportGenerationState


class _RecordingLLM:
    def __init__(self, text: str = "例示社は工場を開いた [S1]。") -> None:
        self._text = text
        self.prompts: list[str] = []

    async def generate(self, prompt: str, **_: object) -> LLMResponse:
        self.prompts.append(prompt)
        return LLMResponse(text=self._text, model="fake")


def _state(published_at: str | None) -> ReportGenerationState:
    sources = SourceMap()
    sources.register("uuid-1", "Title", language="en", published_at=published_at)
    claim = {
        "claim_id": "analysis-1",
        "claim": "Example Corp opened a plant this week.",
        "evidence_ids": ["uuid-1"],
        "supporting_quotes": ["Example Corp opened a plant this week."],
        "quote_source_ids": ["uuid-1"],
    }
    return cast(
        "ReportGenerationState",
        {
            "outline": [
                {"key": "analysis", "title": "Analysis", "section_role": "analysis"},
                {"key": "conclusion", "title": "Conclusion", "section_role": "conclusion"},
                {"key": "es", "title": "Summary", "section_role": "executive_summary"},
            ],
            "claim_plans": {"analysis": [claim], "conclusion": [], "es": []},
            "brief": {"topic": "topic"},
            "source_map": sources.to_dict(),
        },
    )


@pytest.mark.asyncio
async def test_quote_carries_the_publication_day_of_the_configured_timezone() -> None:
    llm = _RecordingLLM()

    await WriterNode(llm, settings=Settings(time_window_utc_offset_hours=9))(_state("2026-11-03T21:00:00Z"))

    assert '<quote source="S1" lang="en" published="2026-11-04">' in llm.prompts[0]


@pytest.mark.asyncio
@pytest.mark.parametrize("unknown", [None, ""])
async def test_quote_of_an_undated_article_has_no_publication_day(unknown: str | None) -> None:
    llm = _RecordingLLM()

    await WriterNode(llm)(_state(unknown))

    assert '<quote source="S1" lang="en">' in llm.prompts[0]


@pytest.mark.asyncio
async def test_every_section_is_told_not_to_repeat_relative_dates() -> None:
    llm = _RecordingLLM()

    await WriterNode(llm)(_state("2026-11-03T21:00:00Z"))

    paragraph, *without_dates = llm.prompts
    assert "published" in paragraph.split("ルール:")[1]
    assert len(without_dates) > 0
    assert all("相対的な日付" in prompt.split("ルール:")[1] for prompt in llm.prompts)


@pytest.mark.asyncio
async def test_paragraph_that_copies_the_publication_attribute_is_rejected() -> None:
    llm = _RecordingLLM('例示社は工場を開いた published="2026-11-04" [S1]。')

    result = await WriterNode(llm)(_state("2026-11-03T21:00:00Z"))

    assert result["section_paragraphs"]["analysis"][0]["status"] == "rejected"
