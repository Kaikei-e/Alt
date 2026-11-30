"""Critic node — deterministic remediation, a content gate and a recorded LLM verdict.

Guarantees, per pass over what the writer produced:

* A duplicated claim is dropped (the writer never writes it again); a defect a
  rewrite can fix sends the paragraph back at most once per claim, with the
  offending text quoted; after that it is only a warning.
* A paragraph the writer rejected (unambiguous model self-reference, a prompt
  leak, a citation-format violation, no visible ``[Sn]`` marker, an empty
  response) is sent back at most once per claim with a fixed description of
  the violation; a second rejection is final for the run and only a warning.
  Its claim never counted as accepted, so nothing downstream was built on it.
  A critic-requested rewrite that the writer then rejects leaves the previously
  accepted paragraph in place; the unfixed finding becomes the warning.
* The loop ends when nothing is left to send back or the pass limit is reached.
  Then the content gate runs on the bodies that will be persisted: an empty
  section, or an analysis without a visible ``[Sn]`` marker, fails the run. The
  LLM critic judges those same bodies; its answer is recorded and never routes
  another writer pass.
* Best-revision selection prefers fewer findings, then the latest body, and
  never keeps a body built from claims that have since been dropped.

The remaining detectors (FM3/FM4/FM5/FM8/FM9/FM10/FM11/FM13) are recorded in
``failure_modes`` only: no rewrite of a paragraph can fix a section-level score.
"""

from __future__ import annotations

import xml.etree.ElementTree as ET
from dataclasses import dataclass
from typing import TYPE_CHECKING

import structlog

from acolyte.config.settings import Settings
from acolyte.domain.critic_remediation import Assessment, ParagraphInput, assess_paragraphs
from acolyte.domain.critic_taxonomy import FailureMode, FailureModeDetection
from acolyte.domain.prompt_safety import escape_xml_delimiters, neutralize_evidence_line
from acolyte.domain.quality_gate import evaluate_quality_gate, visible_citation_count
from acolyte.domain.report_quality import extract_citations
from acolyte.domain.retry_feedback import retry_instruction
from acolyte.domain.source_map import SourceMap
from acolyte.port.llm_provider import LLMMode
from acolyte.usecase.graph.best_sections import BestSections, select_final_sections
from acolyte.usecase.graph.state import (
    PlannedClaimDict,
    ReportGenerationState,
    SectionCitationDict,
    SectionParagraphDict,
)
from acolyte.usecase.graph.xml_parse import XmlParseError, normalize_critic_output, parse_xmlish_block

if TYPE_CHECKING:
    from acolyte.port.llm_provider import LLMProviderPort

logger = structlog.get_logger(__name__)

MAX_REVISIONS = 3

_FIXED_MIN_SECTION_LENGTH_BY_ROLE = {
    "executive_summary": 80,
    "general": 100,
}

CRITIC_PROMPT = """You are a strict report quality critic. Evaluate these report sections for the topic: {topic}

{sections}

Check for:
1. Title/scope relevancy — does each section's content match its title and the overall topic?
2. Unsupported claims — are there claims not backed by the referenced evidence?
3. Overall quality — is the report informative, well-structured, and non-repetitive?

Wrap your entire response in <critic> tags. Use this exact format:
<critic>
  <reasoning>your evaluation</reasoning>
  <verdict>accept or revise</verdict>
  <revise_section>section_key</revise_section>
  <feedback>
    <section>section_key</section>
    <message>specific revision instructions</message>
  </feedback>
</critic>

Output ONLY the <critic> block. No other text.
Be STRICT. Reject reports with off-topic content, meta-commentary, or unsupported claims."""


def detect_incomplete_sections(
    sections: dict[str, str],
    outline: list[dict],
    minimum_lengths: dict[str, int],
) -> list[FailureModeDetection]:
    """FM3: Detect sections that are missing or shorter than the minimum their claims' evidence implies."""
    detections: list[FailureModeDetection] = []
    for section in outline:
        key = section.get("key", "")
        body = sections.get(key, "")
        min_len = minimum_lengths.get(key, 0)
        if not body:
            detections.append(
                FailureModeDetection(
                    mode=FailureMode.FM3_INCOMPLETE_INFORMATION,
                    severity="warning",
                    section_key=key,
                    description=f"Section '{key}' is missing",
                )
            )
        elif len(body) < min_len:
            detections.append(
                FailureModeDetection(
                    mode=FailureMode.FM3_INCOMPLETE_INFORMATION,
                    severity="warning",
                    section_key=key,
                    description=f"Section '{key}' is too short ({len(body)} chars, min {min_len})",
                )
            )
    return detections


