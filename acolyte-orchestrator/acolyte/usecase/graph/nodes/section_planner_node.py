"""Section planner node — creates ClaimPlan per section from extracted facts.

Sits between extractor and writer. Each section gets a structured claim plan
that the writer must follow, ensuring fact-first generation.
"""

from __future__ import annotations

from typing import TYPE_CHECKING

import structlog

from acolyte.config.settings import Settings
from acolyte.domain.claim import ClaimPlannerOutput
from acolyte.domain.claim_assignment import assign_claim_evidence
from acolyte.domain.claim_fidelity import claim_or_quotes
from acolyte.domain.claim_synthesis import derive_source_claim_ids, group_analysis_claims, select_summary_claims
from acolyte.domain.prompt_safety import escape_xml_delimiters, neutralize_evidence_line
from acolyte.domain.report_subject import derive_subject
from acolyte.port.llm_provider import LLMMode
from acolyte.usecase.graph.xml_parse import (
    confidence_to_score,
    generate_xml_validated,
    normalize_section_plan_output,
)

if TYPE_CHECKING:
    from acolyte.port.llm_provider import LLMProviderPort
    from acolyte.usecase.graph.state import ReportGenerationState

logger = structlog.get_logger(__name__)

SECTION_PLANNER_PROMPT = """You are a claim planner for report section "{title}".
Topic: {topic}

Available facts from evidence:
{facts_block}

Plan up to {max_claims} claims for this section. Each claim is an evidence bundle: group the facts that
make the same point into one claim, and cite every source that supports it.
- Prefer points supported by more than one source over points supported by a single source.
- Use each fact in exactly one claim: do not use the same quote (fact) in more than one claim.
  The same article may support different claims with different facts.
- Give a claim up to {max_quotes} supporting quotes, each copied verbatim from the facts above.
- Keep every name, place, number and date of those quotes in the claim text, and add none that they lack.
{contract_instructions}
Wrap your response in <section_plan> tags:
<section_plan>
  <reasoning>your claim planning strategy</reasoning>
  <claim>
    <text>one point stated across its sources, grounded in evidence</text>
    <claim_type>factual</claim_type>
    <evidence_id>src_1</evidence_id>
    <evidence_id>src_2</evidence_id>
    <supporting_quote>verbatim quote from src_1</supporting_quote>
    <supporting_quote>verbatim quote from src_2</supporting_quote>
    <numeric_fact>42%</numeric_fact>
    <must_cite>true</must_cite>
  </claim>
  <claim>
    <text>a different point supported by other facts</text>
    <claim_type>factual</claim_type>
    <evidence_id>src_3</evidence_id>
    <supporting_quote>verbatim quote from src_3</supporting_quote>
    <must_cite>true</must_cite>
  </claim>
</section_plan>

Output ONLY the <section_plan> block."""

CONCLUSION_PLANNER_PROMPT = """You are a synthesis planner for the conclusion section "{title}".

<data>
{subject_block}<analysis_findings>
{claims_block}
</analysis_findings>
</data>

Steps:
1. Review all analysis findings above; each has an id in square brackets
2. Create 3-5 synthesis points that each integrate 2 or more findings, using every finding at most once
3. Do NOT restate any single finding — combine and synthesize
4. Focus on implications, outlook, and open questions across the findings; add a recommendation only when the findings state one
5. Set claim_type to "synthesis" for every point and name the integrated findings with <source_claim>

Wrap your response in <section_plan> tags:
<section_plan>
  <reasoning>your synthesis strategy</reasoning>
  <claim>
    <text>synthesized conclusion point</text>
    <claim_type>synthesis</claim_type>
    <source_claim>analysis-1</source_claim>
    <source_claim>analysis-2</source_claim>
    <must_cite>true</must_cite>
  </claim>
</section_plan>

Output ONLY the <section_plan> block."""


def _build_contract_instructions(section: dict) -> str:
    """Build contract-driven instruction lines for section planner prompt."""
    lines: list[str] = []

    novelty_against = section.get("novelty_against", [])
    if novelty_against:
        keys_str = ", ".join(novelty_against)
        lines.append(f"- Do NOT repeat claims from sections: {keys_str}")

    must_include = section.get("must_include_data_types", [])
    if must_include:
        types_str = ", ".join(must_include)
        lines.append(f"- Include claims covering these data types: {types_str}")

    if section.get("synthesis_only"):
        lines.append("- claim_type MUST be synthesis for every claim")

    return "\n".join(lines)


