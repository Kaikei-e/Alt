"""Unit tests for FactNormalizerNode — normalizes quotes into atomic facts."""

from __future__ import annotations

from dataclasses import dataclass

import pytest

from acolyte.domain.quote_selection import FactNormalizerOutput
from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.nodes.fact_normalizer_node import FactNormalizerNode

EXPECTED_BATCH_FACT_COUNT = 3
CONFIGURED_FACT_NUM_PREDICT = 512
EXPECTED_PARTIAL_FAILURE_TOTAL = 3
ROUND_ROBIN_TOTAL_CAP = 4
ROUND_ROBIN_PER_SECTION_CAP = 2


@dataclass
class FakeSettings:
    """Minimal settings stub for FactNormalizerNode."""

    fact_num_predict: int = 512
    max_facts_total: int = 20


class FakeLLM:
    def __init__(self, response_text: str = "") -> None:
        self._response_text = response_text
        self.calls: list[dict] = []

    async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
        self.calls.append({"prompt": prompt, **kwargs})
        return LLMResponse(text=self._response_text, model="fake")


def _normalize_response(claim: str, confidence: str = "high", data_type: str = "statistic") -> str:
    return f"<facts><fact><claim>{claim}</claim><confidence>{confidence}</confidence><data_type>{data_type}</data_type></fact></facts>"


# ---------------------------------------------------------------------------
# Existing tests (updated for is_fallback + config injection)
# ---------------------------------------------------------------------------


@pytest.mark.asyncio
async def test_converts_quote_to_fact() -> None:
    """1 quote → extracted_facts has 1 entry with all required fields."""
    llm = FakeLLM(_normalize_response("AI market grew 20%", "high", "statistic"))
    node = FactNormalizerNode(llm, FakeSettings())

    state = {
        "selected_quotes": [
            {
                "text": "The AI market expanded by 20%",
                "source_id": "art-1",
                "source_title": "Report",
                "section_key": "analysis",
                "start_offset": 0,
                "end_offset": 28,
            }
        ],
    }
    result = await node(state)

    facts = result["extracted_facts"]
    assert len(facts) == 1
    fact = facts[0]
    assert fact["claim"] == "AI market grew 20%"
    assert fact["source_id"] == "art-1"
    assert fact["quote"] == "The AI market expanded by 20%"
    assert fact["confidence"] == "high"
    assert fact["data_type"] == "statistic"
    assert fact["is_fallback"] is False


@pytest.mark.asyncio
async def test_failure_preserves_quote_as_fact() -> None:
    """LLM fails → quote text becomes claim with confidence='low'."""
    llm = FakeLLM("invalid xml no tags")
    node = FactNormalizerNode(llm, FakeSettings())

    state = {
        "selected_quotes": [
            {
                "text": "NVIDIA dominates the market",
                "source_id": "art-1",
                "source_title": "GPU Report",
                "section_key": "analysis",
            }
        ],
    }
    result = await node(state)

    facts = result["extracted_facts"]
    assert len(facts) == 1
    assert facts[0]["claim"] == "NVIDIA dominates the market"
    assert facts[0]["confidence"] == "low"
    assert facts[0]["data_type"] == "quote"
    assert facts[0]["source_id"] == "art-1"
    assert facts[0]["is_fallback"] is True


@pytest.mark.asyncio
async def test_processes_all_quotes() -> None:
    """3 quotes → 3 facts."""
    llm = FakeLLM(_normalize_response("fact", "medium", "quote"))
    node = FactNormalizerNode(llm, FakeSettings())

    state = {
        "selected_quotes": [{"text": f"quote {i}", "source_id": f"art-{i}", "source_title": f"T{i}"} for i in range(3)],
    }
    result = await node(state)
    assert len(result["extracted_facts"]) == EXPECTED_BATCH_FACT_COUNT


@pytest.mark.asyncio
async def test_empty_quotes_produces_empty() -> None:
    """selected_quotes=[] → extracted_facts=[]."""
    node = FactNormalizerNode(FakeLLM(), FakeSettings())
    result = await node({"selected_quotes": []})
    assert result["extracted_facts"] == []


