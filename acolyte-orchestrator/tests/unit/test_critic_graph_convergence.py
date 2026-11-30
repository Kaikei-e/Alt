"""Reset → writer → critic → guard → finalizer: it converges, and a hollow report is never persisted."""

from __future__ import annotations

import re
from collections.abc import Awaitable, Callable
from dataclasses import dataclass, field
from typing import Any, cast
from uuid import UUID, uuid4

import pytest
from langgraph.checkpoint.memory import InMemorySaver
from langgraph.graph import END, StateGraph
from langgraph.graph.state import CompiledStateGraph

from acolyte.domain.source_map import SourceMap
from acolyte.gateway.memory_report_gw import MemoryReportGateway
from acolyte.port.llm_provider import LLMResponse
from acolyte.usecase.graph.nodes.critic_node import MAX_REVISIONS, CriticNode
from acolyte.usecase.graph.nodes.finalizer_node import FinalizerNode
from acolyte.usecase.graph.nodes.writer_node import WriterNode
from acolyte.usecase.graph.report_graph import (
    QUALITY_GATE_FAILED_FAILURE_CODE,
    _finalize_guard,
    _reset_failure_state,
    _route_critic,
    _route_finalize_guard,
)
from acolyte.usecase.graph.state import PlannedClaimDict, ReportGenerationState

_ACCEPT = "<critic><reasoning>ok</reasoning><verdict>accept</verdict></critic>"
_REFUSAL = "提供された証拠に基づいた執筆は不可能です。"
_SENTENCES = {
    1: "Example県は2024年度に新しい防災計画を公表し、避難所の数を二倍にする方針を示した。",
    2: "Example市Bは同じ年に交通網の整備費として三百億円を計上し、鉄道の延伸を優先すると発表した。",
    3: "Example市Cは港湾の再開発に着手し、物流拠点の機能を西側の埠頭へ移す工程を公開している。",
    4: "Example市Dは半導体企業の誘致に向けて補助金制度を拡充し、工場用地の造成も並行して進める。",
}
_SUMMARY = "Example市Eは冬季の除雪体制を見直し、委託業者との契約を複数年の方式へ切り替えると説明した。"
_CONCLUSION_B = "各地の取り組みを並べると、費用の負担先が自治体ごとに異なる点が未解決のまま残る。"
_BOILERPLATE = "今後も一層の対策が求められる。"
_LATE_TEXT = "Example市Cは港湾の再開発に着手し、あわせて補助金を設けて周辺企業の拠点新設を促す考えを明らかにしました。"
_GROUP_A_MARKER = "分析の知見1"
TWO_PASSES = 2
LATE_CLAIM = 2
FIRST_PASS_WRITER_CALLS = 4 + 2 + 1  # four analysis paragraphs, two conclusion paragraphs, the summary


class ScriptedLLM:
    group_a_repeats_the_analysis = True

    def __init__(
        self,
        *,
        refuse: bool = False,
        cite_analysis: bool = True,
        cite_conclusion: bool = True,
        boilerplate_claim: int | None = None,
        refused_claim: int | None = None,
    ) -> None:
        self.refuse = refuse
        self.boilerplate_claim = boilerplate_claim
        self.refused_claim = refused_claim
        self.analysis_calls: dict[int, int] = {}
        self.cite_analysis = cite_analysis
        self.cite_conclusion = cite_conclusion
        self.critic_calls = 0
        self.writer_calls = 0

    async def generate(self, prompt: str, **_: object) -> LLMResponse:
        if "strict report quality critic" in prompt:
            self.critic_calls += 1
            return LLMResponse(text=_ACCEPT, model="fake")
        self.writer_calls += 1
        if self.refuse:
            return LLMResponse(text=_REFUSAL, model="fake")
        if "<accepted_claims>" in prompt:
            return LLMResponse(text=_SUMMARY + "[S1]", model="fake")
        if "<source_claims>" in prompt:
            block = prompt.split("<source_claims>")[1].split("</source_claims>", maxsplit=1)[0]
            markers = "".join(re.findall(r"\[S\d+\]", block)) if self.cite_conclusion else ""
            if _GROUP_A_MARKER in block and self.group_a_repeats_the_analysis:
                return LLMResponse(text=f"{_SENTENCES[1]}これは今後を左右する。{markers}", model="fake")
            return LLMResponse(text=f"{_CONCLUSION_B}{markers}", model="fake")
        number = re.search(r"<claim>分析の知見(\d)", prompt)
        marker = re.search(r"<evidence_ids>(S\d+)", prompt)
        assert number is not None
        cite = f"[{marker.group(1)}]" if marker and self.cite_analysis else ""
        text = self._analysis_text(int(number.group(1)), cite)
        return LLMResponse(text=text, model="fake")

    def _analysis_text(self, claim_no: int, cite: str) -> str:
        self.analysis_calls[claim_no] = self.analysis_calls.get(claim_no, 0) + 1
        if claim_no == self.refused_claim:
            return _REFUSAL
        if claim_no == self.boilerplate_claim:
            first = self.analysis_calls[claim_no] == 1
            return _SENTENCES[claim_no] + cite + (_BOILERPLATE if first else "[Title 2]")
        return _SENTENCES[claim_no] + cite


