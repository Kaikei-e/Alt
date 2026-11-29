"""CriticNode: deterministic remediation, convergence, the LLM critic's recorded verdict and the content gate."""

from __future__ import annotations

from typing import cast

import pytest

from acolyte.domain.source_map import SourceMap
from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.nodes.critic_node import (
    MAX_REVISIONS,
    CriticNode,
    _claim_synthesis_ratio,
    detect_conclusion_analysis_duplication,
    detect_novelty_violation,
    should_revise,
)
from acolyte.usecase.graph.state import (
    PlannedClaimDict,
    ReportGenerationState,
    SectionCitationDict,
    SectionParagraphDict,
)

_ACCEPT = "<critic><reasoning>ok</reasoning><verdict>accept</verdict></critic>"
_REVISE = (
    "<critic><reasoning>weak</reasoning><verdict>revise</verdict><revise_section>analysis</revise_section></critic>"
)
_ALPHA = "Example県は2024年度に新しい防災計画を公表し、避難所の数を二倍にする方針を示した。"
_BRAVO = "Example市Bは同じ年に交通網の整備費として三百億円を計上し、鉄道の延伸を優先すると発表した。"
_CHARLIE = "Example市Cは港湾の再開発に着手し、物流拠点の機能を西側の埠頭へ移す工程を公開している。"
_DELTA = "Example市Dは半導体企業の誘致に向けて補助金制度を拡充し、工場用地の造成も並行して進める。"
_REFUSAL = "提供された証拠に基づいた執筆は不可能です。"


class FakeLLM:
    def __init__(self, text: str = _ACCEPT) -> None:
        self._text = text
        self.call_count = 0
        self.prompts: list[str] = []

    async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
        self.call_count += 1
        self.prompts.append(prompt)
        return LLMResponse(text=self._text, model="fake")


class ExplodingLLM(FakeLLM):
    async def generate(self, prompt: str, **kwargs: object) -> LLMResponse:
        self.call_count += 1
        msg = "backend down"
        raise ConnectionError(msg)


def _cite(source: str) -> SectionCitationDict:
    return {
        "claim_id": "x",
        "source_id": source,
        "source_type": "article",
        "quote": "q",
        "offset_start": -1,
        "offset_end": -1,
    }


def _para(
    claim_id: str, body: str, *, source: str = "uuid-1", status: str = "accepted", feedback: str = ""
) -> SectionParagraphDict:
    return {
        "claim_id": claim_id,
        "claim_text": "claim",
        "body": body,
        "status": status,
        "citations": [_cite(source)] if body else [],
        "revision_feedback": feedback,
        "source_claim_ids": [],
    }


def _plan(claim_id: str, *, quotes: int = 1, sources: list[str] | None = None) -> PlannedClaimDict:
    return {
        "claim_id": claim_id,
        "claim": "claim",
        "evidence_ids": ["uuid-1"],
        "supporting_quotes": ["q"] * quotes,
        "source_claim_ids": sources or [],
        "must_cite": True,
    }


def _state(
    analysis: list[tuple[str, str]],
    conclusion: list[tuple[str, str]] | None = None,
    summary: str = _DELTA + "[S1]",
    **extra: object,
) -> ReportGenerationState:
    conclusion = conclusion if conclusion is not None else [("c-1", _CHARLIE + "[S1]")]
    paragraphs = {
        "analysis": [_para(cid, body) for cid, body in analysis],
        "conclusion": [_para(cid, body) for cid, body in conclusion],
        "executive_summary": [_para("executive_summary-summary", summary)],
    }
    sm = SourceMap()
    sm.register("uuid-1", "Title 1")
    state = {
        "outline": [
            {"key": "executive_summary", "title": "ES", "section_role": "executive_summary"},
            {"key": "analysis", "title": "Analysis", "section_role": "analysis"},
            {"key": "conclusion", "title": "Conclusion", "section_role": "conclusion"},
        ],
        "brief": {"topic": "海外の都市政策の最新動向について教えてください"},
        "claim_plans": {
            "analysis": [_plan(cid) for cid, _ in analysis],
            "conclusion": [_plan(cid) for cid, _ in conclusion],
            "executive_summary": [_plan("executive_summary-summary")],
        },
        "section_paragraphs": paragraphs,
        "sections": {k: "\n\n".join(p["body"] for p in v if p["body"]) for k, v in paragraphs.items()},
        "section_citations": {k: [c for p in v for c in p["citations"]] for k, v in paragraphs.items()},
        "source_map": sm.to_dict(),
        "revision_count": 1,
        **extra,
    }
    return cast("ReportGenerationState", state)