@pytest.mark.asyncio
async def test_num_predict_from_node_config() -> None:
    """FactNormalizer must use fact_num_predict from settings."""
    llm = FakeLLM(_normalize_response("fact"))
    settings = FakeSettings(fact_num_predict=CONFIGURED_FACT_NUM_PREDICT)
    node = FactNormalizerNode(llm, settings)

    state = {
        "selected_quotes": [{"text": "q", "source_id": "art-1", "source_title": "T"}],
    }
    await node(state)

    assert llm.calls[0]["num_predict"] == CONFIGURED_FACT_NUM_PREDICT


@pytest.mark.asyncio
async def test_partial_failure_preserves_successes() -> None:
    """3 quotes, LLM always fails on quote 2 → 2 success + 1 fallback."""

    class FailForArt2(FakeLLM):
        async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
            if "quote 2" in prompt:
                raise TimeoutError("ReadTimeout")
            return LLMResponse(
                text=_normalize_response("normalized claim", "high", "statistic"),
                model="fake",
            )

    node = FactNormalizerNode(FailForArt2(), FakeSettings())
    state = {
        "selected_quotes": [
            {"text": "quote 1", "source_id": "art-1", "source_title": "T1"},
            {"text": "quote 2", "source_id": "art-2", "source_title": "T2"},
            {"text": "quote 3", "source_id": "art-3", "source_title": "T3"},
        ],
    }
    result = await node(state)

    facts = result["extracted_facts"]
    assert len(facts) == EXPECTED_PARTIAL_FAILURE_TOTAL
    fallback_facts = [f for f in facts if f["is_fallback"] is True]
    assert len(fallback_facts) == 1
    assert fallback_facts[0]["claim"] == "quote 2"


# ---------------------------------------------------------------------------
# New tests (Phase 1 RED)
# ---------------------------------------------------------------------------


@pytest.mark.asyncio
async def test_llm_success_sets_is_fallback_false() -> None:
    """LLM success → is_fallback=False on the returned fact."""
    llm = FakeLLM(_normalize_response("GDP grew 3%", "high", "statistic"))
    node = FactNormalizerNode(llm, FakeSettings())

    state = {
        "selected_quotes": [{"text": "GDP grew 3%", "source_id": "art-1", "source_title": "Economy"}],
    }
    result = await node(state)
    assert result["extracted_facts"][0]["is_fallback"] is False


@pytest.mark.asyncio
async def test_llm_failure_sets_is_fallback_true() -> None:
    """LLM failure → is_fallback=True, confidence='low'."""
    llm = FakeLLM("not xml at all")
    node = FactNormalizerNode(llm, FakeSettings())

    state = {
        "selected_quotes": [{"text": "Some quote", "source_id": "art-1", "source_title": "Src"}],
    }
    result = await node(state)
    fact = result["extracted_facts"][0]
    assert fact["is_fallback"] is True
    assert fact["confidence"] == "low"


@pytest.mark.asyncio
async def test_llm_empty_response_produces_fallback() -> None:
    """LLM returns empty string → fallback fact."""
    llm = FakeLLM("")
    node = FactNormalizerNode(llm, FakeSettings())

    state = {
        "selected_quotes": [{"text": "Important finding", "source_id": "art-1", "source_title": "Src"}],
    }
    result = await node(state)
    fact = result["extracted_facts"][0]
    assert fact["is_fallback"] is True
    assert fact["claim"] == "Important finding"


@pytest.mark.asyncio
async def test_llm_malformed_xml_produces_fallback() -> None:
    """LLM returns truncated / malformed XML → fallback fact."""
    llm = FakeLLM("<facts><fact><claim>partial")  # truncated
    node = FactNormalizerNode(llm, FakeSettings())

    state = {
        "selected_quotes": [{"text": "Market data point", "source_id": "art-1", "source_title": "Src"}],
    }
    result = await node(state)
    fact = result["extracted_facts"][0]
    assert fact["is_fallback"] is True
    assert fact["claim"] == "Market data point"


@pytest.mark.asyncio
async def test_fallback_fact_same_shape_as_llm_fact() -> None:
    """Fallback fact and LLM fact must have the same key set."""
    success_llm = FakeLLM(_normalize_response("normalized", "high", "statistic"))
    fail_llm = FakeLLM("bad")

    quote = {"text": "some quote", "source_id": "art-1", "source_title": "T"}

    success_result = await FactNormalizerNode(success_llm, FakeSettings())({"selected_quotes": [quote]})
    fail_result = await FactNormalizerNode(fail_llm, FakeSettings())({"selected_quotes": [quote]})

    success_keys = set(success_result["extracted_facts"][0].keys())
    fallback_keys = set(fail_result["extracted_facts"][0].keys())
    assert success_keys == fallback_keys


