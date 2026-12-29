"""Writer node — generates section bodies from claim plans.

Paragraph-level micro-generation: each claim produces exactly 1 paragraph via
a single LLM call. Accepted paragraphs are immutable; only rejected ones and
those the critic sent back are regenerated. Claims the critic dropped are not
written at all. The conclusion integrates accepted analysis claims, and the
executive summary is written last from the accepted claims in one call.
"""

from __future__ import annotations

import re
from dataclasses import dataclass, field
from typing import TYPE_CHECKING, cast

import structlog

from acolyte.port.llm_provider import LLMMode

if TYPE_CHECKING:
    from acolyte.port.llm_provider import LLMProviderPort
    from acolyte.usecase.graph.state import (
        PlannedClaimDict,
        ReportGenerationState,
        SectionCitationDict,
        SectionParagraphDict,
    )

from acolyte.config.settings import Settings
from acolyte.domain.citation_format import (
    MISSING_CITATION_MARKER,
    validate_citation_format,
    validate_citation_grounding,
)
from acolyte.domain.claim_synthesis import build_synthesis_claims, select_summary_claims, summary_claim
from acolyte.domain.executive_summary import ExecutiveSummaryRenderer
from acolyte.domain.original_annotation import normalize_original_annotations
from acolyte.domain.prompt_safety import (
    count_prompt_scaffolding,
    escape_xml_delimiters,
    neutralize_evidence_line,
    neutralize_evidence_text,
)
from acolyte.domain.report_quality import find_self_reference_markers
from acolyte.domain.report_subject import derive_subject
from acolyte.domain.retry_feedback import EMPTY_RESPONSE, FORMAT_VIOLATION, SELF_REFERENCE
from acolyte.domain.source_map import SourceMap

logger = structlog.get_logger(__name__)

# Max chars of a supporting_quote used to search for its position in the
# rendered body when computing citation offsets.
_QUOTE_SEARCH_FRAGMENT_MAX_CHARS = 50

# Shared citation rule snippet (forbids inline titles / URLs).
_CITATION_RULE = (
    "- 出典は必ず [S1], [S2] の形式のみで本文中に記す。記事タイトル・URL・サイト名・タグを本文中に書いてはならない"
)

# The executive summary carries no markers by design; every other body paragraph whose evidence has a short id
# must show one.
_MARKER_REQUIRED_ROLES = frozenset({"analysis", "conclusion"})

# Used in place of _CITATION_RULE when a claim carries no evidence_ids.
# Telling the model to cite [Sn] for an unsupported claim invites fabricated
# markers (see domain.citation_format.validate_citation_grounding).
_NO_CITATION_RULE = "- この分析ポイントには紐づく出典がない。[Sn] などの出典マーカーを本文中に一切使わないこと"

# Cross-lingual gloss rule: surface foreign-language originals with a Japanese summary.
# Described in prose so the model has no placeholder to copy into the body.
_CROSS_LINGUAL_RULE = (
    "- lang が ja 以外の quote を使う場合は、本文中で原文の主旨を日本語で要約し、"
    "その直後に全角括弧で「原文: 」に続けて原文の冒頭部分を半角ダブルクォートで囲んで書き、"
    "閉じ括弧の後に [Sn] を付す。原文の部分は{original_quote_max_chars}字以内とする"
)

# Markup shapes the prompts emit; a body containing one has copied the prompt.
_PROMPT_MARKUP_RE = re.compile(
    r'<quote(?: source="S\d+")?(?: lang="[a-z-]+")?>'
    r"|</?(?:claim|quote|subject|source_claims|prior_claims|accepted_claims|supporting_quotes"
    r"|evidence_ids|target_length|delta_feedback)>"
    r'|source="S\d+"|published="\d'
    r"|以下の分析ポイント|分析ポイント\d+件|分析ポイント(?:に基づ|について|を踏まえ|に従|は以下)|\bsupporting_quotes\b"
)
# Instruction wording of the 原文 rule, rejected only inside an annotation.
_ANNOTATION_RE = re.compile(r"[（(]原文[:：][^）)]*[）)]")
_ANNOTATION_LEAK_RE = re.compile(r"冒頭\d+字以内|原文の冒頭部分|原文の主旨を日本語で要約")