def _clean_analysis() -> list[tuple[str, str]]:
    return [("a-1", _ALPHA + "[S1]"), ("a-2", _BRAVO + "[S1]")]


@pytest.mark.asyncio
async def test_duplicated_conclusion_claim_is_dropped_and_sent_back_without_llm_call() -> None:
    llm = FakeLLM()
    state = _state(_clean_analysis(), [("c-1", _ALPHA + "これは重要である。[S1]"), ("c-2", _CHARLIE + "[S1]")])

    result = await CriticNode(llm)(state)

    assert result["dropped_claim_ids"] == {"conclusion": ["c-1"]}
    assert result["critique"]["verdict"] == "revise"
    assert result["claim_feedbacks"] == {}
    assert result["critique"]["llm_critic"]["status"] == "skipped_pending_remediation"
    assert llm.call_count == 0


@pytest.mark.asyncio
async def test_clean_report_runs_the_llm_critic_and_accepts() -> None:
    llm = FakeLLM()

    result = await CriticNode(llm)(_state(_clean_analysis()))

    assert llm.call_count == 1
    assert result["critique"]["verdict"] == "accept"
    assert result["critique"]["llm_critic"] == {"status": "ran", "verdict": "accept", "reasoning": "ok", "feedback": {}}
    assert "forced_accept" not in result["critique"]
    assert result["quality_gate_failure"] is None
    assert "checks_not_applied" not in result["critique"]


@pytest.mark.asyncio
async def test_llm_critic_revise_verdict_is_recorded_but_never_routes_a_rewrite() -> None:
    result = await CriticNode(FakeLLM(_REVISE))(_state(_clean_analysis()))

    assert result["critique"]["llm_critic"]["status"] == "ran"
    assert result["critique"]["llm_critic"]["verdict"] == "revise"
    assert result["critique"]["verdict"] == "accept"
    assert should_revise({"critique": result["critique"], "revision_count": 1}) == "accept"


@pytest.mark.asyncio
async def test_llm_critic_parse_failure_is_recorded_as_such_and_does_not_revise_everything() -> None:
    result = await CriticNode(FakeLLM("not xml at all"))(_state(_clean_analysis()))

    assert result["critique"]["llm_critic"]["status"] == "parse_failed"
    assert result["critique"]["llm_critic"]["verdict"] is None
    assert result["critique"]["verdict"] == "accept"
    assert result["critique"]["revise_sections"] == []


@pytest.mark.asyncio
async def test_llm_critic_exception_is_recorded_and_does_not_crash_a_run_that_passed_the_gate() -> None:
    llm = ExplodingLLM()

    result = await CriticNode(llm)(_state(_clean_analysis()))

    assert llm.call_count == 1
    assert result["critique"]["llm_critic"] == {
        "status": "error",
        "error": "ConnectionError",
        "verdict": None,
        "reasoning": "",
        "feedback": {},
    }
    assert result["critique"]["verdict"] == "accept"
    assert result["quality_gate_failure"] is None


@pytest.mark.asyncio
async def test_llm_critic_judges_the_bodies_that_will_be_persisted_not_the_latest() -> None:
    llm = FakeLLM()
    state = _state(
        [("a-1", "## 見出し\n" + _ALPHA + "[S1]"), ("a-2", _BRAVO + "[S1]")],
        rewritten_claim_ids={"analysis": ["a-1"]},
        revision_count=2,
        best_sections={"analysis": "BEST-ANALYSIS-BODY [S1]"},
        best_section_metrics={"analysis": {"blocking_count": 0, "char_len": 23, "claim_ids": ["a-1", "a-2"]}},
        best_section_citations={"analysis": [_cite("uuid-1")]},
    )

    await CriticNode(llm)(state)

    assert "BEST-ANALYSIS-BODY" in llm.prompts[0]
    assert _ALPHA not in llm.prompts[0]