def detect_empty_body(
    sections: dict[str, str],
    outline: list[dict],
) -> list[FailureModeDetection]:
    """FM4: Record sections with an empty body (the content gate decides whether that fails the run)."""
    detections: list[FailureModeDetection] = []
    for section in outline:
        key = section.get("key", "")
        body = sections.get(key, "")
        if not body.strip():
            detections.append(
                FailureModeDetection(
                    mode=FailureMode.FM4_EMPTY_BODY,
                    severity="warning",
                    section_key=key,
                    description=f"Section '{key}' has empty body",
                )
            )
    return detections


def detect_zero_claims(
    claim_plans: dict[str, list[PlannedClaimDict]],
    outline: list[dict],
    extracted_facts: list[dict] | None = None,
) -> list[FailureModeDetection]:
    """FM5: Record sections with zero claims although evidence exists (nothing can regenerate a plan here)."""
    detections: list[FailureModeDetection] = []
    has_evidence = bool(extracted_facts)

    for section in outline:
        key = section.get("key", "")
        claims = claim_plans.get(key, [])
        if not claims and has_evidence:
            detections.append(
                FailureModeDetection(
                    mode=FailureMode.FM5_ZERO_CLAIMS,
                    severity="warning",
                    section_key=key,
                    description=f"Section '{key}' has zero claims despite available evidence",
                )
            )
    return detections


def detect_es_numeric_absence(
    claim_plans: dict[str, list[PlannedClaimDict]],
    outline: list[dict],
) -> list[FailureModeDetection]:
    """FM11: Detect ES without numeric facts → warning."""
    detections: list[FailureModeDetection] = []
    for section in outline:
        if section.get("section_role") != "executive_summary":
            continue
        key = section.get("key", "")
        claims = claim_plans.get(key, [])
        has_numeric = any(claim.get("numeric_facts") for claim in claims)
        if claims and not has_numeric:
            detections.append(
                FailureModeDetection(
                    mode=FailureMode.FM11_ES_NUMERIC_ABSENCE,
                    severity="warning",
                    section_key=key,
                    description=f"Executive summary '{key}' has no numeric data in claims",
                    suggested_fix=f"Include at least one claim with numeric facts in '{key}'.",
                )
            )
    return detections


CONCLUSION_DUPLICATION_THRESHOLD = 0.20  # Jaccard bigram overlap
_MIN_BIGRAM_CHARS = 2
_MIN_CROSS_CLAIM_SOURCE_REFS = 2


def _bigrams(text: str) -> set[tuple[str, str]]:
    """Extract character bigrams from text, ignoring whitespace."""
    chars = text.replace(" ", "").replace("\n", "")
    return {(chars[i], chars[i + 1]) for i in range(len(chars) - 1)} if len(chars) >= _MIN_BIGRAM_CHARS else set()


def _paragraph_source_ids(para: SectionParagraphDict, source_map: SourceMap | None) -> set[str]:
    """Evidence source IDs of the ``[Sn]`` markers present in the paragraph body.

    Persisted citations come from the claim's evidence, not from what the text
    says, so only the markers in the body show which sources it integrates.
    """
    if source_map is None:
        return set()
    entries = (source_map.resolve(c.key) for c in extract_citations(para.get("body", "")) if c.kind == "short_id")
    return {entry.source_id for entry in entries if entry is not None}


def _claim_synthesis_ratio(
    section_paragraphs: dict[str, list[SectionParagraphDict]],
    conclusion_keys: set[str],
    analysis_source_ids: set[str],
    source_map: SourceMap | None = None,
) -> float:
    """Calculate cross-claim synthesis ratio for conclusion paragraphs.

    Returns 0.0-1.0: fraction of conclusion paragraphs that cite evidence
    sources from multiple analysis-section sources (cross-source synthesis).
    A paragraph that restates a single source scores 0; one that integrates
    multiple sources also cited by the analysis section scores 1.
    """
    conclusion_paras: list[SectionParagraphDict] = []
    for key in conclusion_keys:
        conclusion_paras.extend(section_paragraphs.get(key, []))

    if not conclusion_paras:
        return 0.0

    cross_claim_count = 0
    for para in conclusion_paras:
        # Check how many analysis-cited sources this paragraph references
        source_refs = _paragraph_source_ids(para, source_map) & analysis_source_ids
        if len(source_refs) >= _MIN_CROSS_CLAIM_SOURCE_REFS:
            cross_claim_count += 1

    return cross_claim_count / len(conclusion_paras)