# Paragraph-level prompts (one paragraph per claim).
PARAGRAPH_WRITER_PROMPT = """あなたはプロのレポートライターです。以下の分析ポイント1件について、日本語で1段落を執筆してください。

{subject_block}<section>{section_title}</section>
<claim>{claim}</claim>
<supporting_quotes>
{supporting_quotes}
</supporting_quotes>
<evidence_ids>{evidence_ids}</evidence_ids>
{prior_claims_block}{delta_feedback_block}
ルール:
- 1段落のみ出力すること
- である調（常体）で書くこと
- 1文目は claim の具体的な事実（固有名詞・数値・日付）から始めること。前の段落がある場合は、2文目以降でその内容との関係を述べること
- 引用が複数ある場合は、共通点・相違点・時系列のいずれかで関係づけて述べること
{citation_rule}
{cross_lingual_rule}
- 引用の「今日」「今週」「this week」などの相対的な日付は、quote の published（記事の公開日）を基準に実際の日付へ直すこと。直せない場合は書かないこと
- 新事実を追加しないこと
- numeric_facts がある場合は必ず本文に含めること
<target_length>{target_length}</target_length>"""

CONCLUSION_PARAGRAPH_PROMPT = """あなたはプロのレポートライターです。以下の複数の知見を統合し、結論を日本語で1段落執筆してください。

{subject_block}<section>{section_title}</section>
{claim_block}<source_claims>
{source_claims}
</source_claims>
{delta_feedback_block}
ルール:
- 1段落のみ出力すること
- である調（常体）で書くこと
- 複数の知見から言える含意・見通し・未解決点を述べること
- claim がある場合は、その論点に沿って知見を統合すること
- 知見の文を再掲せず、知見同士の関係（因果・対比・共通点）から書き出すこと
- 提言は、知見が根拠とともに述べている場合に限って書くこと
- 「今日」「今週」「現在」などの相対的な日付は書かないこと
- 新事実を追加しないこと
{citation_rule}
<target_length>{target_length}</target_length>"""

ES_PROMPT = """あなたはプロのレポートライターです。以下の確認済みの知見から、レポート全体の要旨を日本語で{max_sentences}文以内にまとめてください。

{subject_block}<accepted_claims>
{accepted_claims}
</accepted_claims>
{delta_feedback_block}
ルール:
- 1段落のみ、{max_sentences}文以内で出力すること
- である調（常体）で書くこと
- 最も重要な知見から順に、知見の要点だけを述べること
- 数値データがある場合は必ず含めること
- 原文の引用と提言は書かない
- 「今日」「今週」「現在」などの相対的な日付は書かないこと
- 新事実を追加しないこと
{citation_rule}"""


def _quote_sources(claim: PlannedClaimDict) -> list[str]:
    """Source id per supporting quote: recorded ids, else the positional evidence id."""
    quotes = claim.get("supporting_quotes", [])
    recorded = claim.get("quote_source_ids", [])
    if len(recorded) == len(quotes):
        return list(recorded)
    eids = claim.get("evidence_ids", [])
    if len(eids) == 1:
        return [eids[0]] * len(quotes)
    if len(eids) >= len(quotes):
        return list(eids[: len(quotes)])
    return [""] * len(quotes)


def _assemble_paragraph_citations(claim: PlannedClaimDict, paragraph_body: str) -> list[SectionCitationDict]:
    """Build citations for a single paragraph; each carries a quote of its own source only."""
    quotes = claim.get("supporting_quotes", [])
    quote_sources = _quote_sources(claim)
    claim_id = claim.get("claim_id", "")
    citations: list[SectionCitationDict] = []

    for eid in claim.get("evidence_ids", []):
        citation: SectionCitationDict = {
            "claim_id": claim_id,
            "source_id": eid,
            "source_type": "article",
            "quote": "",
            "offset_start": -1,
            "offset_end": -1,
        }
        own = [q for q, source in zip(quotes, quote_sources, strict=True) if source == eid]
        for q in own:
            search_fragment = q[:_QUOTE_SEARCH_FRAGMENT_MAX_CHARS] if len(q) > _QUOTE_SEARCH_FRAGMENT_MAX_CHARS else q
            idx = paragraph_body.find(search_fragment)
            if idx >= 0:
                citation["quote"] = q
                citation["offset_start"] = idx
                citation["offset_end"] = idx + len(q)
                break
        if not citation["quote"] and own:
            citation["quote"] = own[0]
        citations.append(citation)
    return citations


def _short_id(source_id: str, source_map: SourceMap | None) -> str:
    if not source_id:
        return ""
    return (source_map.short_id_for(source_id) if source_map else None) or source_id