class LateClaimLLM(ScriptedLLM):
    """Refuses the second analysis claim on its first try, then writes it with two defects the critic flags."""

    group_a_repeats_the_analysis = False

    def _analysis_text(self, claim_no: int, cite: str) -> str:
        if claim_no != LATE_CLAIM:
            return super()._analysis_text(claim_no, cite)
        self.analysis_calls[claim_no] = self.analysis_calls.get(claim_no, 0) + 1
        if self.analysis_calls[claim_no] == 1:
            return _REFUSAL
        return _LATE_TEXT + cite + _BOILERPLATE


def _claims(*, evidence: bool = True) -> list[PlannedClaimDict]:
    return [
        cast(
            "PlannedClaimDict",
            {
                "claim_id": f"analysis-{n}",
                "claim": f"分析の知見{n}を述べる。",
                "claim_type": "factual",
                "evidence_ids": [f"uuid-{n}"] if evidence else [],
                "supporting_quotes": [f"synthetic quote number {n}"] if evidence else [],
                "quote_source_ids": [f"uuid-{n}"] if evidence else [],
                "numeric_facts": [],
                "novelty_against": [],
                "must_cite": evidence,
            },
        )
        for n in range(1, 5)
    ]


@dataclass
class Attempt:
    """What the evidence path would hand the writer on one attempt."""

    claims: list[PlannedClaimDict] = field(default_factory=_claims)
    source_order: tuple[int, ...] = (1, 2, 3, 4)

    def source_map(self) -> dict:
        sm = SourceMap()
        for n in self.source_order:
            sm.register(f"uuid-{n}", f"Title {n}", language="ja")
        return sm.to_dict()


_OUTLINE = [
    {"key": "executive_summary", "title": "ES", "section_role": "executive_summary"},
    {"key": "analysis", "title": "Analysis", "section_role": "analysis"},
    {"key": "conclusion", "title": "Conclusion", "section_role": "conclusion", "max_claims": 5},
]


class _FunctionNode:
    """Adapts a state-update coroutine to the callable-object shape the graph builder types for."""

    def __init__(self, update: Callable[[ReportGenerationState], Awaitable[dict]]) -> None:
        self._update = update

    async def __call__(self, state: ReportGenerationState) -> dict:
        return await self._update(state)


def _graph(llm: ScriptedLLM, attempt: Attempt, repo: MemoryReportGateway) -> CompiledStateGraph:
    async def seed(_: ReportGenerationState) -> dict:
        return {
            "outline": _OUTLINE,
            "claim_plans": {"analysis": attempt.claims, "conclusion": [], "executive_summary": []},
            "brief": {"topic": "海外の都市政策の最新動向について教えてください"},
            "source_map": attempt.source_map(),
            "curated": [{"id": "uuid-1", "type": "article"}],
            "hydrated_evidence": {"uuid-1": "body"},
            "extracted_facts": [{"fact": "f"}],
            "selected_quotes": [{"quote": "q"}],
        }

    graph = StateGraph(cast("Any", ReportGenerationState))
    graph.add_node("reset", _FunctionNode(_reset_failure_state))
    graph.add_node("seed", _FunctionNode(seed))
    graph.add_node("writer", WriterNode(llm))
    graph.add_node("critic", CriticNode(llm))
    graph.add_node("finalize_guard", _FunctionNode(_finalize_guard))
    graph.add_node("finalizer", FinalizerNode(repo))
    graph.set_entry_point("reset")
    graph.add_edge("reset", "seed")
    graph.add_edge("seed", "writer")
    graph.add_edge("writer", "critic")
    graph.add_conditional_edges("critic", _route_critic, {"revise": "writer", "accept": "finalize_guard"})
    graph.add_conditional_edges("finalize_guard", _route_finalize_guard, {"finalize": "finalizer", "abort": END})
    graph.add_edge("finalizer", END)
    return graph.compile(checkpointer=InMemorySaver())