def detect_conclusion_analysis_duplication(
    sections: dict[str, str],
    outline: list[dict],
    *,
    section_paragraphs: dict[str, list[SectionParagraphDict]] | None = None,
    source_map: SourceMap | None = None,
) -> list[FailureModeDetection]:
    """FM8: Record conclusion-analysis overlap together with the cross-source synthesis ratio.

    Axis 1: Bigram Jaccard overlap (lexical similarity)
    Axis 2: Cross-claim synthesis ratio (semantic differentiation)

    Always a warning: sentence-level duplicates are handled per paragraph by
    the remediation step, and no section-level rewrite can fix this score.
    """
    analysis_keys = {s.get("key", "") for s in outline if s.get("section_role") == "analysis"}
    conclusion_keys = {s.get("key", "") for s in outline if s.get("section_role") == "conclusion"}

    if not analysis_keys or not conclusion_keys:
        return []

    analysis_text = " ".join(sections.get(k, "") for k in analysis_keys)
    conclusion_text = " ".join(sections.get(k, "") for k in conclusion_keys)

    if not analysis_text.strip() or not conclusion_text.strip():
        return []

    a_bigrams = _bigrams(analysis_text)
    c_bigrams = _bigrams(conclusion_text)

    if not a_bigrams or not c_bigrams:
        return []

    intersection = a_bigrams & c_bigrams
    union = a_bigrams | c_bigrams
    jaccard = len(intersection) / len(union)

    if jaccard <= CONCLUSION_DUPLICATION_THRESHOLD:
        return []

    # Axis 2: synthesis ratio, only when the paragraphs of every section it reads are at hand
    synthesis_ratio: float | None = None
    if section_paragraphs and (analysis_keys | conclusion_keys) <= section_paragraphs.keys():
        analysis_source_ids: set[str] = set()
        for key in analysis_keys:
            for para in section_paragraphs.get(key, []):
                analysis_source_ids |= _paragraph_source_ids(para, source_map)
        synthesis_ratio = _claim_synthesis_ratio(section_paragraphs, conclusion_keys, analysis_source_ids, source_map)

    ratio_text = "not computed" if synthesis_ratio is None else f"{synthesis_ratio:.2f}"
    description = (
        f"Conclusion-Analysis bigram Jaccard overlap {jaccard:.2f} exceeds threshold "
        f"{CONCLUSION_DUPLICATION_THRESHOLD} with synthesis ratio {ratio_text}"
    )

    return [
        FailureModeDetection(
            mode=FailureMode.FM8_CONCLUSION_ANALYSIS_DUPLICATION,
            severity="warning",
            section_key=next(iter(conclusion_keys)),
            description=description,
        )
    ]


NOVELTY_VIOLATION_THRESHOLD = 0.20  # Same Jaccard threshold as FM8


def detect_insufficient_citations(
    outline: list[dict],
    section_citations: dict[str, list[SectionCitationDict]],
) -> list[FailureModeDetection]:
    """FM9: Detect sections with fewer citations than min_citations contract."""
    detections: list[FailureModeDetection] = []
    for section in outline:
        key = section.get("key", "")
        min_cites = section.get("min_citations", 0)
        if min_cites <= 0:
            continue
        actual = len(section_citations.get(key, []))
        if actual < min_cites:
            detections.append(
                FailureModeDetection(
                    mode=FailureMode.FM9_INSUFFICIENT_CITATIONS,
                    severity="warning",
                    section_key=key,
                    description=f"Section '{key}' has {actual} citations, minimum required is {min_cites}",
                    suggested_fix=f"Add more cited evidence to section '{key}' to meet the {min_cites} citation minimum.",
                )
            )
    return detections


