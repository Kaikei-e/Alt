"""Unit tests for QuoteSelectorNode — selects verbatim quotes per article per section."""

from __future__ import annotations

import json

import pytest
from structlog.testing import capture_logs

from acolyte.domain.article_text import html_to_text
from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.nodes.quote_selector_node import QuoteSelectorNode
from acolyte.usecase.graph.state import ReportGenerationState
from tests.quote_policy import TEST_QUOTE_POLICY

MIN_REMAINING_ARTICLE_QUOTES = 2
MAX_QUOTES_PER_ARTICLE = 3
MAX_QUOTE_CHAR_LEN = 200
MAX_QUOTE_SELECTOR_NUM_PREDICT = 1024


class FakeLLM:
    def __init__(self, response_text: str = "") -> None:
        self._response_text = response_text
        self.calls: list[dict] = []

    async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
        self.calls.append({"prompt": prompt, **kwargs})
        return LLMResponse(text=self._response_text, model="fake")


def _make_quote_response(quotes: list[dict]) -> str:
    return json.dumps({"reasoning": "selected", "quotes": quotes})


def _base_state(
    curated: dict | None = None,
    hydrated: dict | None = None,
    compressed: dict | None = None,
    outline: list | None = None,
) -> ReportGenerationState:
    return {
        "curated_by_section": curated or {},
        "hydrated_evidence": hydrated or {},
        "compressed_evidence": compressed or {},
        "outline": outline or [{"key": "analysis", "search_queries": ["AI trends"]}],
    }


@pytest.mark.asyncio
async def test_produces_quotes_from_article() -> None:
    """1 article × 1 section → selected_quotes has entries with correct source_id."""
    llm = FakeLLM("")
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)

    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Report"}]},
        hydrated={"art-1": "AI market grew 20%. NVIDIA leads GPU."},
    )
    result = await node(state)

    quotes = result["selected_quotes"]
    assert len(quotes) >= 1
    assert all(q["source_id"] == "art-1" for q in quotes)


@pytest.mark.asyncio
async def test_fallback_extracts_sentences() -> None:
    """When LLM fails, sentence extraction produces quotes."""
    llm = FakeLLM("invalid json")
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)

    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Report"}]},
        hydrated={"art-1": "First sentence about AI.\nSecond sentence about GPUs."},
    )
    result = await node(state)

    quotes = result["selected_quotes"]
    assert len(quotes) >= 1
    assert quotes[0]["source_id"] == "art-1"


@pytest.mark.asyncio
async def test_one_article_failure_doesnt_stop_others() -> None:
    """3 articles, LLM fails on art-2 → other articles still produce quotes."""
    call_count = 0

    class FailForArt2(FakeLLM):
        async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
            nonlocal call_count
            call_count += 1
            if "art-2" in prompt:
                raise TimeoutError("ReadTimeout")
            return LLMResponse(
                text=_make_quote_response(
                    [
                        {
                            "text": "The article reported results in 2026.",
                            "source_id": "art-1" if "art-1" in prompt else "art-3",
                        }
                    ]
                ),
                model="fake",
            )

    node = QuoteSelectorNode(FailForArt2(), policy=TEST_QUOTE_POLICY)
    state = _base_state(
        curated={
            "analysis": [
                {"id": "art-1", "title": "A1"},
                {"id": "art-2", "title": "A2"},
                {"id": "art-3", "title": "A3"},
            ]
        },
        hydrated={
            "art-1": "The first article reported results in 2026.",
            "art-2": "The second article reported results in 2026.",
            "art-3": "The third article reported results in 2026.",
        },
    )
    result = await node(state)

    # art-1 and art-3 should have quotes; art-2 uses fallback
    assert len(result["selected_quotes"]) >= MIN_REMAINING_ARTICLE_QUOTES


@pytest.mark.asyncio
async def test_empty_evidence_produces_empty() -> None:
    """No curated articles → selected_quotes=[]."""
    node = QuoteSelectorNode(FakeLLM(), policy=TEST_QUOTE_POLICY)
    result = await node(_base_state())
    assert result["selected_quotes"] == []


# --- Heuristic primary path tests ---