async def _run(llm: ScriptedLLM, attempt: Attempt | None = None) -> tuple[dict, MemoryReportGateway, UUID]:
    repo = MemoryReportGateway()
    user_id = uuid4()
    report = await repo.create_report("Test Report", "weekly_briefing", user_id)
    result = await _graph(llm, attempt or Attempt(), repo).ainvoke(
        {"report_id": str(report.report_id), "user_id": user_id},
        {"configurable": {"thread_id": "t"}},
    )
    return result, repo, report.report_id


async def _persisted(repo: MemoryReportGateway, report_id: UUID) -> dict[str, str]:
    bodies: dict[str, str] = {}
    for section in await repo.get_sections(report_id):
        version = await repo.get_section_version(report_id, section.section_key, section.current_version)
        bodies[section.section_key] = version.body if version else ""
    return bodies


@pytest.mark.asyncio
async def test_duplicated_conclusion_converges_without_forced_accept_and_the_llm_critic_runs() -> None:
    llm = ScriptedLLM()

    result, repo, report_id = await _run(llm)

    assert result["revision_count"] == TWO_PASSES
    assert result["revision_count"] <= MAX_REVISIONS
    assert result["dropped_claim_ids"] == {"conclusion": ["conclusion-analysis-1+analysis-2"]}
    assert "forced_accept" not in result["critique"]
    assert result["critique"]["llm_critic"]["status"] == "ran"
    assert llm.critic_calls == 1
    assert llm.writer_calls == FIRST_PASS_WRITER_CALLS  # the second pass rebuilt the conclusion without a call
    assert result["final_version_no"] == 1
    conclusion = (await _persisted(repo, report_id))["conclusion"]
    assert _CONCLUSION_B in conclusion
    assert _SENTENCES[1] not in conclusion


@pytest.mark.asyncio
async def test_the_persisted_conclusion_carries_no_source_of_the_dropped_claim() -> None:
    _, repo, report_id = await _run(ScriptedLLM())

    conclusion = (await _persisted(repo, report_id))["conclusion"]

    assert "[S3]" in conclusion
    assert "[S1]" not in conclusion
    assert "[S2]" not in conclusion
    assert "Title 3" in conclusion
    assert "Title 1" not in conclusion
    assert "Title 2" not in conclusion


@pytest.mark.asyncio
async def test_run_whose_every_paragraph_is_rejected_fails_the_gate_as_empty_and_persists_nothing() -> None:
    llm = ScriptedLLM(refuse=True)

    result, repo, report_id = await _run(llm)

    assert result["failure_code"] == QUALITY_GATE_FAILED_FAILURE_CODE
    assert "analysis: empty body" in result["error"]
    assert result["revision_count"] == TWO_PASSES
    assert result.get("final_version_no") is None
    assert await repo.get_sections(report_id) == []
    assert llm.critic_calls == 0


@pytest.mark.asyncio
async def test_a_rewrite_that_fails_validation_keeps_the_paragraph_and_leaves_a_warning() -> None:
    llm = ScriptedLLM(boilerplate_claim=2)

    result, repo, report_id = await _run(llm)

    assert llm.analysis_calls[2] == TWO_PASSES
    assert result["final_version_no"] == 1
    analysis = (await _persisted(repo, report_id))["analysis"]
    assert _SENTENCES[2] in analysis
    assert _BOILERPLATE in analysis
    assert ("analysis", "analysis-2", "boilerplate_ending") in {
        (w["section"], w["claim_id"], w["code"]) for w in result["critic_warnings"]
    }


@pytest.mark.asyncio
async def test_a_paragraph_the_writer_rejects_is_retried_once_then_left_out_with_a_warning() -> None:
    llm = ScriptedLLM(refused_claim=2)

    result, repo, report_id = await _run(llm)

    assert llm.analysis_calls[2] == TWO_PASSES
    assert result["final_version_no"] == 1
    assert _SENTENCES[2] not in (await _persisted(repo, report_id))["analysis"]
    assert ("analysis", "analysis-2", "rejected_paragraph") in {
        (w["section"], w["claim_id"], w["code"]) for w in result["critic_warnings"]
    }