@pytest.mark.asyncio
async def test_total_cap_uses_round_robin_across_sections() -> None:
    """When quotes exceed max_facts_total, cap with section round-robin, not raw slice."""
    llm = FakeLLM(_normalize_response("fact", "medium", "quote"))
    settings = FakeSettings(max_facts_total=ROUND_ROBIN_TOTAL_CAP)
    node = FactNormalizerNode(llm, settings)

    # 3 quotes from section A, 3 from section B
    state = {
        "selected_quotes": [
            {"text": "A1", "source_id": "art-1", "source_title": "T1", "section_key": "sec_a"},
            {"text": "A2", "source_id": "art-2", "source_title": "T2", "section_key": "sec_a"},
            {"text": "A3", "source_id": "art-3", "source_title": "T3", "section_key": "sec_a"},
            {"text": "B1", "source_id": "art-4", "source_title": "T4", "section_key": "sec_b"},
            {"text": "B2", "source_id": "art-5", "source_title": "T5", "section_key": "sec_b"},
            {"text": "B3", "source_id": "art-6", "source_title": "T6", "section_key": "sec_b"},
        ],
    }
    result = await node(state)

    facts = result["extracted_facts"]
    assert len(facts) == ROUND_ROBIN_TOTAL_CAP
    # Round-robin: should have 2 from sec_a and 2 from sec_b
    section_keys_in_prompts = []
    for call in llm.calls:
        prompt = call["prompt"]
        for q in state["selected_quotes"]:
            if q["text"] in prompt:
                section_keys_in_prompts.append(q["section_key"])
                break
    sec_a_count = section_keys_in_prompts.count("sec_a")
    sec_b_count = section_keys_in_prompts.count("sec_b")
    assert sec_a_count == ROUND_ROBIN_PER_SECTION_CAP
    assert sec_b_count == ROUND_ROBIN_PER_SECTION_CAP


@pytest.mark.asyncio
async def test_schema_constrains_data_type_enum() -> None:
    """FactNormalizerOutput JSON schema must constrain data_type to enum values."""
    schema = FactNormalizerOutput.model_json_schema()
    data_type_schema = schema["properties"]["data_type"]
    assert "enum" in data_type_schema, "data_type must be constrained by enum in JSON schema"
    expected = {"statistic", "date", "quote", "trend", "comparison"}
    assert set(data_type_schema["enum"]) == expected


def test_fact_normalizer_output_tiny_schema_has_no_reasoning() -> None:
    """Tiny schema should not expose a reasoning field."""
    schema = FactNormalizerOutput.model_json_schema()
    assert "reasoning" not in schema["properties"]


@pytest.mark.asyncio
async def test_selected_quotes_nonempty_never_returns_empty_facts() -> None:
    """If selected_quotes is non-empty, extracted_facts must be non-empty (fallback guarantees)."""
    # Even with complete LLM failure, every quote produces a fallback fact
    llm = FakeLLM("totally broken no xml")
    node = FactNormalizerNode(llm, FakeSettings())

    state = {
        "selected_quotes": [
            {"text": "q1", "source_id": "art-1", "source_title": "T1"},
            {"text": "q2", "source_id": "art-2", "source_title": "T2"},
        ],
    }
    result = await node(state)
    assert len(result["extracted_facts"]) > 0


# ---------------------------------------------------------------------------
# XML DSL specific tests
# ---------------------------------------------------------------------------


@pytest.mark.asyncio
async def test_no_format_kwarg_passed_to_llm() -> None:
    """FactNormalizer must NOT pass format kwarg (XML DSL mode)."""

    class CaptureLLM:
        def __init__(self) -> None:
            self.kwargs_list: list[dict] = []

        async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
            self.kwargs_list.append(kwargs)
            return LLMResponse(text=_normalize_response("fact", "high", "statistic"), model="fake")

    llm = CaptureLLM()
    node = FactNormalizerNode(llm, FakeSettings())
    await node({"selected_quotes": [{"text": "q", "source_id": "art-1", "source_title": "T"}]})

    assert len(llm.kwargs_list) >= 1
    assert "format" not in llm.kwargs_list[0]