@pytest.mark.asyncio
async def test_heuristic_primary_no_llm_call() -> None:
    """Primary heuristic path should NOT call LLM."""
    llm = FakeLLM("should not be called")
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)
    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Report"}]},
        hydrated={"art-1": "AI market grew 20%. NVIDIA leads GPU. Other stuff."},
    )
    result = await node(state)
    assert len(result["selected_quotes"]) >= 1
    assert len(llm.calls) == 0


@pytest.mark.asyncio
async def test_heuristic_japanese_article() -> None:
    """Japanese article produces quotes via heuristic without LLM."""
    llm = FakeLLM("")
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)
    body = (
        "NVIDIAは2026年第1四半期にBlackwell Ultra GPUの量産を開始した。\n"
        "この新チップは推論性能が約3倍に向上している。\n"
        "AMDはMI400シリーズを発表した。"
    )
    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "GPU Report"}]},
        hydrated={"art-1": body},
        outline=[{"key": "analysis", "search_queries": ["NVIDIA GPU チップ"]}],
    )
    result = await node(state)
    quotes = result["selected_quotes"]
    assert len(quotes) >= 1
    assert all(q["source_id"] == "art-1" for q in quotes)
    assert len(llm.calls) == 0


@pytest.mark.asyncio
async def test_heuristic_newline_heavy_article() -> None:
    """Newline-heavy article (bullet points) produces quotes."""
    llm = FakeLLM("")
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)
    body = (
        "Key Findings\n• AI chip market grows 45%\n• NVIDIA market share 80%\n• AMD catching up\n• Intel enters market"
    )
    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Bullets"}]},
        hydrated={"art-1": body},
        outline=[{"key": "analysis", "search_queries": ["AI chip market"]}],
    )
    result = await node(state)
    quotes = result["selected_quotes"]
    assert 1 <= len(quotes) <= MAX_QUOTES_PER_ARTICLE
    assert len(llm.calls) == 0


@pytest.mark.asyncio
async def test_heuristic_punctuation_heavy_article() -> None:
    """Punctuation-heavy article (abbreviations, decimals) produces quotes."""
    llm = FakeLLM("")
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)
    body = "U.S. chip exports rose 3.14%. The A.I. market hit $100B. TSMC's N3E process yields 92.5%."
    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Data"}]},
        hydrated={"art-1": body},
        outline=[{"key": "analysis", "search_queries": ["chip exports market"]}],
    )
    result = await node(state)
    quotes = result["selected_quotes"]
    assert len(quotes) >= 1
    assert len(llm.calls) == 0


@pytest.mark.asyncio
async def test_heuristic_quote_count_capped() -> None:
    """Heuristic returns at most 3 quotes per article."""
    llm = FakeLLM("")
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)
    body = "\n".join([f"Sentence {i} about AI chips." for i in range(20)])
    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Long"}]},
        hydrated={"art-1": body},
    )
    result = await node(state)
    quotes = result["selected_quotes"]
    assert len(quotes) <= MAX_QUOTES_PER_ARTICLE


@pytest.mark.asyncio
async def test_heuristic_quote_length_capped() -> None:
    """Each heuristic quote text is at most 200 chars."""
    llm = FakeLLM("")
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)
    body = "A" * 500 + " about AI.\nShort AI fact."
    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Long sent"}]},
        hydrated={"art-1": body},
    )
    result = await node(state)
    assert result["selected_quotes"], "heuristic must select at least one quote for a long body"
    for q in result["selected_quotes"]:
        assert len(q["text"]) <= MAX_QUOTE_CHAR_LEN


@pytest.mark.asyncio
async def test_offsets_verified_against_raw_hydrated_body() -> None:
    """Offsets must be verified against raw hydrated body, not compressed."""
    llm = FakeLLM("")
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)
    raw_body = "Prefix text. AI chip market is booming in 2026. Suffix text."
    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Report"}]},
        hydrated={"art-1": raw_body},
        compressed={"art-1": [{"text": "AI chip market is booming", "char_offset": 14, "relevance_score": 0.8}]},
        outline=[{"key": "analysis", "search_queries": ["AI chip"]}],
    )
    result = await node(state)
    assert result["selected_quotes"], "must select at least one quote to verify offsets against"
    for q in result["selected_quotes"]:
        assert q["start_offset"] >= 0
        # Verify the offset is against raw_body
        assert raw_body[q["start_offset"] : q["end_offset"]] == q["text"]