def detect_novelty_violation(
    sections: dict[str, str],
    outline: list[dict],
) -> list[FailureModeDetection]:
    """FM10: Detect sections that violate novelty_against contract via bigram Jaccard overlap."""
    detections: list[FailureModeDetection] = []
    for section_def in outline:
        key = section_def.get("key", "")
        novelty_against = section_def.get("novelty_against", [])
        if not novelty_against:
            continue

        section_text = sections.get(key, "")
        if not section_text.strip():
            continue

        s_bigrams = _bigrams(section_text)
        if not s_bigrams:
            continue

        for against_key in novelty_against:
            against_text = sections.get(against_key, "")
            if not against_text.strip():
                continue
            a_bigrams = _bigrams(against_text)
            if not a_bigrams:
                continue

            intersection = s_bigrams & a_bigrams
            union = s_bigrams | a_bigrams
            jaccard = len(intersection) / len(union)

            if jaccard > NOVELTY_VIOLATION_THRESHOLD:
                detections.append(
                    FailureModeDetection(
                        mode=FailureMode.FM10_NOVELTY_VIOLATION,
                        severity="warning",
                        section_key=key,
                        description=f"Section '{key}' has {jaccard:.2f} bigram Jaccard overlap with '{against_key}' (threshold {NOVELTY_VIOLATION_THRESHOLD})",
                    )
                )
                break  # One detection per section is enough

    return detections


def detect_paragraph_missing_citation(
    section_paragraphs: dict[str, list[SectionParagraphDict]],
    claim_plans: dict[str, list[PlannedClaimDict]],
) -> list[FailureModeDetection]:
    """FM13: Detect paragraphs missing citations when claim has must_cite=True."""
    detections: list[FailureModeDetection] = []

    for key, paras in section_paragraphs.items():
        plans = claim_plans.get(key, [])
        plan_by_id = {p.get("claim_id", ""): p for p in plans}

        for para in paras:
            claim_id = para.get("claim_id", "")
            plan = plan_by_id.get(claim_id, {})
            if not plan.get("must_cite", False):
                continue
            citations = para.get("citations", [])
            if not citations:
                detections.append(
                    FailureModeDetection(
                        mode=FailureMode.FM13_PARAGRAPH_MISSING_CITATION,
                        severity="warning",
                        section_key=key,
                        description=f"Paragraph '{claim_id}' has must_cite=True but no citations",
                        suggested_fix=f"Include citation reference for claim '{claim_id}'.",
                    )
                )

    return detections


def should_revise(state: ReportGenerationState) -> str:
    """Conditional edge: send the writer back only while the critic has something left to send."""
    critique = state.get("critique")
    revision_count = state.get("revision_count", 0)

    if critique is None:
        return "accept"
    if revision_count >= MAX_REVISIONS:
        logger.info("Max revisions reached, accepting", revision_count=revision_count)
        return "accept"
    return "revise" if critique.get("verdict") == "revise" else "accept"


def _claim_set(paragraphs: list[SectionParagraphDict]) -> list[str]:
    """Claims a section body is built from: its accepted paragraphs and the claims those integrate."""
    written = [p for p in paragraphs if p.get("status") == "accepted" and p.get("body", "").strip()]
    return [*(p.get("claim_id", "") for p in written), *(cid for p in written for cid in p.get("source_claim_ids", []))]


def _writing_order(outline: list[dict]) -> list[str]:
    """Section keys in the order the writer produces them: the executive summary last."""
    body = [s.get("key", "") for s in outline if s.get("section_role") != "executive_summary"]
    return body + [s.get("key", "") for s in outline if s.get("section_role") == "executive_summary"]