def _format_facts_block(facts: list[dict]) -> str:
    """Format filtered facts into a readable block for the planner prompt."""
    if not facts:
        return "No facts available."
    lines = []
    for i, fact in enumerate(facts, 1):
        line = f"{i}. [{fact.get('data_type', 'quote')}] {escape_xml_delimiters(str(fact.get('claim', '')))}"
        quote = fact.get("quote", fact.get("verbatim_quote", ""))
        if quote:
            line += f'\n   Quote: "{escape_xml_delimiters(str(quote))}"'
        line += f"\n   Source: {fact.get('source_id', '')}"
        conf = fact.get("confidence", 0)
        line += f"\n   Confidence: {conf}"
        lines.append(line)
    return "\n".join(lines)


def _filter_facts_for_section(
    all_facts: list[dict],
    section_evidence_ids: set[str],
) -> list[dict]:
    """Keep only facts whose source_id is in the section's curated evidence."""
    return [f for f in all_facts if f.get("source_id") in section_evidence_ids]


def _format_analysis_claims(claims: list[dict]) -> str:
    """Format analysis claims as input for the conclusion planner."""
    if not claims:
        return "No analysis claims available."
    lines = []
    for i, claim in enumerate(claims, 1):
        claim_ref = f"[{claim['claim_id']}] " if claim.get("claim_id") else ""
        text = str(claim.get("claim", ""))
        line = f"{i}. {claim_ref}[{claim.get('claim_type', 'factual')}] {escape_xml_delimiters(text)}"
        for q in claim.get("supporting_quotes", []):
            if str(q) not in text:
                line += f'\n   Quote: "{escape_xml_delimiters(str(q))}"'
        eids = claim.get("evidence_ids", [])
        if eids:
            line += f"\n   Evidence: {', '.join(eids)}"
        lines.append(line)
    return "\n".join(lines)


def _collect_analysis_claims(
    claim_plans: dict[str, list[dict]],
    outline: list[dict],
) -> list[dict]:
    """Collect all claims from sections with section_role='analysis'."""
    analysis_keys = {s.get("key", "") for s in outline if s.get("section_role") == "analysis"}
    claims: list[dict] = []
    for key in analysis_keys:
        claims.extend(claim_plans.get(key, []))
    return claims


def _rank_facts_for_synthesis(facts: list[dict]) -> list[dict]:
    """Rank facts by: numeric_facts presence → source diversity → confidence."""
    seen_sources: set[str] = set()
    scored: list[tuple[float, dict]] = []

    for fact in facts:
        score = 0.0
        # Prefer facts with numeric data
        if fact.get("numeric_facts") or fact.get("data_type") == "statistic":
            score += 10.0
        # Prefer diverse sources
        src = fact.get("source_id", "")
        if src and src not in seen_sources:
            score += 5.0
            seen_sources.add(src)
        # Confidence: band string → numeric score
        conf = fact.get("confidence", "medium")
        score += confidence_to_score(conf) if isinstance(conf, str) else float(conf)
        scored.append((score, fact))

    scored.sort(key=lambda x: x[0], reverse=True)
    return [f for _, f in scored]


def _fact_to_synthesis_claim(fact: dict, *, claim_id: str = "") -> dict:
    """Convert an extracted fact into a synthesis claim dict."""
    quote = fact.get("quote", fact.get("verbatim_quote", ""))
    quotes = [quote] if quote else []
    return {
        "claim_id": claim_id,
        "claim": claim_or_quotes(fact.get("claim", quote), quotes),
        "claim_type": "synthesis",
        "evidence_ids": [fact["source_id"]] if fact.get("source_id") else [],
        "supporting_quotes": quotes,
        "numeric_facts": fact.get("numeric_facts", []),
        "novelty_against": [],
        "must_cite": True,
    }