@pytest.mark.asyncio
async def test_query_facets_take_priority_over_search_queries() -> None:
    """query_facets should be preferred over search_queries."""
    llm = FakeLLM("")
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)
    body = "Semiconductor exports grew 15%. The weather is nice. AI chip demand surges."
    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Report"}]},
        hydrated={"art-1": body},
        outline=[
            {
                "key": "analysis",
                "search_queries": ["general overview"],
                "query_facets": [
                    {
                        "intent": "investigate",
                        "raw_query": "semiconductor exports",
                        "must_have_terms": ["semiconductor", "exports"],
                        "entities": [],
                        "optional_terms": [],
                    },
                ],
            }
        ],
    )
    result = await node(state)
    quotes = result["selected_quotes"]
    assert len(quotes) >= 1
    # Should find semiconductor content (from facets), not generic "overview"
    assert any("semiconductor" in q["text"].lower() or "export" in q["text"].lower() for q in quotes)


@pytest.mark.asyncio
async def test_same_article_in_two_sections_uses_section_conditioned_queries() -> None:
    """Same article in two sections should produce different section-conditioned quotes."""
    llm = FakeLLM("")
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)
    body = "AI chip exports grew 20%. Cloud computing revenue increased. Weather is nice."
    state = _base_state(
        curated={
            "market": [{"id": "art-1", "title": "Report"}],
            "tech": [{"id": "art-1", "title": "Report"}],
        },
        hydrated={"art-1": body},
        outline=[
            {"key": "market", "search_queries": ["chip exports"]},
            {"key": "tech", "search_queries": ["cloud computing"]},
        ],
    )
    result = await node(state)
    quotes = result["selected_quotes"]
    # Should have quotes for both sections
    section_keys = {q["section_key"] for q in quotes}
    assert "market" in section_keys
    assert "tech" in section_keys


@pytest.mark.asyncio
async def test_llm_secondary_used_only_when_heuristic_returns_empty() -> None:
    """LLM is only called when heuristic returns nothing (score=0 for all sentences)."""
    response = _make_quote_response([{"text": "LLM selected quote.", "source_id": "art-1"}])
    llm = FakeLLM(response)
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)
    # Body has no terms matching query → heuristic returns [] → LLM called
    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Report"}]},
        hydrated={"art-1": "Completely unrelated weather forecast content."},
        outline=[{"key": "analysis", "search_queries": ["quantum computing blockchain"]}],
    )
    await node(state)
    assert len(llm.calls) >= 1  # LLM was called as secondary


@pytest.mark.asyncio
async def test_sentence_fallback_when_heuristic_and_llm_both_fail() -> None:
    """When heuristic returns empty AND LLM fails, deterministic fallback produces quotes."""
    llm = FakeLLM("invalid json")
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)
    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Report"}]},
        hydrated={"art-1": "Unrelated content one. Unrelated content two."},
        outline=[{"key": "analysis", "search_queries": ["quantum computing blockchain"]}],
    )
    result = await node(state)
    # Should still produce quotes via tertiary fallback
    assert len(result["selected_quotes"]) >= 1
    assert result["selected_quotes"][0]["source_id"] == "art-1"


@pytest.mark.asyncio
async def test_selected_quote_shape() -> None:
    """Heuristic quotes have the same shape as LLM quotes (backward compat)."""
    llm = FakeLLM("")
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)
    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Report"}]},
        hydrated={"art-1": "AI market grew 20%."},
    )
    result = await node(state)
    q = result["selected_quotes"][0]
    required_keys = {"text", "source_id", "source_title", "section_key", "start_offset", "end_offset"}
    assert required_keys.issubset(set(q.keys()))


# --- Existing tests (updated for 3-tier ordering) ---


@pytest.mark.asyncio
async def test_uses_compressed_body() -> None:
    """When compressed_evidence has spans, use those instead of raw hydrated body."""
    response = _make_quote_response(
        [
            {"text": "compressed fact", "source_id": "art-1"},
        ]
    )
    llm = FakeLLM(response)
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)

    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Report"}]},
        hydrated={"art-1": "Full long body that should not be used."},
        compressed={"art-1": [{"text": "compressed fact", "char_offset": 0, "relevance_score": 0.8}]},
    )
    await node(state)

    # Verify prompt used compressed body
    assert len(llm.calls) >= 1
    assert "compressed fact" in llm.calls[0]["prompt"]