def _format_supporting_quotes(claim: PlannedClaimDict, source_map: SourceMap | None, *, utc_offset_hours: int) -> str:
    """Render quotes as ``<quote source="Sn" lang="xx" published="YYYY-MM-DD">`` elements.

    Quotes are lifted verbatim out of third-party article bodies, so each one
    is neutralised before it enters the ``<supporting_quotes>`` wrapper. The
    source, language and publication day travel as attributes so the model has
    no bracketed tag to copy into the paragraph body.
    """
    quotes = claim.get("supporting_quotes", [])
    if not quotes:
        return "なし"
    lines: list[str] = []
    for quote, source_id in zip(quotes, _quote_sources(claim), strict=True):
        short = _short_id(source_id, source_map)
        entry = source_map.resolve(short) if source_map and short else None
        attrs = f' source="{short}"' if short else ""
        if entry and entry.language and entry.language != "und":
            attrs += f' lang="{entry.language}"'
        if entry and (published := entry.published_day(utc_offset_hours)):
            attrs += f' published="{published}"'
        lines.append(f"<quote{attrs}>{neutralize_evidence_text(quote)}</quote>")
    return "\n".join(lines)


def _format_source_claims(claims: list[PlannedClaimDict], source_map: SourceMap | None) -> str:
    """Claim sentences with their ``[Sn]`` markers, without the original quotes."""
    lines: list[str] = []
    for claim in claims:
        markers = "".join(f"[{_short_id(eid, source_map)}]" for eid in claim.get("evidence_ids", []))
        sentence = neutralize_evidence_text(claim.get("claim", ""))
        lines.append(f"- {sentence}{(' ' + markers) if markers else ''}")
    return "\n".join(lines)


def _delta_feedback_block(delta_feedback: str) -> str:
    return f"<delta_feedback>{escape_xml_delimiters(delta_feedback)}</delta_feedback>\n" if delta_feedback else ""


def _subject_block(subject: str) -> str:
    return f"<subject>{neutralize_evidence_line(subject)}</subject>\n" if subject else ""


def _first_sentences(text: str, limit: int) -> str:
    sentences = [part for part in text.split("。") if part]
    return "".join(f"{part}。" for part in sentences[:limit]) if len(sentences) > limit else text


def _format_prior_claims(prior_claims: list[str]) -> str:
    if not prior_claims:
        return ""
    listed = "\n".join(f"- {neutralize_evidence_text(c)}" for c in prior_claims)
    return (
        f"<prior_claims>\n{listed}\n</prior_claims>\n上記は同じ節で既に書いた内容である。同じ内容を繰り返さないこと。\n"
    )


def _collect_accepted_claims(
    section_paragraphs: dict[str, list[SectionParagraphDict]],
    claim_plans: dict[str, list[PlannedClaimDict]],
    outline: list[dict],
    *,
    include_roles: set[str] | None = None,
    exclude_roles: set[str] | None = None,
) -> dict[str, list[PlannedClaimDict]]:
    """Collect claims whose paragraphs are accepted in already-written sections."""
    accepted_by_section: dict[str, list[PlannedClaimDict]] = {}

    for section in outline:
        key = section.get("key", "")
        role = section.get("section_role", "general")
        if include_roles is not None and role not in include_roles:
            continue
        if exclude_roles is not None and role in exclude_roles:
            continue

        accepted_ids = {
            p.get("claim_id", "")
            for p in section_paragraphs.get(key, [])
            if p.get("status") == "accepted" and p.get("body", "").strip()
        }
        if not accepted_ids:
            continue

        accepted_claims = [claim for claim in claim_plans.get(key, []) if claim.get("claim_id", "") in accepted_ids]
        if accepted_claims:
            accepted_by_section[key] = accepted_claims

    return accepted_by_section


def _deterministic_fallback_body(sections: dict[str, str]) -> str:
    """Minimal deterministic executive-summary body from the section bodies already written."""
    snippets = [first for body in sections.values() if body.strip() and (first := body.split("。")[0])]
    return "。".join(snippets[:3]) + "。" if snippets else ""


@dataclass
class _PassContext:
    """Everything one writer pass reads and fills; local to the pass so concurrent runs never share it."""

    claim_plans: dict[str, list[PlannedClaimDict]]
    dropped: dict[str, list[str]]
    sections: dict[str, str]
    section_citations: dict[str, list[SectionCitationDict]]
    section_paragraphs: dict[str, list[SectionParagraphDict]]
    existing_paragraphs: dict[str, list[SectionParagraphDict]]
    feedbacks: dict[str, list[dict]]
    subject: str
    source_map: SourceMap | None
    planned_synthesis: dict[str, list[PlannedClaimDict]]
    roles: dict[str, str]
    body_sections: list[dict]
    summary_sections: list[dict]
    accepted_claims_by_section: dict[str, list[PlannedClaimDict]] = field(default_factory=dict)