@pytest.mark.asyncio
async def test_boilerplate_ending_is_sent_back_once_with_the_quoted_sentence() -> None:
    analysis = [("a-1", _ALPHA[:-1] + "[S1]。対策の強化が不可欠であると示唆されている。"), ("a-2", _BRAVO + "[S1]")]
    llm = FakeLLM()

    result = await CriticNode(llm)(_state(analysis))

    assert result["critique"]["verdict"] == "revise"
    assert result["rewritten_claim_ids"] == {"analysis": ["a-1"]}
    [feedback] = result["claim_feedbacks"]["analysis"]
    assert feedback["claim_id"] == "a-1"
    assert feedback["action"] == "regenerate"
    assert "対策の強化が不可欠であると示唆されている" in feedback["reason"]
    assert "a-1" not in feedback["reason"]
    assert llm.call_count == 0


@pytest.mark.asyncio
async def test_defect_that_survives_its_one_rewrite_is_a_warning_and_the_llm_critic_runs() -> None:
    analysis = [("a-1", _ALPHA[:-1] + "[S1]。対策の強化が不可欠であると示唆されている。"), ("a-2", _BRAVO + "[S1]")]
    llm = FakeLLM()

    result = await CriticNode(llm)(_state(analysis, rewritten_claim_ids={"analysis": ["a-1"]}, revision_count=2))

    assert result["critique"]["verdict"] == "accept"
    assert llm.call_count == 1
    assert [(w["claim_id"], w["code"]) for w in result["critic_warnings"]] == [("a-1", "boilerplate_ending")]
    assert result["critique"]["forced_accept"] is True
    assert result["claim_feedbacks"] == {}


@pytest.mark.asyncio
async def test_a_suspect_phrase_is_recorded_without_touching_the_paragraph_or_the_forced_accept_marker() -> None:
    analysis = [("a-1", "警察から提供された情報によると、" + _ALPHA + "[S1]"), ("a-2", _BRAVO + "[S1]")]

    result = await CriticNode(FakeLLM())(_state(analysis))

    assert [(w["claim_id"], w["code"]) for w in result["critic_warnings"]] == [("a-1", "suspect_phrase")]
    assert result["critique"]["verdict"] == "accept"
    assert "forced_accept" not in result["critique"]
    assert "section_paragraphs" not in result
    assert result["claim_feedbacks"] == {}


@pytest.mark.asyncio
async def test_writer_rejected_paragraph_is_retried_with_a_concrete_reason_then_marks_forced_accept() -> None:
    state = _state(_clean_analysis())
    state["section_paragraphs"]["analysis"][1] = _para(
        "a-2", "", status="rejected", feedback="self_reference: 執筆は不可能"
    )
    state["sections"]["analysis"] = _ALPHA + "[S1]"

    early = await CriticNode(FakeLLM())(state)
    assert early["critique"]["verdict"] == "revise"
    [feedback] = early["claim_feedbacks"]["analysis"]
    assert feedback["claim_id"] == "a-2"
    assert "執筆できない" in feedback["reason"]
    assert "self_reference" not in feedback["reason"]

    state["revision_count"] = MAX_REVISIONS
    late = await CriticNode(FakeLLM())(state)
    assert late["critique"]["verdict"] == "accept"
    assert late["critique"]["forced_accept"] is True


@pytest.mark.asyncio
@pytest.mark.parametrize("failure", ["empty", "no_citations", "no_markers"])
async def test_content_gate_fails_the_run_and_skips_the_llm_critic(failure: str) -> None:
    llm = FakeLLM()
    if failure == "empty":
        state = _state([], [])
    elif failure == "no_markers":
        state = _state([("a-1", _ALPHA), ("a-2", _BRAVO)])
    else:
        state = _state(_clean_analysis())
        state["section_citations"]["analysis"] = []
        for p in state["section_paragraphs"]["analysis"]:
            p["citations"] = []
        state["sections"]["analysis"] = _ALPHA
    state["revision_count"] = MAX_REVISIONS

    result = await CriticNode(llm)(state)

    assert result["quality_gate_failure"]
    assert "analysis" in result["quality_gate_failure"]
    assert result["critique"]["llm_critic"]["status"] == "skipped_gate_failed"
    assert llm.call_count == 0


