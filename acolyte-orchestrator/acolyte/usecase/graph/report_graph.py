"""LangGraph report generation pipeline."""

from __future__ import annotations

from datetime import UTC, datetime
from typing import TYPE_CHECKING

import structlog
from langgraph.graph import END, StateGraph
from langgraph.graph.state import CompiledStateGraph

from acolyte.config.settings import Settings
from acolyte.domain.quote_candidate import QuoteCandidatePolicy
from acolyte.domain.time_window import WindowRules
from acolyte.usecase.graph.nodes.compressor_node import CompressorNode
from acolyte.usecase.graph.nodes.critic_node import CriticNode, should_revise
from acolyte.usecase.graph.nodes.curator_node import RERANK_FAILED_FAILURE_CODE, CuratorNode
from acolyte.usecase.graph.nodes.fact_normalizer_node import FactNormalizerNode, should_continue_fact_normalization
from acolyte.usecase.graph.nodes.finalizer_node import FinalizerNode
from acolyte.usecase.graph.nodes.gatherer_node import GathererNode
from acolyte.usecase.graph.nodes.hydrator_node import HydratorNode
from acolyte.usecase.graph.nodes.planner_node import PlannerNode
from acolyte.usecase.graph.nodes.quote_selector_node import QuoteSelectorNode, should_continue_quote_selection
from acolyte.usecase.graph.nodes.section_planner_node import SectionPlannerNode
from acolyte.usecase.graph.nodes.writer_node import WriterNode
from acolyte.usecase.graph.state import ReportGenerationState

if TYPE_CHECKING:
    from collections.abc import Callable

    from acolyte.domain.fusion import FusionStrategy
    from acolyte.port.article_content import ArticleContentPort
    from acolyte.port.evidence_provider import EvidenceProviderPort
    from acolyte.port.llm_provider import LLMProviderPort
    from acolyte.port.relevance_scorer import RelevanceScorerPort
    from acolyte.port.report_repository import ReportRepositoryPort

logger = structlog.get_logger(__name__)

# Surfaced via state["failure_code"] when the finalize guard aborts a run.
# connect_service._run_pipeline_locked forwards this to JobQueuePort.fail_run
# instead of the generic "pipeline_error" code (CLAUDE.md Rule 8).
NO_EVIDENCE_FAILURE_CODE = "no_evidence"

# Curated evidence existed, but the article-text pipeline (hydrator→
# compressor→quote_selector→fact_normalizer) produced zero groundable text
# for the writer to cite. The case where the hydrator read nothing at all is
# caught earlier and more precisely by EVIDENCE_HYDRATE_FAILED_FAILURE_CODE;
# this code remains the verdict for runs that hydrated some text and still
# ended up with nothing citable.
NO_CONTENT_FAILURE_CODE = "no_content"

# The hydrator asked alt-data-hub for every curated article's text and got none
# of it back. Distinct from NO_CONTENT_FAILURE_CODE, which is the
# end-of-pipeline verdict. Deliberately absent from start_run_uc's
# circuit-breaker set — unlike no_evidence / no_content this failure is
# transient: it clears when alt-data-hub does.
EVIDENCE_HYDRATE_FAILED_FAILURE_CODE = "evidence_hydrate_failed"

# Fewer articles cleared the relevance floor than min_relevant_evidence. The request,
# the corpus and the floor decide it far more than the planner's facets or the
# scorer's availability do, so a retry within the breaker's cooldown rarely changes the
# outcome and the code is in start_run_uc's circuit-breaker set (unlike
# RERANK_FAILED_FAILURE_CODE, which clears when news-creator does).
INSUFFICIENT_EVIDENCE_FAILURE_CODE = "insufficient_evidence"


def _utc_now() -> datetime:
    return datetime.now(UTC)


# The critic's content gate refused to persist a version: a section is empty or
# only a refusal, or the analysis cites nothing. Like evidence_hydrate_failed it is
# absent from start_run_uc's circuit-breaker set — the writer is stochastic, so
# an immediate retry may well succeed.
QUALITY_GATE_FAILED_FAILURE_CODE = "quality_gate_failed"


