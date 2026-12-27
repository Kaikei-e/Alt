"""LangGraph state definition for report generation pipeline."""

from __future__ import annotations

from typing import Literal, TypedDict

# Runtime import, not TYPE_CHECKING: LangGraph resolves the annotations of this
# TypedDict when a StateGraph is built, so a deferred name fails at graph build.
from uuid import UUID


class SectionCitationDict(TypedDict, total=False):
    """Citation linking a claim/paragraph to its evidence source (see SectionCitation)."""

    claim_id: str
    source_id: str
    source_type: str
    quote: str
    offset_start: int
    offset_end: int
    # Added when the citation is stored; reports stored earlier have only source_id.
    short_id: str
    title: str
    url: str
    published_at: str


class PlannedClaimDict(TypedDict, total=False):
    """Section claim plan entry (see domain.claim.PlannedClaim)."""

    claim_id: str
    claim: str
    claim_type: str
    evidence_ids: list[str]
    supporting_quotes: list[str]
    numeric_facts: list[str]
    novelty_against: list[str]
    must_cite: bool
    quote_source_ids: list[str]
    source_claim_ids: list[str]
    claim_origin: Literal["planned", "grouped"]  # conclusion claims: planner sentence vs. concatenated sources


class SectionParagraphDict(TypedDict, total=False):
    """One generated paragraph, keyed by claim_id (see WriterNode)."""

    claim_id: str
    claim_text: str
    body: str
    status: str
    citations: list[SectionCitationDict]
    revision_feedback: str
    source_claim_ids: list[str]  # claims a conclusion/summary paragraph integrates


class FailureModeDict(TypedDict, total=False):
    """GroUSE failure mode detection, flattened for state persistence."""

    mode: str
    section: str
    description: str


class WeakFacetDict(TypedDict, total=False):
    """Facet with hit_count below WEAK_FACET_THRESHOLD (see GathererNode)."""

    section_key: str
    facet_index: int
    intent: str
    raw_query: str
    hit_count: int
    threshold: int


class ReportGenerationState(TypedDict, total=False):
    """State passed between graph nodes."""

    report_id: str
    run_id: str
    user_id: UUID
    brief: dict  # ReportBrief.to_dict() — typed input specification
    scope: dict  # deprecated, kept for backward compat during migration
    outline: list[dict]
    evidence: list[dict]
    curated: list[dict]
    curated_by_section: dict[str, list[dict]]  # section_key → curated evidence
    relevant_evidence_count: int  # articles that cleared the relevance floor, before the per-section cap
    scored_evidence_count: int  # articles the relevance scorer was asked about
    unscored_evidence_count: int  # article candidates left unscored by the scoring cap
    source_map: dict  # SourceMap.to_dict() — UUID → short ID mapping
    hydrated_evidence: dict[str, str]  # article_id → body text
    compressed_evidence: dict[str, list[dict]]  # article_id → CompressedSpan dicts
    quote_selector_work_items: list[dict]  # checkpoint-safe per-article queue
    quote_selector_cursor: int  # current position in quote_selector_work_items
    selected_quotes: list[dict]  # SelectedQuote dicts from QuoteSelectorNode
    fact_normalizer_work_quotes: list[dict]  # checkpoint-safe per-quote queue
    fact_normalizer_cursor: int  # current position in fact_normalizer_work_quotes
    extracted_facts: list[dict]  # ExtractedFact dicts from FactNormalizerNode
    claim_plans: dict[str, list[PlannedClaimDict]]  # section_key → PlannedClaim dicts
    planned_synthesis_claims: dict[str, list[PlannedClaimDict]]  # conclusion key → the planner's own claims
    section_citations: dict[str, list[SectionCitationDict]]  # section_key → citation objects
    sections: dict[str, str]  # section_key → body
    critique: dict | None
    critic_revision_no: int  # monotonic marker to keep revision loops progressing
    failure_modes: list[FailureModeDict]  # GroUSE failure mode detections
    weak_facets: list[WeakFacetDict]  # Facets with hit_count < threshold, for future query rewrite
    retrieval_debug: dict  # Per-facet variant hit counts for debugging (Issue 7)
    revision_count: int
    section_paragraphs: dict[str, list[SectionParagraphDict]]  # section_key → GeneratedParagraph dicts
    best_sections: dict[str, str]  # section_key → best non-empty, non-blocking body
    best_section_metrics: dict[str, dict]  # section_key → {"blocking_count": int, "char_len": int}
    best_section_citations: dict[str, list[SectionCitationDict]]  # section_key → citations for best_sections
    claim_feedbacks: dict[str, list[dict]]  # section_key → [{"claim_id", "action", "reason"}]
    accepted_claims_by_section: dict[str, list[dict]]  # section_key → accepted claims used for synthesis/debug
    dropped_claim_ids: dict[str, list[str]]  # section_key → claims the critic removed to resolve duplication
    rewritten_claim_ids: dict[str, list[str]]  # section_key → claims already regenerated once on critic feedback
    retried_claim_ids: dict[str, list[str]]  # section_key → writer-rejected claims already sent back once
    critic_warnings: list[dict]  # findings left in the report after their one rewrite (or with no pass left)
    quality_gate_failure: str | None  # set by the critic when the content gate refuses to persist a version
    final_version_no: int | None
    error: str | None
    failure_code: str | None  # set by finalize_guard when aborting without persisting a version