@pytest.mark.asyncio
async def test_gate_looks_at_the_best_revision_that_would_be_persisted() -> None:
    state = _state(
        [("a-1", _REFUSAL)],
        best_sections={"analysis": _ALPHA + "[S1]"},
        best_section_metrics={"analysis": {"blocking_count": 0, "char_len": 30, "claim_ids": ["a-1"]}},
        best_section_citations={"analysis": [_cite("uuid-1")]},
    )
    state["revision_count"] = MAX_REVISIONS

    result = await CriticNode(FakeLLM())(state)

    assert result["quality_gate_failure"] is None


@pytest.mark.asyncio
async def test_the_critic_records_the_best_revision_of_the_summary_too() -> None:
    result = await CriticNode(FakeLLM())(_state(_clean_analysis()))

    assert result["best_sections"]["executive_summary"] == _DELTA + "[S1]"


@pytest.mark.asyncio
async def test_best_revision_prefers_the_pass_with_fewer_findings_even_when_shorter() -> None:
    node = CriticNode(FakeLLM())
    duplicated = _state(_clean_analysis(), [("c-1", _ALPHA + "これは重要である。[S1]"), ("c-2", _CHARLIE + "[S1]")])
    first = await node(duplicated)
    assert first["best_sections"]["conclusion"].startswith(_ALPHA)

    clean = _state(
        _clean_analysis(),
        [("c-1", _ALPHA + "これは重要である。[S1]"), ("c-2", _CHARLIE + "[S1]")],
        revision_count=2,
        best_sections=first["best_sections"],
        best_section_metrics=first["best_section_metrics"],
        best_section_citations=first["best_section_citations"],
    )
    clean["section_paragraphs"]["conclusion"] = [_para("c-2", _CHARLIE + "[S1]")]
    clean["sections"]["conclusion"] = _CHARLIE + "[S1]"
    clean["claim_plans"]["conclusion"] = [_plan("c-2")]
    second = await node(clean)

    assert second["best_sections"]["conclusion"] == _CHARLIE + "[S1]"


@pytest.mark.asyncio
async def test_a_best_body_that_integrates_a_dropped_claim_is_not_kept() -> None:
    node = CriticNode(FakeLLM())
    first_state = _state(
        _clean_analysis(), [("conclusion-a-1+a-2", _ALPHA.replace("Example県", "Example県Z") + "[S1]")]
    )
    first_state["claim_plans"]["conclusion"] = [_plan("conclusion-a-1+a-2", sources=["a-1", "a-2"])]
    first = await node(first_state)
    assert "conclusion" in first["best_sections"]

    second_state = _state(
        [("a-1", _ALPHA + "[S1]")],
        [("conclusion-a-1", _CHARLIE + "[S1]")],
        revision_count=2,
        best_sections=first["best_sections"],
        best_section_metrics=first["best_section_metrics"],
        best_section_citations=first["best_section_citations"],
    )
    second_state["claim_plans"]["conclusion"] = [_plan("conclusion-a-1", sources=["a-1"])]
    second = await node(second_state)

    assert second["best_sections"]["conclusion"] == _CHARLIE + "[S1]"


@pytest.mark.asyncio
async def test_the_recorded_diagnostics_describe_the_bodies_that_will_be_persisted() -> None:
    state = _state(
        [("a-1", "## 見出し\n短い。[S1]")],
        rewritten_claim_ids={"analysis": ["a-1"]},
        revision_count=2,
        best_sections={"analysis": _ALPHA + _BRAVO + "[S1]"},
        best_section_metrics={"analysis": {"blocking_count": 0, "char_len": 90, "claim_ids": ["a-1"]}},
        best_section_citations={"analysis": [_cite("uuid-1")]},
    )

    result = await CriticNode(FakeLLM())(state)

    assert not any(fm["mode"] == "incomplete_info" and fm["section"] == "analysis" for fm in result["failure_modes"])