@pytest.mark.asyncio
async def test_num_predict_is_small() -> None:
    """QuoteSelector must use num_predict <= 1024."""
    response = _make_quote_response([{"text": "q", "source_id": "art-1"}])
    llm = FakeLLM(response)
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)

    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "R"}]},
        hydrated={"art-1": "Body."},
    )
    await node(state)

    assert llm.calls[0]["num_predict"] <= MAX_QUOTE_SELECTOR_NUM_PREDICT


@pytest.mark.asyncio
async def test_quote_offset_verified_against_body() -> None:
    """Heuristic quotes have valid start_offset verified against raw body."""
    body = "The AI market expanded by 20% year-over-year in 2026."
    llm = FakeLLM("")
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)

    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Report"}]},
        hydrated={"art-1": body},
        outline=[{"key": "analysis", "search_queries": ["AI market"]}],
    )
    result = await node(state)

    quotes = result["selected_quotes"]
    assert len(quotes) >= 1
    assert quotes[0]["start_offset"] >= 0
    assert quotes[0]["end_offset"] > quotes[0]["start_offset"]
    # Verify offset points to the actual text in raw body
    q = quotes[0]
    assert body[q["start_offset"] : q["end_offset"]] == q["text"]


@pytest.mark.asyncio
async def test_quote_not_in_body_gets_offset_minus_one() -> None:
    """When LLM quote is NOT a substring of body, start_offset=-1."""
    response = _make_quote_response(
        [
            {"text": "this quote does not exist in body.", "source_id": "art-1"},
        ]
    )
    llm = FakeLLM(response)
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)

    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Report"}]},
        hydrated={"art-1": "The actual article body is different."},
    )
    result = await node(state)

    quotes = result["selected_quotes"]
    assert len(quotes) >= 1
    assert quotes[0]["start_offset"] == -1


@pytest.mark.asyncio
async def test_section_context_in_prompt() -> None:
    """Prompt must include section search_queries for section-conditioned recall."""
    response = _make_quote_response([{"text": "q", "source_id": "art-1"}])
    llm = FakeLLM(response)
    node = QuoteSelectorNode(llm, policy=TEST_QUOTE_POLICY)

    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "R"}]},
        hydrated={"art-1": "Body."},
        outline=[{"key": "analysis", "search_queries": ["NVIDIA GPU performance"]}],
    )
    await node(state)

    assert "NVIDIA GPU performance" in llm.calls[0]["prompt"]


# --- quote cleaning -------------------------------------------------------

_PREAMBLE = "それでは、具体的な事例を紹介する前に、"
_SUBSTANTIVE = "Example Corp reported revenue of 120 million in 2026."


@pytest.mark.asyncio
async def test_preamble_and_ellipsis_fragments_are_not_quoted() -> None:
    node = QuoteSelectorNode(FakeLLM(""), policy=TEST_QUOTE_POLICY)
    body = f"…and then the rest of a cropped fragment about AI trends 2026.\n{_PREAMBLE}\n{_SUBSTANTIVE}"

    result = await node(
        _base_state(
            curated={"analysis": [{"id": "art-1", "title": "Report"}]},
            hydrated={"art-1": body},
            outline=[{"key": "analysis", "search_queries": ["Example Corp revenue AI trends"]}],
        )
    )

    texts = [q["text"] for q in result["selected_quotes"]]
    assert texts == [_SUBSTANTIVE]


@pytest.mark.asyncio
async def test_quotes_are_whole_sentences_never_truncated() -> None:
    long_sentence = "Example Corp " + "reported strong results across every region " * 4 + "in 2026."
    node = QuoteSelectorNode(FakeLLM(""), policy=TEST_QUOTE_POLICY)

    result = await node(
        _base_state(
            curated={"analysis": [{"id": "art-1", "title": "Report"}]},
            hydrated={"art-1": long_sentence},
            outline=[{"key": "analysis", "search_queries": ["Example Corp results"]}],
        )
    )

    assert [q["text"] for q in result["selected_quotes"]] == [long_sentence]