def _deterministic_analysis_claims(extracted_facts: list[dict], *, max_claims: int = 7) -> list[dict]:
    """Deterministic fallback for the analysis section: one factual claim per fact.

    A malformed ``section_plan`` XML from Gemma 4 would otherwise leave the
    analysis body empty. Facts are ranked (numeric first, then source
    diversity, then confidence) and taken round-robin across sources up to
    ``max_claims``, so no fact backs two claims. Returns an empty list when there
    are no facts — invention is not our job.
    """
    by_source: dict[str, list[dict]] = {}
    for fact in _rank_facts_for_synthesis(extracted_facts):
        by_source.setdefault(str(fact.get("source_id", "")), []).append(fact)
    queues = list(by_source.values())

    picked: list[dict] = []
    while len(picked) < max_claims and any(queues):
        for queue in queues:
            if queue and len(picked) < max_claims:
                picked.append(queue.pop(0))

    result: list[dict] = []
    for i, fact in enumerate(picked, 1):
        claim = _fact_to_synthesis_claim(fact, claim_id=f"analysis-fallback-{i}")
        claim["claim_type"] = "factual"
        claim["quote_source_ids"] = [str(fact.get("source_id", ""))] * len(claim["supporting_quotes"])
        result.append(claim)
    return result


def _deterministic_conclusion_claims(
    analysis_claims: list[dict],
    extracted_facts: list[dict],
    *,
    max_claims: int = 5,
    topic: str = "",
) -> list[dict]:
    """Deterministic fallback for conclusion: synthesis from analysis claims or facts.

    Priority: analysis_claims → extracted_facts; empty when neither exists.
    Ranking: numeric_facts → source diversity → confidence.
    """
    if analysis_claims:
        return group_analysis_claims(analysis_claims, section_key="conclusion", max_claims=max_claims)

    if extracted_facts:
        ranked = _rank_facts_for_synthesis(extracted_facts)
        return [
            _fact_to_synthesis_claim(f, claim_id=f"conclusion-synth-{i + 1}") for i, f in enumerate(ranked[:max_claims])
        ]

    return []


def _deterministic_es_claims(
    all_claims: dict[str, list[dict]],
    extracted_facts: list[dict],
    *,
    max_claims: int = 3,
    topic: str = "",
) -> list[dict]:
    """Executive-summary claim plan: top claims from all sections, or facts.

    The writer rebuilds the summary input from accepted claims; this plan only
    guarantees the section never has zero claims while evidence exists.
    Ranking: numeric_facts → source diversity.
    """
    flat = select_summary_claims([claims for claims in all_claims.values() if claims], limit=max_claims)
    if flat:
        return [{**c, "claim_type": "synthesis", "must_cite": True} for c in flat]

    if extracted_facts:
        ranked = _rank_facts_for_synthesis(extracted_facts)
        return [_fact_to_synthesis_claim(f, claim_id=f"es-synth-{i + 1}") for i, f in enumerate(ranked[:max_claims])]

    return []