async def _reset_failure_state(state: ReportGenerationState) -> dict:
    """Clear the previous attempt's failure at the start of every re-run.

    "error" and "failure_code" are LastValue channels and no node ever writes
    them back to None, so a checkpointed run that already failed restores them.
    connect_service's "terminal checkpoint without final_version_no, re-running
    pipeline" branch — the one scripts/resume_run.py drives — hands the initial
    state straight to ainvoke, so without this reset _finalize_guard reads the
    *previous* attempt's error and aborts with no_evidence before the re-run has
    gathered anything; that fresh no_evidence then trips start_run_uc's
    10-minute circuit breaker, blocking the ordinary retry as well.

    The quote-selector and fact-normalizer progress and outputs are cleared
    for the same reason: a re-run after the quote guard aborted would otherwise
    "complete" quote selection at once on the previous attempt's empty result.
    The attempt's claim plans, written sections, critic ledger and pass count
    are cleared too: they belong to the previous attempt's evidence.

    Only entry-point re-runs pass through here. A mid-pipeline resume
    (ainvoke(None) with pending nodes) continues from where it stopped by
    design, and its channels are the ones that attempt actually produced.
    """
    return {
        "error": None,
        "failure_code": None,
        "quote_selector_work_items": None,
        "quote_selector_cursor": 0,
        "selected_quotes": [],
        "fact_normalizer_work_quotes": None,
        "fact_normalizer_cursor": 0,
        "extracted_facts": [],
        "quality_gate_failure": None,
        "dropped_claim_ids": {},
        "rewritten_claim_ids": {},
        "retried_claim_ids": {},
        "critic_warnings": [],
        # Everything section_planner, writer and critic produced for the previous attempt, so a re-run on the
        # same thread never reuses a paragraph whose [Sn] markers resolved against another attempt's sources.
        "claim_plans": None,
        "planned_synthesis_claims": {},
        "accepted_claims_by_section": {},
        "section_paragraphs": {},
        "sections": {},
        "section_citations": {},
        "best_sections": {},
        "best_section_metrics": {},
        "best_section_citations": {},
        "critique": None,
        "claim_feedbacks": {},
        "failure_modes": [],
        "revision_count": 0,
        "critic_revision_no": 0,
    }


class _RelevanceGuard:
    """Abort at the curation boundary when too little relevant evidence was found.

    The run ends before hydration, so no inference is spent and nothing is
    persisted. A scoring failure already carries its own failure_code from
    the curator; a gatherer failure keeps the no_evidence verdict it would
    have reached at the end of the pipeline.
    """

    def __init__(self, min_relevant: int) -> None:
        self._min_relevant = min_relevant

    async def __call__(self, state: ReportGenerationState) -> dict:
        if state.get("failure_code") == RERANK_FAILED_FAILURE_CODE:
            return {}
        relevant = state.get("relevant_evidence_count", 0)
        if relevant >= self._min_relevant:
            return {}
        if state.get("error"):
            return {"failure_code": NO_EVIDENCE_FAILURE_CODE}
        return {
            "failure_code": INSUFFICIENT_EVIDENCE_FAILURE_CODE,
            "error": (
                f"Only {relevant} relevant articles found (minimum {self._min_relevant}; "
                f"scored {state.get('scored_evidence_count', 0)}, surviving {relevant}, "
                f"unscored {state.get('unscored_evidence_count', 0)}) — "
                "aborting before any text is read or written"
            ),
        }


def _route_relevance_guard(state: ReportGenerationState) -> str:
    return "abort" if state.get("failure_code") else "continue"


async def _route_quote_selector(state: ReportGenerationState) -> str:
    return should_continue_quote_selection(state)


async def _route_fact_normalizer(state: ReportGenerationState) -> str:
    return should_continue_fact_normalization(state)


async def _route_critic(state: ReportGenerationState) -> str:
    return should_revise(state)


def _compressed_char_count(compressed_evidence: dict[str, list[dict]]) -> int:
    """Total character count across every CompressedSpan the compressor kept."""
    return sum(len(span.get("text", "")) for spans in compressed_evidence.values() for span in spans)


def _curated_article_count(state: ReportGenerationState) -> int:
    """How many distinct article bodies HydratorNode was asked to fetch.

    Mirrors HydratorNode's own selection — curated_by_section when the curator
    produced one, else the flat curated list — because the guard below has to
    count exactly the set the hydrator requested.
    """
    curated_by_section = state.get("curated_by_section")
    if curated_by_section:
        items = [item for section_items in curated_by_section.values() for item in section_items]
    else:
        items = state.get("curated", [])
    return len({item.get("id", "") for item in items if item.get("type") == "article"})


def _hydration_failed(state: ReportGenerationState) -> bool:
    """True when the hydrator asked for article bodies and got none of them."""
    return _curated_article_count(state) > 0 and not state.get("hydrated_evidence")


async def _hydration_guard(state: ReportGenerationState) -> dict:
    """Abort at the hydration boundary when no article text could be read.

    HydratorNode reports `hydrated=0/N` at INFO and returns an empty dict, so
    the compressor, quote_selector and fact_normalizer then spend the run's
    whole LLM budget on nothing before _finalize_guard finally calls it
    no_content. Failing here instead names the actual cause (alt-data-hub
    returned no text for any curated article) and costs no
    inference (CLAUDE.md Rule 8: no silent fallback).
    """
    if not _hydration_failed(state):
        return {}
    return {
        "failure_code": EVIDENCE_HYDRATE_FAILED_FAILURE_CODE,
        "error": (
            f"Could not read any of the {_curated_article_count(state)} curated articles "
            "(hydrated 0) — aborting before the extraction pipeline runs on nothing"
        ),
    }