class WriterNode:
    def __init__(self, llm: LLMProviderPort, *, settings: Settings | None = None) -> None:
        self._llm = llm
        self._settings = settings or Settings()
        self._es_renderer = ExecutiveSummaryRenderer()

    def _role_num_predict(self, section_role: str) -> int:
        """Resolve num_predict by section role."""
        if section_role == "analysis":
            return self._settings.paragraph_num_predict_analysis
        if section_role == "conclusion":
            return self._settings.paragraph_num_predict_conclusion
        if section_role == "executive_summary":
            return self._settings.paragraph_num_predict_es
        return self._settings.paragraph_num_predict

    def _target_length(self, section_role: str, unit_count: int) -> str:
        """Target character range, proportional to the amount of evidence given."""
        units = max(1, min(unit_count, self._settings.claim_max_quotes))
        if section_role == "conclusion":
            low = self._settings.conclusion_chars_per_source_claim_min
            high = self._settings.conclusion_chars_per_source_claim_max
        else:
            low = self._settings.analysis_chars_per_quote_min
            high = self._settings.analysis_chars_per_quote_max
        return f"{low * units}-{high * units}字"

    def _validated_body(
        self, raw: str, claim_id: str, eids: list[str], *, require_marker: bool = False
    ) -> tuple[str, str]:
        """Validate a generated paragraph, then normalise its 原文 annotations; ``("", reason)`` on rejection.

        ``require_marker`` rejects a paragraph that shows no ``[Sn]`` marker at all.
        """
        text = raw.strip()
        if not text:
            return "", EMPTY_RESPONSE
        is_valid, reason = validate_citation_format(text)
        if is_valid and (markers := find_self_reference_markers(text)):
            logger.warning("Writer rejected paragraph", claim_id=claim_id, reason="self_reference", marker=markers[0])
            return "", f"{SELF_REFERENCE}: {markers[0]}"
        if is_valid:
            is_valid, reason = validate_citation_grounding(text, eids, require_marker=require_marker)
        if is_valid:
            found = _PROMPT_MARKUP_RE.search(text) or next(
                (m for ann in _ANNOTATION_RE.findall(text) if (m := _ANNOTATION_LEAK_RE.search(ann))), None
            )
            if found:
                is_valid, reason = False, f"prompt_structure_in_body: {found.group(0)}"
        if not is_valid:
            logger.warning("Writer rejected paragraph", claim_id=claim_id, reason=reason)
            return "", reason if reason == MISSING_CITATION_MARKER else f"{FORMAT_VIOLATION}: {reason}"
        return normalize_original_annotations(text, max_chars=self._settings.original_quote_max_chars), ""

    async def _generate_paragraph(  # noqa: PLR0913 — keyword-only params are independent optional overrides, not a cohesive group worth a dataclass
        self,
        claim: PlannedClaimDict,
        section_title: str,
        section_role: str,
        subject: str,
        *,
        delta_feedback: str = "",
        num_predict: int = 1000,
        prior_claims: list[str] | None = None,
        source_claims: list[PlannedClaimDict] | None = None,
        source_map: SourceMap | None = None,
    ) -> SectionParagraphDict:
        """Generate a single paragraph from one claim via LLM.

        Returns a GeneratedParagraph-compatible dict.

        ``source_map`` is passed explicitly (not read from instance state)
        because a single WriterNode instance is shared across all runs via
        the compiled LangGraph graph — stashing it on `self` would let
        concurrent runs race and read each other's SourceMap.
        """
        raw_eids = claim.get("evidence_ids", [])
        eids = [_short_id(eid, source_map) for eid in raw_eids]
        numeric_facts = claim.get("numeric_facts", [])

        # A claim with no evidence_ids has nothing to cite — instructing
        # [Sn] usage anyway invites fabricated markers.
        citation_rule = _CITATION_RULE if raw_eids else _NO_CITATION_RULE
        common = {
            "subject_block": _subject_block(subject),
            "section_title": neutralize_evidence_line(section_title),
            "delta_feedback_block": _delta_feedback_block(delta_feedback),
            "citation_rule": citation_rule,
        }

        # The claim text is derived from the article body, so it carries the
        # same untrusted content — neutralise it before it enters <claim>.
        scaffolding = count_prompt_scaffolding(claim.get("claim", "")) + sum(
            count_prompt_scaffolding(q) for q in claim.get("supporting_quotes", [])
        )
        if scaffolding:
            logger.warning(
                "Neutralized prompt scaffolding in claim text",
                claim_id=claim.get("claim_id", ""),
                token_count=scaffolding,
            )

        if section_role == "conclusion":
            sources = source_claims or [claim]
            planned = claim.get("claim_origin") == "planned"
            prompt = CONCLUSION_PARAGRAPH_PROMPT.format(
                claim_block=f"<claim>{neutralize_evidence_text(claim.get('claim', ''))}</claim>\n" if planned else "",
                source_claims=_format_source_claims(sources, source_map),
                target_length=self._target_length(section_role, len(sources)),
                **common,
            )
        else:
            prompt = PARAGRAPH_WRITER_PROMPT.format(
                claim=neutralize_evidence_text(claim.get("claim", "")),
                supporting_quotes=_format_supporting_quotes(
                    claim, source_map, utc_offset_hours=self._settings.time_window_utc_offset_hours
                ),
                evidence_ids=", ".join(eids),
                prior_claims_block=_format_prior_claims(prior_claims or []),
                cross_lingual_rule=_CROSS_LINGUAL_RULE.format(
                    original_quote_max_chars=self._settings.original_quote_max_chars
                ),
                target_length=self._target_length(section_role, len(claim.get("supporting_quotes", []))),
                **common,
            )

        if numeric_facts and section_role != "conclusion":
            safe_numeric_facts = [neutralize_evidence_line(str(nf)) for nf in numeric_facts]
            prompt += f"\n数値データ: {', '.join(safe_numeric_facts)}"

        response = await self._llm.generate(prompt, num_predict=num_predict, mode=LLMMode.LONGFORM)
        body, reason = self._validated_body(
            response.text,
            claim.get("claim_id", ""),
            eids,
            require_marker=section_role in _MARKER_REQUIRED_ROLES
            and any(e != r for e, r in zip(eids, raw_eids, strict=True)),
        )

        citations = _assemble_paragraph_citations(claim, body) if body else []
        status = "accepted" if body else "rejected"

        return {
            "claim_id": claim.get("claim_id", ""),
            "claim_text": claim.get("claim", ""),
            "body": body,
            "status": status,
            "citations": citations,
            "revision_feedback": reason,
            "source_claim_ids": list(claim.get("source_claim_ids", [])),
        }

    async def _generate_section_paragraphs(  # noqa: PLR0913 — keyword-only params are independent optional overrides, not a cohesive group worth a dataclass
        self,
        claims: list[PlannedClaimDict],
        section_title: str,
        section_role: str,
        subject: str,
        *,
        existing_paragraphs: list[SectionParagraphDict] | None = None,
        claim_feedbacks: list[dict] | None = None,
        num_predict: int = 1000,
        analysis_claims_by_id: dict[str, PlannedClaimDict] | None = None,
        source_map: SourceMap | None = None,
    ) -> list[SectionParagraphDict]:
        """Generate paragraphs for all claims in a section.

        On revision, only regenerates rejected/targeted paragraphs. Outside the
        conclusion, each paragraph is told which claims the section already made.
        """
        existing_by_id: dict[str, SectionParagraphDict] = {}
        if existing_paragraphs:
            for p in existing_paragraphs:
                existing_by_id[p["claim_id"]] = p

        feedback_by_id: dict[str, dict] = {}
        if claim_feedbacks:
            for fb in claim_feedbacks:
                feedback_by_id[fb["claim_id"]] = fb

        written = {
            claim_id: bool(p.get("body")) and p.get("status") == "accepted" for claim_id, p in existing_by_id.items()
        }
        paragraphs: list[SectionParagraphDict] = []
        for claim in claims:
            claim_id = claim.get("claim_id", "")
            existing = existing_by_id.get(claim_id)

            if (
                existing
                and claim_id not in feedback_by_id
                and set(existing.get("source_claim_ids", [])) == set(claim.get("source_claim_ids", []))
            ):
                # Accepted paragraphs are immutable; a rejected one is retried only when the critic sent it back
                paragraphs.append(existing)
                written[claim_id] = bool(existing.get("body")) and existing.get("status") == "accepted"
                continue
            written[claim_id] = False

            fb = feedback_by_id.get(claim_id)
            delta = fb.get("reason", "") if fb else ""

            lookup = analysis_claims_by_id or {}
            source_claims = [lookup[cid] for cid in claim.get("source_claim_ids", []) if cid in lookup]
            others = [
                other.get("claim", "")
                for other in claims
                if other.get("claim_id", "") != claim_id and written.get(other.get("claim_id", ""))
            ]
            para = await self._generate_paragraph(
                claim,
                section_title,
                section_role,
                subject,
                delta_feedback=delta,
                num_predict=num_predict,
                prior_claims=others if section_role != "conclusion" else None,
                source_claims=source_claims,
                source_map=source_map,
            )
            if fb and existing and existing.get("status") == "accepted" and existing.get("body") and not para["body"]:
                logger.warning(
                    "Rewrite rejected, keeping the accepted paragraph",
                    claim_id=claim_id,
                    reason=para["revision_feedback"],
                )
                para = existing
            paragraphs.append(para)
            written[claim_id] = bool(para["body"])

        return paragraphs

    async def _generate_es_section(
        self,
        accepted: list[PlannedClaimDict],
        section_key: str,
        subject: str,
        *,
        delta_feedback: str = "",
        source_map: SourceMap | None = None,
    ) -> tuple[PlannedClaimDict, str, list[SectionCitationDict], list[SectionParagraphDict], bool]:
        """Write the executive summary in one call, with a deterministic fallback.

        Returns ``(claim, body, citations, paragraphs, used_fallback)`` where
        ``claim`` is the single summary claim carrying all input evidence. The
        LLM output keeps the summary in the report's working language; the
        ``ExecutiveSummaryRenderer`` is the fallback when the call raises,
        returns nothing, or violates citation rules.
        """
        claim = cast("PlannedClaimDict", summary_claim(cast("list[dict]", accepted), claim_id=f"{section_key}-summary"))
        eids = [_short_id(eid, source_map) for eid in claim.get("evidence_ids", [])]
        prompt = ES_PROMPT.format(
            subject_block=_subject_block(subject),
            accepted_claims=_format_source_claims(accepted, source_map),
            delta_feedback_block=_delta_feedback_block(delta_feedback),
            max_sentences=self._settings.es_max_sentences,
            citation_rule=_CITATION_RULE if eids else _NO_CITATION_RULE,
        )
        try:
            response = await self._llm.generate(
                prompt,
                num_predict=self._role_num_predict("executive_summary"),
                mode=LLMMode.LONGFORM,
            )
        except Exception as exc:  # noqa: BLE001 — LLM call can fail in heterogeneous ways (network/timeout/parse/validation); ES must always degrade to the deterministic fallback
            logger.warning("es_llm_failed_fallback_deterministic", reason=str(exc))
            return self._render_es_fallback(accepted, section_key)

        body, reason = self._validated_body(response.text, claim.get("claim_id", ""), eids)
        if not body:
            logger.warning("es_llm_failed_fallback_deterministic", reason=reason or "empty_response")
            return self._render_es_fallback(accepted, section_key)

        citations = _assemble_paragraph_citations(claim, body)
        paragraph: SectionParagraphDict = {
            "claim_id": claim.get("claim_id", ""),
            "claim_text": claim.get("claim", ""),
            "body": body,
            "status": "accepted",
            "citations": citations,
            "revision_feedback": "",
            "source_claim_ids": list(claim.get("source_claim_ids", [])),
        }
        return claim, body, citations, [paragraph], False

    def _render_es_fallback(
        self,
        accepted: list[PlannedClaimDict],
        section_key: str,
    ) -> tuple[PlannedClaimDict, str, list[SectionCitationDict], list[SectionParagraphDict], bool]:
        """Deterministic, LLM-free ES rendering — the failure-path fallback only."""
        picked = select_summary_claims([cast("list[dict]", accepted)], limit=self._settings.es_max_sentences)
        claims = cast("list[PlannedClaimDict]", picked)
        body = _first_sentences(self._es_renderer.render(picked), self._settings.es_max_sentences)
        citations = [cite for c in claims for cite in _assemble_paragraph_citations(c, body)]
        summary = cast("PlannedClaimDict", summary_claim(picked, claim_id=f"{section_key}-summary"))
        paragraph: SectionParagraphDict = {
            "claim_id": summary.get("claim_id", ""),
            "claim_text": summary.get("claim", ""),
            "body": body,
            "status": "accepted",
            "citations": citations,
            "revision_feedback": "",
            "source_claim_ids": list(summary.get("source_claim_ids", [])),
        }
        return summary, body, citations, [paragraph], True

    async def __call__(self, state: ReportGenerationState) -> dict:
        return await self.write_sections(state)

    async def write_sections(self, state: ReportGenerationState, *, only_sections: set[str] | None = None) -> dict:
        """Write every section, or only ``only_sections`` while keeping the others as the state has them."""
        ctx = self._pass_context(state)
        order = [*ctx.body_sections, *ctx.summary_sections]
        for section in order:
            if only_sections is None or section.get("key", "") in only_sections:
                await self._write_section(ctx, section)

        logger.info("Writer completed", section_count=len(ctx.sections))
        return {
            "sections": ctx.sections,
            "revision_count": state.get("revision_count", 0) + 1,
            "section_citations": ctx.section_citations,
            "section_paragraphs": ctx.section_paragraphs,
            "claim_plans": ctx.claim_plans,
            "accepted_claims_by_section": ctx.accepted_claims_by_section,
        }

    def _pass_context(self, state: ReportGenerationState) -> _PassContext:
        raw_claim_plans = state.get("claim_plans")
        if raw_claim_plans is None:
            msg = "claim_plans missing from state: the section planner must run before the writer"
            raise RuntimeError(msg)
        claim_plans = dict(raw_claim_plans)
        dropped = state.get("dropped_claim_ids", {})
        for key, dropped_ids in dropped.items():
            if key in claim_plans:
                claim_plans[key] = [c for c in claim_plans[key] if c.get("claim_id") not in dropped_ids]
        outline = state.get("outline", [])
        brief = state.get("brief") or state.get("scope") or {}
        # The SourceMap stays a local of this pass (not an attribute) because this
        # WriterNode instance is shared across all runs via the compiled graph.
        source_map_data = state.get("source_map")
        critique = state.get("critique")
        return _PassContext(
            claim_plans=claim_plans,
            dropped=dropped,
            sections=dict(state.get("sections", {})),
            section_citations=dict(state.get("section_citations", {})),
            section_paragraphs=dict(state.get("section_paragraphs", {})),
            existing_paragraphs=state.get("section_paragraphs", {}),
            feedbacks=critique.get("claim_feedbacks", {}) if critique else {},
            subject=derive_subject(brief.get("topic", ""), max_chars=self._settings.subject_max_chars),
            source_map=SourceMap.from_dict(source_map_data) if source_map_data else None,
            planned_synthesis=state.get("planned_synthesis_claims", {}),
            roles={s.get("key", ""): s.get("section_role", "general") for s in outline},
            body_sections=[s for s in outline if s.get("section_role") != "executive_summary"],
            summary_sections=[s for s in outline if s.get("section_role") == "executive_summary"],
        )

    async def _write_section(self, ctx: _PassContext, section: dict) -> None:
        key = section.get("key", "")
        role = section.get("section_role", "general")
        claims, analysis_by_id = self._section_claims(ctx, section)
        if not claims:
            self._write_without_claims(ctx, key, role)
        elif role == "executive_summary":
            await self._write_summary(ctx, key, claims)
        else:
            await self._write_body(ctx, section, claims, analysis_by_id)

    def _section_claims(
        self, ctx: _PassContext, section: dict
    ) -> tuple[list[PlannedClaimDict], dict[str, PlannedClaimDict]]:
        """Claims to write for the section, and the analysis claims a conclusion integrates."""
        key = section.get("key", "")
        role = section.get("section_role", "general")
        claims: list[PlannedClaimDict] = list(ctx.claim_plans.get(key, []))
        if role == "conclusion":
            accepted = _collect_accepted_claims(
                ctx.section_paragraphs, ctx.claim_plans, ctx.body_sections, include_roles={"analysis"}
            )
            ctx.accepted_claims_by_section.update(accepted)
            accepted_flat = [claim for in_section in accepted.values() for claim in in_section]
            if not accepted_flat:
                return ([] if "analysis" in ctx.roles.values() else claims), {}
            built = build_synthesis_claims(
                cast("list[dict]", list(ctx.planned_synthesis.get(key, []))),
                cast("list[dict]", accepted_flat),
                section_key=key,
                max_claims=section.get("max_claims", 5),
            )
            claims = [
                c for c in cast("list[PlannedClaimDict]", built) if c.get("claim_id") not in ctx.dropped.get(key, [])
            ]
            ctx.claim_plans[key] = claims
            logger.info("Writer integrating accepted analysis claims", section_key=key, claim_count=len(claims))
            return claims, {c.get("claim_id", ""): c for c in accepted_flat}
        if role == "executive_summary":
            accepted_body = _collect_accepted_claims(
                ctx.section_paragraphs, ctx.claim_plans, ctx.body_sections, exclude_roles={"executive_summary"}
            )
            ctx.accepted_claims_by_section.update(accepted_body)
            lists = [
                [c for c in accepted if c.get("claim_origin") == "planned"]
                if ctx.roles.get(section_key) == "conclusion"
                else accepted
                for section_key, accepted in accepted_body.items()
            ]
            picked = cast(
                "list[PlannedClaimDict]",
                select_summary_claims(
                    [cast("list[dict]", lst) for lst in lists if lst], limit=self._settings.es_max_input_claims
                ),
            )
            if picked:
                logger.info("Writer summarising accepted section claims", section_key=key, claim_count=len(picked))
                return picked, {}
            return ([] if ctx.body_sections else claims), {}
        return claims, {}

    def _write_without_claims(self, ctx: _PassContext, key: str, role: str) -> None:
        """No claims: the summary falls back to the first sentences written; every other section stays empty."""
        fallback_body = _deterministic_fallback_body(ctx.sections) if role == "executive_summary" else ""
        if fallback_body:
            logger.info("Writer deterministic fallback", section_key=key, chars=len(fallback_body))
            paragraph: SectionParagraphDict = {
                "claim_id": f"{key}-fallback",
                "claim_text": "",
                "body": fallback_body,
                "status": "accepted",
                "citations": [],
                "revision_feedback": "",
            }
            ctx.sections[key], ctx.section_citations[key], ctx.section_paragraphs[key] = fallback_body, [], [paragraph]
            return
        logger.warning("No claims for section, producing empty body", section_key=key)
        ctx.sections[key], ctx.section_citations[key], ctx.section_paragraphs[key] = "", [], []

    async def _write_summary(self, ctx: _PassContext, key: str, claims: list[PlannedClaimDict]) -> None:
        """The summary is written once, after the body; the deterministic renderer is the failure-only fallback."""
        summary_id = f"{key}-summary"
        feedback = next(
            (fb.get("reason", "") for fb in ctx.feedbacks.get(key, []) if fb.get("claim_id") == summary_id), ""
        )
        reusable = next(
            (
                p
                for p in ctx.existing_paragraphs.get(key, [])
                if p.get("claim_id") == summary_id
                and p.get("status") == "accepted"
                and p.get("body")
                and list(p.get("source_claim_ids", [])) == [c.get("claim_id", "") for c in claims]
                and not feedback
            ),
            None,
        )
        if reusable is not None:
            claim = cast("PlannedClaimDict", summary_claim(cast("list[dict]", claims), claim_id=summary_id))
            body, citations, paragraphs, fallback = (
                reusable["body"],
                list(reusable.get("citations", [])),
                [reusable],
                False,
            )
        else:
            claim, body, citations, paragraphs, fallback = await self._generate_es_section(
                claims, key, ctx.subject, delta_feedback=feedback, source_map=ctx.source_map
            )
        ctx.claim_plans[key] = [claim]
        ctx.sections[key], ctx.section_citations[key], ctx.section_paragraphs[key] = body, citations, paragraphs
        logger.info(
            "Writer ES rendered", section_key=key, chars=len(body), via="deterministic_fallback" if fallback else "llm"
        )

    async def _write_body(
        self,
        ctx: _PassContext,
        section: dict,
        claims: list[PlannedClaimDict],
        analysis_by_id: dict[str, PlannedClaimDict],
    ) -> None:
        key = section.get("key", "")
        role = section.get("section_role", "general")
        paragraphs = await self._generate_section_paragraphs(
            claims,
            str(section.get("title", key) or key),
            role,
            ctx.subject,
            existing_paragraphs=ctx.existing_paragraphs.get(key),
            claim_feedbacks=ctx.feedbacks.get(key),
            num_predict=self._role_num_predict(role),
            analysis_claims_by_id=analysis_by_id,
            source_map=ctx.source_map,
        )
        ctx.section_paragraphs[key] = paragraphs
        ctx.sections[key] = "\n\n".join(p["body"] for p in paragraphs if p["body"])
        ctx.section_citations[key] = [c for p in paragraphs for c in p.get("citations", [])]