class SectionPlannerNode:
    def __init__(self, llm: LLMProviderPort, *, settings: Settings | None = None) -> None:
        self._llm = llm
        self._settings = settings or Settings()

    async def __call__(self, state: ReportGenerationState) -> dict:  # noqa: PLR0912, PLR0915 — LangGraph node orchestration, splitting would obscure the single control-flow narrative
        outline = state.get("outline", [])
        curated_by_section = state.get("curated_by_section", {})
        extracted_facts = state.get("extracted_facts", [])
        brief = state.get("brief") or state.get("scope") or {}
        topic = brief.get("topic", "")
        subject = derive_subject(topic, max_chars=self._settings.subject_max_chars)

        claim_plans: dict[str, list[dict]] = {}
        planned_synthesis: dict[str, list[dict]] = {}

        # Process ES last so it can use accepted claims from all other sections
        non_es = [s for s in outline if s.get("section_role") != "executive_summary"]
        es_sections = [s for s in outline if s.get("section_role") == "executive_summary"]

        for section in non_es + es_sections:
            key = section.get("key", "")
            title = section.get("title", key)
            section_role = section.get("section_role", "general")
            safe_title = neutralize_evidence_line(str(title))
            safe_topic = neutralize_evidence_line(str(topic))
            analysis_claims: list[dict] = []
            section_facts: list[dict] = []

            if section_role == "executive_summary":
                es_claims = _deterministic_es_claims(
                    claim_plans,
                    extracted_facts,
                    max_claims=self._settings.es_max_input_claims,
                    topic=subject,
                )
                logger.info("ES claim plan built deterministically", claim_count=len(es_claims))
                claim_plans[key] = es_claims
                continue
            if section_role == "conclusion":
                # Conclusion uses analysis claims as input, not raw facts
                analysis_claims = _collect_analysis_claims(claim_plans, outline)
                if not analysis_claims:
                    # Deterministic fallback: use extracted_facts
                    fallback_claims = _deterministic_conclusion_claims([], extracted_facts, topic=subject)
                    if fallback_claims:
                        logger.info("Conclusion using deterministic fallback", claim_count=len(fallback_claims))
                        claim_plans[key] = fallback_claims
                        planned_synthesis[key] = fallback_claims
                    else:
                        logger.warning("No analysis claims or facts for conclusion", section_key=key)
                        claim_plans[key] = []
                    continue

                claims_block = _format_analysis_claims(analysis_claims)
                prompt = CONCLUSION_PLANNER_PROMPT.format(
                    title=safe_title,
                    subject_block=f"<subject>{neutralize_evidence_line(subject)}</subject>\n" if subject else "",
                    claims_block=claims_block,
                )
            else:
                # Standard path: use extracted facts filtered by section evidence
                section_evidence = curated_by_section.get(key, [])
                evidence_ids = {item.get("id", "") for item in section_evidence}
                section_facts = _filter_facts_for_section(extracted_facts, evidence_ids)

                if not section_facts:
                    logger.warning("No facts for section, using empty claim plan", section_key=key)
                    claim_plans[key] = []
                    continue

                max_claims = section.get("max_claims", 7)
                contract_instructions = _build_contract_instructions(section)

                facts_block = _format_facts_block(section_facts)
                prompt = SECTION_PLANNER_PROMPT.format(
                    title=safe_title,
                    topic=safe_topic,
                    facts_block=facts_block,
                    max_claims=max_claims,
                    max_quotes=self._settings.claim_max_quotes,
                    contract_instructions=contract_instructions,
                )

            fallback = ClaimPlannerOutput(reasoning="fallback", claims=[])
            # num_predict must fit max_claims=7 × Japanese supporting_quote
            # runs; 2048 was truncating Gemma 4's output mid-XML and causing
            # ``not well-formed`` errors in the repair layer. 4096 gives
            # headroom without impacting normal completions.
            result = await generate_xml_validated(
                self._llm,
                prompt,
                ClaimPlannerOutput,
                root_tag="section_plan",
                normalizer=normalize_section_plan_output,
                temperature=0,
                num_predict=4096,
                fallback=fallback,
                mode=LLMMode.STRUCTURED,
            )

            claim_dicts = [c.model_dump() for c in result.claims]
            if section_role == "conclusion":
                for cd in claim_dicts:
                    cd["source_claim_ids"] = derive_source_claim_ids(cd, analysis_claims)
            else:
                planned_texts = {cd["claim"] for cd in claim_dicts}
                claim_dicts = assign_claim_evidence(
                    claim_dicts,
                    section_facts,
                    max_quotes=self._settings.claim_max_quotes,
                    min_overlap=self._settings.claim_fact_min_overlap,
                )
                logger.info(
                    "section_claims_restored",
                    section_key=key,
                    claims=len(claim_dicts),
                    restored=sum(cd["claim"] not in planned_texts for cd in claim_dicts),
                )
            for i, cd in enumerate(claim_dicts, 1):
                cd["claim_id"] = f"{key}-{i}"

            # Post-LLM fallback: every role that survived the LLM call with
            # zero claims goes to its deterministic builder so the Writer
            # never hits an empty ``claim_plans[key]`` when facts existed.
            if not claim_dicts:
                if section_role == "conclusion":
                    analysis_claims = _collect_analysis_claims(claim_plans, outline)
                    claim_dicts = _deterministic_conclusion_claims(analysis_claims, extracted_facts, topic=subject)
                else:
                    section_evidence_for_fallback = curated_by_section.get(key, [])
                    fallback_evidence_ids = {item.get("id", "") for item in section_evidence_for_fallback}
                    fallback_facts = _filter_facts_for_section(extracted_facts, fallback_evidence_ids)
                    max_claims = section.get("max_claims", 7)
                    claim_dicts = _deterministic_analysis_claims(fallback_facts, max_claims=max_claims)
                if claim_dicts:
                    logger.info("Post-LLM deterministic fallback", section_key=key, claim_count=len(claim_dicts))

            claim_plans[key] = claim_dicts
            if section_role == "conclusion":
                planned_synthesis[key] = claim_dicts

        logger.info(
            "Section planner completed",
            sections_planned=len(claim_plans),
            total_claims=sum(len(v) for v in claim_plans.values()),
        )
        return {"claim_plans": claim_plans, "planned_synthesis_claims": planned_synthesis}