@pytest.mark.asyncio
async def test_article_without_a_surviving_quote_is_dropped_from_evidence() -> None:
    node = QuoteSelectorNode(FakeLLM(""), policy=TEST_QUOTE_POLICY)
    curated = {
        "analysis": [
            {"id": "art-good", "title": "Good", "type": "article"},
            {"id": "art-bad", "title": "Bad", "type": "article"},
        ]
    }

    with capture_logs() as logs:
        result = await node(
            {
                **_base_state(
                    curated=curated,
                    hydrated={"art-good": _SUBSTANTIVE, "art-bad": _PREAMBLE},
                    outline=[{"key": "analysis", "search_queries": ["Example Corp revenue"]}],
                ),
                "curated": [i for items in curated.values() for i in items],
            }
        )

    assert {q["source_id"] for q in result["selected_quotes"]} == {"art-good"}
    assert list(result["hydrated_evidence"]) == ["art-good"]
    assert [i["id"] for i in result["curated_by_section"]["analysis"]] == ["art-good"]
    assert [i["id"] for i in result["curated"]] == ["art-good"]
    dropped = [e for e in logs if e["event"] == "evidence_dropped_no_quote"]
    assert [e["article_id"] for e in dropped] == ["art-bad"]


_CUT_OFF_LEAD = "Example国の議会は26日、港の使用料を引き上げる法案を審議し、反対する議員が議場を離れる中で採決に進み…"
_CUT_OFF_ARTICLE = (
    f"<p>12月26日 18時10分</p><p>{_CUT_OFF_LEAD}</p><h2>ほかの記事</h2><ul>"
    '<li><a href="/a">Example国 議会選挙の投票が27日に始まる 港の町でも準備が進む</a></li>'
    '<li><a href="/b">Example国の空港 26日に再開し、最初の便が議会のある首都へ出発した</a></li></ul>'
)


@pytest.mark.asyncio
@pytest.mark.parametrize("query", ["Example国 議会 港の使用料", "unrelated topic"])
async def test_cut_off_article_is_quoted_from_its_lead_not_from_the_related_list(query: str) -> None:
    node = QuoteSelectorNode(FakeLLM(""), policy=TEST_QUOTE_POLICY)
    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Example国の議会"}]},
        hydrated={"art-1": html_to_text(_CUT_OFF_ARTICLE)},
        outline=[{"key": "analysis", "search_queries": [query]}],
    )

    result = await node(state)

    assert [q["text"] for q in result["selected_quotes"]] == [_CUT_OFF_LEAD]


@pytest.mark.asyncio
async def test_only_the_first_cut_off_sentence_is_quoted() -> None:
    later = "続いてExample国の議会は、来年度の港の予算についても審議を始め、委員会に送る手続きを取り…"
    node = QuoteSelectorNode(FakeLLM(""), policy=TEST_QUOTE_POLICY)
    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Example国の議会"}]},
        hydrated={"art-1": f"{_CUT_OFF_LEAD}\n{later}"},
        outline=[{"key": "analysis", "search_queries": ["Example国 議会 港"]}],
    )

    result = await node(state)

    assert [q["text"] for q in result["selected_quotes"]] == [_CUT_OFF_LEAD]


@pytest.mark.asyncio
@pytest.mark.parametrize(
    "lead",
    [
        "…反対する議員が議場を離れる中でExample国の議会は26日、港の使用料を引き上げる法案の採決に進み…",
        '<img src="https://example.com/a.png" alt="Example国の議会は26日、港の使用料を引き上げる法案を審議…',
        "Example国の議会は26日に…",
    ],
)
async def test_a_lead_that_breaks_another_rule_is_still_not_quoted(lead: str) -> None:
    node = QuoteSelectorNode(FakeLLM(""), policy=TEST_QUOTE_POLICY)
    state = _base_state(
        curated={"analysis": [{"id": "art-1", "title": "Example国の議会"}]},
        hydrated={"art-1": lead},
        outline=[{"key": "analysis", "search_queries": ["Example国 議会 港"]}],
    )

    result = await node(state)

    assert result["selected_quotes"] == []