@pytest.mark.asyncio
async def test_minimum_length_follows_the_evidence_of_the_claims() -> None:
    state = _state([("a-1", _ALPHA + _BRAVO + "[S1]")], [("c-1", _CHARLIE + "[S1]")])
    result = await CriticNode(FakeLLM())(state)
    assert not any(fm["mode"] == "incomplete_info" and fm["section"] == "analysis" for fm in result["failure_modes"])

    state["claim_plans"]["analysis"] = [_plan("a-1", quotes=3)]
    result = await CriticNode(FakeLLM())(state)
    assert any(fm["mode"] == "incomplete_info" and fm["section"] == "analysis" for fm in result["failure_modes"])


@pytest.mark.asyncio
async def test_informational_detections_are_recorded_as_warnings_only() -> None:
    state = _state([("a-1", "短い。[S1]")], revision_count=1)
    state["extracted_facts"] = [{"fact": "f"}]
    state["claim_plans"]["conclusion"] = []

    result = await CriticNode(FakeLLM())(state)

    assert {fm["mode"] for fm in result["failure_modes"]} >= {"incomplete_info", "zero_claims"}
    assert "severity" not in result["failure_modes"][0]


def test_section_level_overlap_detectors_only_warn() -> None:
    outline = [
        {"key": "analysis", "section_role": "analysis"},
        {"key": "conclusion", "section_role": "conclusion", "novelty_against": ["analysis"]},
    ]
    sections = {"analysis": _ALPHA, "conclusion": _ALPHA}

    overlap = detect_conclusion_analysis_duplication(sections, outline)
    novelty = detect_novelty_violation(sections, outline)

    assert [d.severity for d in overlap] == ["warning"]
    assert [d.severity for d in novelty] == ["warning"]


def test_synthesis_ratio_counts_the_markers_present_in_the_body_not_the_citations() -> None:
    sm = SourceMap()
    sm.register("uuid-1", "T1")
    sm.register("uuid-2", "T2")
    paragraphs = {
        "analysis": [
            _para("a-1", "知見1である。[S1]", source="uuid-1"),
            _para("a-2", "知見2である。[S2]", source="uuid-2"),
        ],
        "conclusion": [_para("c-1", "統合した見通しである。[S1][S2]", source="uuid-1")],
    }
    analysis_sources = {"uuid-1", "uuid-2"}

    assert _claim_synthesis_ratio(paragraphs, {"conclusion"}, analysis_sources, sm) == 1.0
    paragraphs["conclusion"] = [_para("c-1", "ひとつの知見の言い換えである。[S1]", source="uuid-1")]
    assert _claim_synthesis_ratio(paragraphs, {"conclusion"}, analysis_sources, sm) == 0.0


@pytest.mark.asyncio
async def test_a_writer_rejected_paragraph_is_sent_back_once_and_recorded_in_the_ledger() -> None:
    state = _state(_clean_analysis())
    state["section_paragraphs"]["analysis"][1] = _para("a-2", "", status="rejected", feedback="empty_response")

    result = await CriticNode(FakeLLM())(state)

    assert result["retried_claim_ids"] == {"analysis": ["a-2"]}
    assert [f["claim_id"] for f in result["claim_feedbacks"]["analysis"]] == ["a-2"]
    assert result["critique"]["verdict"] == "revise"


@pytest.mark.asyncio
async def test_a_paragraph_rejected_again_after_its_retry_is_final_and_only_a_warning() -> None:
    llm = FakeLLM()
    state = _state(_clean_analysis(), retried_claim_ids={"analysis": ["a-2"]})
    state["section_paragraphs"]["analysis"][1] = _para("a-2", "", status="rejected", feedback="empty_response")
    state["sections"]["analysis"] = _ALPHA + "[S1]"

    result = await CriticNode(llm)(state)

    assert result["claim_feedbacks"] == {}
    assert result["critique"]["verdict"] == "accept"
    assert [(w["claim_id"], w["code"]) for w in result["critic_warnings"]] == [("a-2", "rejected_paragraph")]
    assert result["retried_claim_ids"] == {"analysis": ["a-2"]}
    assert llm.call_count == 1