async def _quote_guard(state: ReportGenerationState) -> dict:
    """Abort at the quote-selection boundary when no quote survived cleaning.

    Without it the run would spend fact normalisation, section planning and
    every writer/critic pass on nothing and only then fail as no_evidence,
    which names the wrong cause.
    """
    if state.get("selected_quotes"):
        return {}
    return {
        "failure_code": NO_CONTENT_FAILURE_CODE,
        "error": "Quote selection left no usable quote — aborting before fact normalisation",
    }


def _route_quote_guard(state: ReportGenerationState) -> str:
    return "continue" if state.get("selected_quotes") else "abort"


def _route_hydration_guard(state: ReportGenerationState) -> str:
    # Recomputed rather than read off failure_code: on a mid-pipeline resume the
    # checkpoint still carries the previous attempt's failure_code (see
    # _reset_failure_state), which must not divert a healthy hydration.
    return "abort" if _hydration_failed(state) else "hydrated"


async def _finalize_guard(state: ReportGenerationState) -> dict:
    """Abort before finalizer instead of persisting a hollow version.

    Runs on every path into "accept" (including the MAX_REVISIONS forced
    accept in should_revise), so a gatherer failure or empty curated evidence
    can never reach FinalizerNode.bump_version — no version is stamped for a
    run that has nothing to report. Sets failure_code so connect_service's
    fail_run path records why, instead of the generic "pipeline_error".
    """
    if state.get("error"):
        return {"failure_code": NO_EVIDENCE_FAILURE_CODE}
    if not state.get("curated"):
        return {
            "failure_code": NO_EVIDENCE_FAILURE_CODE,
            "error": "No curated evidence available — aborting before persisting a hollow version",
        }

    no_hydrated_articles = not state.get("hydrated_evidence")
    no_compressed_chars = _compressed_char_count(state.get("compressed_evidence", {})) == 0
    no_facts = not state.get("extracted_facts")
    no_quotes = not state.get("selected_quotes")
    if no_hydrated_articles and no_compressed_chars and no_facts and no_quotes:
        return {
            "failure_code": NO_CONTENT_FAILURE_CODE,
            "error": (
                "Article pipeline produced zero groundable content "
                "(0 hydrated articles, 0 compressed chars, 0 facts, 0 quotes) "
                "despite curated evidence — aborting before persisting a hollow version"
            ),
        }

    if gate_failure := state.get("quality_gate_failure"):
        return {"failure_code": QUALITY_GATE_FAILED_FAILURE_CODE, "error": gate_failure}

    return {}


def _route_finalize_guard(state: ReportGenerationState) -> str:
    return "abort" if state.get("failure_code") else "finalize"


def _quote_policy(settings: Settings) -> QuoteCandidatePolicy:
    return QuoteCandidatePolicy(
        max_chars=settings.quote_max_chars,
        max_symbol_ratio=settings.quote_max_symbol_ratio,
        preamble_max_chars=settings.quote_preamble_max_chars,
        min_chars=settings.quote_min_chars,
        fallback_min_chars=settings.quote_fallback_min_chars,
    )


def _add_review_edges(graph: StateGraph) -> None:
    graph.add_edge("writer", "critic")
    graph.add_conditional_edges(
        "critic",
        _route_critic,
        {"revise": "writer", "accept": "finalize_guard"},
    )
    graph.add_conditional_edges(
        "finalize_guard",
        _route_finalize_guard,
        {"finalize": "finalizer", "abort": END},
    )
    graph.add_edge("finalizer", END)