@dataclass
class _PassView:
    """What one critic pass reads from the state."""

    outline: list[dict]
    roles: dict[str, str]
    order: list[str]
    sections: dict[str, str]
    section_citations: dict[str, list[SectionCitationDict]]
    section_paragraphs: dict[str, list[SectionParagraphDict]]
    claim_plans: dict[str, list[PlannedClaimDict]]
    source_map: SourceMap | None
    revision_count: int
    topic: str

    @classmethod
    def from_state(cls, state: ReportGenerationState) -> _PassView:
        outline = state.get("outline", [])
        source_map_data = state.get("source_map")
        brief = state.get("brief") or state.get("scope") or {}
        return cls(
            outline=outline,
            roles={s.get("key", ""): s.get("section_role", "general") for s in outline},
            order=_writing_order(outline),
            sections=dict(state.get("sections", {})),
            section_citations=dict(state.get("section_citations", {})),
            section_paragraphs=dict(state.get("section_paragraphs", {})),
            claim_plans=state.get("claim_plans", {}),
            source_map=SourceMap.from_dict(source_map_data) if source_map_data else None,
            revision_count=state.get("revision_count", 0),
            topic=brief.get("topic", ""),
        )

    @property
    def can_revise(self) -> bool:
        return self.revision_count < MAX_REVISIONS

    def live_paragraphs(self) -> list[ParagraphInput]:
        return [
            ParagraphInput(section=key, claim_id=p.get("claim_id", ""), body=p["body"])
            for key in self.order
            for p in self.section_paragraphs.get(key, [])
            if p.get("status") == "accepted" and p.get("body", "").strip()
        ]

    def writer_rejected(self) -> dict[str, list[SectionParagraphDict]]:
        rejected: dict[str, list[SectionParagraphDict]] = {}
        for key in self.order:
            rejected_here = [p for p in self.section_paragraphs.get(key, []) if p.get("status") == "rejected"]
            if rejected_here:
                rejected[key] = rejected_here
        return rejected


@dataclass
class _Outcome:
    """What the pass writes back: the state update, the critique record and the warnings it carries."""

    result: dict
    critique: dict
    warnings: list[dict]