@pytest.mark.asyncio
async def test_paragraph_level_checks_are_recorded_as_not_computed_for_a_section_taken_from_the_best_revision() -> None:
    state = _state(
        _clean_analysis(),
        [("c-1", "## 見出し\n" + _ALPHA + "[S1]")],
        rewritten_claim_ids={"conclusion": ["c-1"]},
        revision_count=2,
        best_sections={"conclusion": _ALPHA + "[S1]"},
        best_section_metrics={"conclusion": {"blocking_count": 0, "char_len": 50, "claim_ids": ["c-1"]}},
        best_section_citations={"conclusion": [_cite("uuid-1")]},
    )

    result = await CriticNode(FakeLLM())(state)

    [fm8] = [fm for fm in result["failure_modes"] if fm["mode"] == "conclusion_analysis_duplication"]
    assert "0.00" not in fm8["description"]
    assert "not computed" in fm8["description"]
    assert result["critique"]["paragraph_checks_not_computed"] == ["conclusion"]


@pytest.mark.asyncio
async def test_no_section_is_listed_as_not_computed_when_the_latest_bodies_are_persisted() -> None:
    result = await CriticNode(FakeLLM())(_state(_clean_analysis()))

    assert "paragraph_checks_not_computed" not in result["critique"]


@pytest.mark.asyncio
async def test_a_stale_summary_built_from_a_dropped_claim_does_not_win_over_the_regenerated_one() -> None:
    node = CriticNode(FakeLLM())
    first_state = _state(_clean_analysis())
    first_state["section_paragraphs"]["executive_summary"][0]["source_claim_ids"] = ["a-1", "a-2"]
    first = await node(first_state)
    assert first["best_sections"]["executive_summary"] == _DELTA + "[S1]"

    regenerated = _CHARLIE + "[S1]。対策の強化が不可欠であると示唆されている。"
    second_state = _state(
        [("a-1", _ALPHA + "[S1]")],
        summary=regenerated,
        revision_count=2,
        best_sections=first["best_sections"],
        best_section_metrics=first["best_section_metrics"],
        best_section_citations=first["best_section_citations"],
    )
    second_state["section_paragraphs"]["executive_summary"][0]["source_claim_ids"] = ["a-1"]
    second = await node(second_state)

    assert second["best_sections"]["executive_summary"] == regenerated


@pytest.mark.asyncio
async def test_a_paragraph_the_writer_rejected_counts_as_a_finding_of_the_best_revision() -> None:
    state = _state(_clean_analysis(), revision_count=MAX_REVISIONS)
    state["section_paragraphs"]["analysis"].append(_para("a-3", "", status="rejected", feedback="empty_response"))
    state["claim_plans"]["analysis"].append(_plan("a-3"))

    result = await CriticNode(FakeLLM())(state)

    assert result["best_section_metrics"]["analysis"]["blocking_count"] == 1
    assert result["best_section_metrics"]["analysis"]["claim_ids"] == ["a-1", "a-2"]


@pytest.mark.asyncio
async def test_a_later_body_without_the_rejection_replaces_one_that_had_it_at_equal_findings() -> None:
    node = CriticNode(FakeLLM())
    rejected_state = _state([("a-1", _ALPHA + "[S1]")], revision_count=1)
    rejected_state["section_paragraphs"]["analysis"].append(_para("a-2", "", status="rejected", feedback="empty"))
    first = await node(rejected_state)

    second_state = _state(
        [("a-1", _ALPHA + "[S1]"), ("a-2", _BRAVO + "[S1]")],
        revision_count=2,
        best_sections=first["best_sections"],
        best_section_metrics=first["best_section_metrics"],
        best_section_citations=first["best_section_citations"],
    )
    second_state["section_paragraphs"]["analysis"][1]["body"] = _ALPHA + "[S1]"
    second = await node(second_state)

    assert second["best_sections"]["analysis"] == second_state["sections"]["analysis"]
    assert second["best_section_metrics"]["analysis"]["claim_ids"] == ["a-1", "a-2"]