@pytest.mark.asyncio
async def test_run_without_analysis_claims_fails_the_quality_gate_in_one_pass() -> None:
    result, repo, report_id = await _run(ScriptedLLM(), Attempt(claims=[]))

    assert result["failure_code"] == QUALITY_GATE_FAILED_FAILURE_CODE
    assert "analysis: empty body" in result["error"]
    assert result["revision_count"] == 1
    assert await repo.get_sections(report_id) == []


@pytest.mark.asyncio
async def test_analysis_without_any_citation_marker_is_rejected_by_the_writer_and_fails_the_gate() -> None:
    result, repo, report_id = await _run(ScriptedLLM(cite_analysis=False, cite_conclusion=False))

    assert result["failure_code"] == QUALITY_GATE_FAILED_FAILURE_CODE
    assert "analysis: empty body" in result["error"]
    assert await repo.get_sections(report_id) == []


@pytest.mark.asyncio
async def test_a_rerun_on_the_same_thread_never_reuses_the_failed_attempts_paragraphs() -> None:
    llm = ScriptedLLM(cite_analysis=False, cite_conclusion=True)
    repo = MemoryReportGateway()
    user_id = uuid4()
    report = await repo.create_report("Test Report", "weekly_briefing", user_id)
    attempt = Attempt()
    graph = _graph(llm, attempt, repo)
    config = {"configurable": {"thread_id": "same-thread"}}
    first_input = {"report_id": str(report.report_id), "user_id": user_id}

    first = await graph.ainvoke(first_input, config)
    assert first["failure_code"] == QUALITY_GATE_FAILED_FAILURE_CODE

    llm.cite_analysis = True
    attempt.source_order = (4, 3, 2, 1)
    second = await graph.ainvoke(first_input, config)

    assert second.get("failure_code") is None
    assert second["final_version_no"] == 1
    conclusion = (await _persisted(repo, report.report_id))["conclusion"]
    fresh_map = SourceMap.from_dict(attempt.source_map())
    entries = [
        fresh_map.resolve(f"S{n}") for n in set(re.findall(r"\[S(\d)\]", conclusion.split("---", maxsplit=1)[0]))
    ]
    assert {entry.title for entry in entries if entry is not None} == {"Title 3", "Title 4"}


def _cited_sources(body: str) -> set[str]:
    return set(re.findall(r"\[S\d+\]", body.split("\n\n---", maxsplit=1)[0]))


@pytest.mark.asyncio
async def test_a_paragraph_accepted_only_on_a_later_pass_is_never_cited_without_being_in_the_persisted_analysis() -> (
    None
):
    result, repo, report_id = await _run(LateClaimLLM())

    assert result["final_version_no"] == 1
    persisted = await _persisted(repo, report_id)
    assert "[S2]" in _cited_sources(persisted["conclusion"])
    for section in ("conclusion", "executive_summary"):
        assert _cited_sources(persisted[section]) <= _cited_sources(persisted["analysis"]), section


_POLITE_SENTENCE = "この点は注目されています。"
_HEADING = "## 見出し\n"


class ShrinkingDefectsLLM(ScriptedLLM):
    """Writes the second analysis claim with three defect kinds, then with two on the rewrite."""

    group_a_repeats_the_analysis = False

    def _analysis_text(self, claim_no: int, cite: str) -> str:
        if claim_no != LATE_CLAIM:
            return super()._analysis_text(claim_no, cite)
        self.analysis_calls[claim_no] = self.analysis_calls.get(claim_no, 0) + 1
        body = _SENTENCES[claim_no] + cite + _POLITE_SENTENCE + _BOILERPLATE
        return _HEADING + body if self.analysis_calls[claim_no] == 1 else body


@pytest.mark.asyncio
async def test_a_rewrite_that_removes_a_defect_kind_beats_the_body_it_replaced() -> None:
    result, repo, report_id = await _run(ShrinkingDefectsLLM())

    assert result["final_version_no"] == 1
    persisted = await _persisted(repo, report_id)
    assert _SENTENCES[LATE_CLAIM] in persisted["analysis"]
    assert "## " not in persisted["analysis"]