def build_report_graph(  # noqa: PLR0913 — top-level graph factory wires every node's dependency
    llm: LLMProviderPort,
    evidence: EvidenceProviderPort,
    report_repo: ReportRepositoryPort,
    *,
    relevance_scorer: RelevanceScorerPort,
    article_content: ArticleContentPort,
    fusion: FusionStrategy | None = None,
    checkpointer: object | None = None,
    settings: Settings | None = None,
    hyde_generator: object | None = None,
    clock: Callable[[], datetime] = _utc_now,
) -> CompiledStateGraph:
    """Build the report generation StateGraph.

    Pipeline:
      reset_failure_state → planner → gatherer → curator → relevance_guard → hydrator → hydration_guard → compressor → quote_selector → quote_guard → fact_normalizer → section_planner → writer → critic → finalize_guard → finalizer

    Note: ExtractorNode (usecase/graph/nodes/extractor_node.py) implements an
    older single-pass extraction strategy and is not wired into this graph —
    quote_selector + fact_normalizer replaced it with a two-phase approach.

    Revision loop: critic → writer (section_planner is NOT re-run on revision;
    claim_plans persist in state; the writer skips claims the critic dropped and
    regenerates only the paragraphs the critic sent back, each at most once).

    reset_failure_state: clears the error / failure_code channels a failed
    checkpoint restores, so an operator re-run (scripts/resume_run.py) isn't
    aborted by the previous attempt's failure.

    relevance_guard: aborts straight to END when the curator's scorer failed or
    fewer than min_relevant_evidence articles cleared the relevance floor, before
    any text is read or any LLM call is made.

    hydration_guard: aborts straight to END when the curator selected articles
    but alt-data-hub returned the text of none of them, which otherwise burns
    the whole LLM budget on empty input.

    quote_guard: aborts straight to END when quote selection left no usable quote.

    finalize_guard: runs on every critic "accept" route (including the
    MAX_REVISIONS forced accept) and aborts straight to END — without
    persisting a version — when the gatherer reported an error, curated
    evidence is empty, the article pipeline produced zero groundable content,
    or the critic's content gate refused the final sections (CLAUDE.md Rule 8:
    no silent fallback to a hollow version).
    """
    pipeline_settings = settings if settings is not None else Settings()
    quote_policy = _quote_policy(pipeline_settings)
    incremental_extract = checkpointer is not None

    graph = StateGraph(ReportGenerationState)  # type: ignore[bad-specialization]
    graph.add_node("reset_failure_state", _reset_failure_state)
    graph.add_node("planner", PlannerNode(llm))
    graph.add_node(
        "gatherer",
        GathererNode(
            evidence,
            fusion=fusion,
            hyde_generator=hyde_generator,  # type: ignore[arg-type]
            clock=clock,
            window_rules=WindowRules(
                recent_days=pipeline_settings.recent_window_days,
                utc_offset_hours=pipeline_settings.time_window_utc_offset_hours,
                min_hours=pipeline_settings.time_window_min_hours,
                month_min_days=pipeline_settings.time_window_month_min_days,
                year_min_days=pipeline_settings.time_window_year_min_days,
            ),
        ),
    )
    graph.add_node("curator", CuratorNode(relevance_scorer, pipeline_settings))
    graph.add_node("relevance_guard", _RelevanceGuard(pipeline_settings.min_relevant_evidence))
    graph.add_node(
        "hydrator",
        HydratorNode(
            article_content,
            max_body_chars=pipeline_settings.article_body_max_chars,
            concurrency=pipeline_settings.article_fetch_concurrency,
        ),
    )
    graph.add_node("hydration_guard", _hydration_guard)
    graph.add_node("compressor", CompressorNode(policy=quote_policy))
    graph.add_node("quote_selector", QuoteSelectorNode(llm, policy=quote_policy, incremental=incremental_extract))
    graph.add_node("quote_guard", _quote_guard)
    graph.add_node("fact_normalizer", FactNormalizerNode(llm, pipeline_settings, incremental=incremental_extract))
    graph.add_node("section_planner", SectionPlannerNode(llm, settings=pipeline_settings))
    graph.add_node("writer", WriterNode(llm, settings=pipeline_settings))
    graph.add_node("critic", CriticNode(llm, settings=pipeline_settings))
    graph.add_node("finalize_guard", _finalize_guard)
    graph.add_node("finalizer", FinalizerNode(report_repo))

    graph.set_entry_point("reset_failure_state")
    graph.add_edge("reset_failure_state", "planner")
    graph.add_edge("planner", "gatherer")
    graph.add_edge("gatherer", "curator")
    graph.add_edge("curator", "relevance_guard")
    graph.add_conditional_edges("relevance_guard", _route_relevance_guard, {"continue": "hydrator", "abort": END})
    graph.add_edge("hydrator", "hydration_guard")
    graph.add_conditional_edges("hydration_guard", _route_hydration_guard, {"hydrated": "compressor", "abort": END})
    graph.add_edge("compressor", "quote_selector")
    graph.add_conditional_edges("quote_guard", _route_quote_guard, {"continue": "fact_normalizer", "abort": END})
    if incremental_extract:
        graph.add_conditional_edges(
            "quote_selector", _route_quote_selector, {"more": "quote_selector", "done": "quote_guard"}
        )
        graph.add_conditional_edges(
            "fact_normalizer", _route_fact_normalizer, {"more": "fact_normalizer", "done": "section_planner"}
        )
    else:
        graph.add_edge("quote_selector", "quote_guard")
        graph.add_edge("fact_normalizer", "section_planner")
    graph.add_edge("section_planner", "writer")
    _add_review_edges(graph)

    compile_kwargs: dict = {}
    if checkpointer is not None:
        compile_kwargs["checkpointer"] = checkpointer
    return graph.compile(**compile_kwargs)