class CriticNode:
    def __init__(self, llm: LLMProviderPort, *, settings: Settings | None = None) -> None:
        self._llm = llm
        self._settings = settings or Settings()

    def _minimum_lengths(self, view: _PassView, sections: dict[str, str]) -> dict[str, int]:
        """Shortest acceptable body per section, from the lower length targets of the claims actually written."""
        cfg = self._settings
        minimums: dict[str, int] = {}
        for key in sections:
            role = view.roles.get(key, "general")
            if role not in ("analysis", "conclusion"):
                minimums[key] = _FIXED_MIN_SECTION_LENGTH_BY_ROLE.get(
                    role, _FIXED_MIN_SECTION_LENGTH_BY_ROLE["general"]
                )
                continue
            plans = {c.get("claim_id", ""): c for c in view.claim_plans.get(key, [])}
            total = 0
            for para in view.section_paragraphs.get(key, []):
                if para.get("status") != "accepted" or not para.get("body"):
                    continue
                plan = plans.get(para.get("claim_id", ""), {})
                if role == "analysis":
                    units, per_unit = len(plan.get("supporting_quotes", [])), cfg.analysis_chars_per_quote_min
                else:
                    units, per_unit = len(plan.get("source_claim_ids", [])), cfg.conclusion_chars_per_source_claim_min
                total += max(1, min(units, cfg.claim_max_quotes)) * per_unit
            minimums[key] = int(total * cfg.section_min_length_ratio)
        return minimums

    def _detect(
        self,
        view: _PassView,
        sections: dict[str, str],
        citations: dict[str, list[SectionCitationDict]],
        paragraphs: dict[str, list[SectionParagraphDict]],
        extracted_facts: list[dict],
    ) -> list[FailureModeDetection]:
        """Informational detectors over the given bodies; recorded, never sent back."""
        outline = view.outline
        return [
            *detect_empty_body(sections, outline),
            *detect_zero_claims(view.claim_plans, outline, extracted_facts),
            *detect_es_numeric_absence(view.claim_plans, outline),
            *detect_incomplete_sections(sections, outline, self._minimum_lengths(view, sections)),
            *detect_conclusion_analysis_duplication(
                sections, outline, section_paragraphs=paragraphs, source_map=view.source_map
            ),
            *detect_insufficient_citations(outline, citations),
            *detect_novelty_violation(sections, outline),
            *detect_paragraph_missing_citation(paragraphs, view.claim_plans),
        ]

    async def _run_llm_critic(self, topic: str, sections: dict[str, str]) -> dict:
        """Ask the LLM critic about the final body; its answer is recorded, never routed."""
        sections_text = "\n\n".join(
            f"## {neutralize_evidence_line(str(k))}\n{escape_xml_delimiters(str(v))}" for k, v in sections.items()
        )
        prompt = CRITIC_PROMPT.format(topic=neutralize_evidence_line(str(topic)), sections=sections_text)
        try:
            response = await self._llm.generate(prompt, num_predict=512, temperature=0, mode=LLMMode.STRUCTURED)
        except Exception as exc:
            logger.exception("LLM critic call failed; its verdict is record-only so the run continues")
            return {"status": "error", "error": type(exc).__name__, "verdict": None, "reasoning": "", "feedback": {}}
        try:
            parsed = normalize_critic_output(parse_xmlish_block(response.text, "critic"))
        except (XmlParseError, ET.ParseError) as exc:
            logger.warning("Critic output parse failed", error=str(exc), exc_info=True)
            return {"status": "parse_failed", "verdict": None, "reasoning": "", "feedback": {}}
        return {
            "status": "ran",
            "verdict": parsed.get("verdict"),
            "reasoning": parsed.get("reasoning", ""),
            "feedback": parsed.get("feedback", {}),
        }

    @staticmethod
    def _claim_feedbacks(
        assessment: Assessment, writer_rejected: dict[str, list[SectionParagraphDict]]
    ) -> dict[str, list[dict]]:
        feedbacks: dict[str, list[dict]] = {}
        for key, paragraphs in writer_rejected.items():
            feedbacks[key] = [
                {
                    "claim_id": p.get("claim_id", ""),
                    "action": "regenerate",
                    "reason": retry_instruction(p.get("revision_feedback", "")),
                }
                for p in paragraphs
            ]
        for rewrite in assessment.rewrites.values():
            feedbacks.setdefault(rewrite.section, []).append(
                {"claim_id": rewrite.claim_id, "action": "regenerate", "reason": rewrite.feedback}
            )
        return feedbacks

    @staticmethod
    def _split_retried(
        writer_rejected: dict[str, list[SectionParagraphDict]], retried: dict[str, list[str]]
    ) -> tuple[dict[str, list[SectionParagraphDict]], dict[str, list[SectionParagraphDict]]]:
        """Rejected paragraphs still owed their one retry, and those already retried (final for this run)."""
        retryable: dict[str, list[SectionParagraphDict]] = {}
        exhausted: dict[str, list[SectionParagraphDict]] = {}
        for key, paragraphs in writer_rejected.items():
            for p in paragraphs:
                spent = p.get("claim_id", "") in retried.get(key, [])
                (exhausted if spent else retryable).setdefault(key, []).append(p)
        return retryable, exhausted

    @staticmethod
    def _rejected_warnings(rejected: dict[str, list[SectionParagraphDict]]) -> list[dict]:
        return [
            {"section": key, "claim_id": p.get("claim_id", ""), "code": "rejected_paragraph"}
            for key, paragraphs in rejected.items()
            for p in paragraphs
        ]

    @staticmethod
    def _update_best(
        view: _PassView,
        best: BestSections,
        findings: dict[str, int],
        writer_rejected: dict[str, list[SectionParagraphDict]],
    ) -> BestSections:
        for key in view.order:
            blocking = findings.get(key, 0) + len(writer_rejected.get(key, []))
            best = best.update(
                key,
                view.sections.get(key, ""),
                blocking,
                view.section_citations.get(key, []),
                _claim_set(view.section_paragraphs.get(key, [])),
            )
        return best

    async def __call__(self, state: ReportGenerationState) -> dict:
        view = _PassView.from_state(state)
        rewritten = {k: list(v) for k, v in state.get("rewritten_claim_ids", {}).items()}
        dropped = {k: list(v) for k, v in state.get("dropped_claim_ids", {}).items()}
        retried = {k: list(v) for k, v in state.get("retried_claim_ids", {}).items()}
        assessment = assess_paragraphs(
            view.live_paragraphs(),
            roles=view.roles,
            rewritten=frozenset((section, cid) for section, cids in rewritten.items() for cid in cids),
            can_rewrite=view.can_revise,
        )
        writer_rejected = view.writer_rejected()
        retryable, exhausted = self._split_retried(writer_rejected, retried)
        pending = bool(assessment.drops or assessment.rewrites or retryable)
        send_back = pending and view.can_revise
        claim_feedbacks = self._claim_feedbacks(assessment, retryable) if send_back else {}
        warnings = [{"section": w.section, "claim_id": w.claim_id, "code": w.code} for w in assessment.warnings]
        warnings += self._rejected_warnings(exhausted)
        if pending and not view.can_revise:
            warnings += [
                {"section": d.section, "claim_id": d.claim_id, "code": "duplicate_sentence"} for d in assessment.drops
            ]
            warnings += self._rejected_warnings(retryable)

        best = self._update_best(view, BestSections.from_state(state), assessment.findings_by_section, writer_rejected)
        extracted_facts = state.get("extracted_facts", [])
        result: dict = {
            "critic_revision_no": view.revision_count,
            "claim_feedbacks": claim_feedbacks,
            "critic_warnings": warnings,
            "rewritten_claim_ids": rewritten,
            "dropped_claim_ids": dropped,
            "retried_claim_ids": retried,
            "quality_gate_failure": None,
            **best.to_state(),
        }
        critique: dict = {
            "reasoning": "",
            "revise_sections": [],
            "feedback": {},
            "claim_feedbacks": claim_feedbacks,
            "remediation": {
                "dropped": [{"section": d.section, "claim_id": d.claim_id} for d in assessment.drops],
                "rewritten": [{"section": r.section, "claim_id": r.claim_id} for r in assessment.rewrites.values()],
                "warnings": warnings,
            },
        }

        if send_back:
            for drop in assessment.drops:
                dropped.setdefault(drop.section, []).append(drop.claim_id)
            for rewrite in assessment.rewrites.values():
                rewritten.setdefault(rewrite.section, []).append(rewrite.claim_id)
            for key, paragraphs in retryable.items():
                retried.setdefault(key, []).extend(p.get("claim_id", "") for p in paragraphs)
            failure_modes = self._detect(
                view, view.sections, view.section_citations, view.section_paragraphs, extracted_facts
            )
            critique.update(
                verdict="revise",
                reasoning="Deterministic remediation is pending; the LLM critic runs on the final body",
                revise_sections=sorted({d.section for d in assessment.drops} | set(claim_feedbacks)),
                feedback={k: "; ".join(fb["reason"] for fb in v) for k, v in claim_feedbacks.items()},
                llm_critic={"status": "skipped_pending_remediation", "verdict": None, "reasoning": "", "feedback": {}},
            )
        else:
            failure_modes = await self._conclude(view, best, extracted_facts, _Outcome(result, critique, warnings))

        critique["failure_modes"] = result["failure_modes"] = [
            {"mode": d.mode.value, "section": d.section_key, "description": d.description} for d in failure_modes
        ]
        result["critique"] = critique
        logger.info("Critic completed", verdict=critique["verdict"], detections=len(failure_modes))
        return result

    async def _conclude(
        self,
        view: _PassView,
        best: BestSections,
        extracted_facts: list[dict],
        outcome: _Outcome,
    ) -> list[FailureModeDetection]:
        """Terminal pass: gate and diagnose the bodies that will be persisted, then record the LLM critic."""
        final_sections, final_citations = select_final_sections(
            view.sections, view.section_citations, best.sections, best.citations
        )
        same_as_latest = {
            k: v for k, v in view.section_paragraphs.items() if final_sections.get(k) == view.sections.get(k)
        }
        not_computed = sorted(set(view.section_paragraphs) - set(same_as_latest))
        failure_modes = self._detect(view, final_sections, final_citations, same_as_latest, extracted_facts)
        gate = evaluate_quality_gate(
            {key: final_sections.get(key, "") for key in view.roles},
            {key: visible_citation_count(final_sections.get(key, "")) for key in view.roles},
            view.roles,
        )
        critique, result = outcome.critique, outcome.result
        critique["verdict"] = "accept"
        if not_computed:
            critique["paragraph_checks_not_computed"] = not_computed
        if gate:
            reason = "; ".join(f"{f.section}: {f.code.replace('_', ' ')}" for f in gate)
            result["quality_gate_failure"] = f"Quality gate failed — {reason}"
            critique["quality_gate"] = [{"section": f.section, "code": f.code} for f in gate]
            critique["llm_critic"] = {"status": "skipped_gate_failed", "verdict": None, "reasoning": "", "feedback": {}}
            critique["reasoning"] = "Content gate refused to persist a version"
            logger.error("Critic content gate failed", failures=critique["quality_gate"])
            return failure_modes
        critique["llm_critic"] = await self._run_llm_critic(view.topic, final_sections)
        critique["reasoning"] = critique["llm_critic"]["reasoning"]
        if unresolved := [w for w in outcome.warnings if w["code"] != "suspect_phrase"]:
            critique["forced_accept"] = True
            logger.warning(
                "Critic accepting with findings left in the report",
                revision_count=view.revision_count,
                max_revisions=MAX_REVISIONS,
                findings=len(unresolved),
            )
        return failure_modes