@pytest.mark.asyncio
async def test_xml_with_thought_block_succeeds() -> None:
    """Think block mixed in with XML should still parse successfully."""
    xml_with_think = "<think>\nLet me analyze...\n</think>\n" + _normalize_response("GDP grew 3%", "high", "statistic")
    llm = FakeLLM(xml_with_think)
    node = FactNormalizerNode(llm, FakeSettings())

    state = {"selected_quotes": [{"text": "GDP grew 3%", "source_id": "art-1", "source_title": "Economy"}]}
    result = await node(state)
    assert result["extracted_facts"][0]["claim"] == "GDP grew 3%"
    assert result["extracted_facts"][0]["is_fallback"] is False


@pytest.mark.asyncio
async def test_confidence_band_parsed_correctly() -> None:
    """Confidence band 'high' in XML → parsed as 'high' string."""
    xml = "<facts><fact><claim>a claim</claim><confidence>high</confidence><data_type>quote</data_type></fact></facts>"
    llm = FakeLLM(xml)
    node = FactNormalizerNode(llm, FakeSettings())

    state = {"selected_quotes": [{"text": "a claim", "source_id": "art-1", "source_title": "T"}]}
    result = await node(state)
    fact = result["extracted_facts"][0]
    assert fact["confidence"] == "high"
    assert fact["is_fallback"] is False


@pytest.mark.asyncio
async def test_data_type_invalid_defaults_to_quote() -> None:
    """Invalid data_type enum value → defaults to 'quote'."""
    xml = (
        "<facts><fact><claim>a claim</claim><confidence>medium</confidence><data_type>magic</data_type></fact></facts>"
    )
    llm = FakeLLM(xml)
    node = FactNormalizerNode(llm, FakeSettings())

    state = {"selected_quotes": [{"text": "a claim", "source_id": "art-1", "source_title": "T"}]}
    result = await node(state)
    fact = result["extracted_facts"][0]
    assert fact["data_type"] == "quote"
    assert fact["is_fallback"] is False


@pytest.mark.asyncio
async def test_claim_missing_triggers_fallback() -> None:
    """Missing claim in XML → XmlParseError → fallback fact."""
    xml = "<facts><fact><confidence>high</confidence><data_type>statistic</data_type></fact></facts>"
    llm = FakeLLM(xml)
    node = FactNormalizerNode(llm, FakeSettings())

    state = {"selected_quotes": [{"text": "Original quote text", "source_id": "art-1", "source_title": "T"}]}
    result = await node(state)
    fact = result["extracted_facts"][0]
    assert fact["is_fallback"] is True
    assert fact["claim"] == "Original quote text"


LEGACY_QUOTE_CAP = 120
LONG_QUOTE = (
    "Example Corp reported revenue of 120 million in 2026 " + "across all regions and segments " * 8 + "this year."
)


@pytest.mark.asyncio
async def test_fact_keeps_the_whole_sentence_quote() -> None:
    assert len(LONG_QUOTE) > LEGACY_QUOTE_CAP
    node = FactNormalizerNode(FakeLLM(_normalize_response("Revenue was 120 million")), FakeSettings())

    result = await node({"selected_quotes": [{"text": LONG_QUOTE, "source_id": "art-1", "source_title": "T"}]})

    assert result["extracted_facts"][0]["quote"] == LONG_QUOTE


@pytest.mark.asyncio
async def test_fallback_fact_keeps_the_whole_sentence_quote() -> None:
    node = FactNormalizerNode(FakeLLM("not xml"), FakeSettings())

    result = await node({"selected_quotes": [{"text": LONG_QUOTE, "source_id": "art-1", "source_title": "T"}]})

    fact = result["extracted_facts"][0]
    assert fact["is_fallback"] is True
    assert fact["quote"] == LONG_QUOTE
    assert fact["claim"] == LONG_QUOTE


@pytest.mark.asyncio
async def test_exception_fallback_claim_is_the_whole_quote() -> None:
    class Boom:
        async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
            msg = "llm down"
            raise RuntimeError(msg)

    node = FactNormalizerNode(Boom(), FakeSettings())  # type: ignore[arg-type]

    result = await node({"selected_quotes": [{"text": LONG_QUOTE, "source_id": "art-1", "source_title": "T"}]})

    assert result["extracted_facts"][0]["claim"] == LONG_QUOTE
