"""Metrics for evaluating Acolyte report quality.

Reference-based and judge-based axes:

- ``citation_precision``: fraction of emitted ``[Sn]`` markers whose resolved
  ``source_id`` appears in the gold set for the topic.
- ``lang_mix_ratio``: per-language share of cited sources.
- ``faithfulness``: delegate to a user-provided LLM judge; returns ``None`` when
  there are no citations to score.

``report_quality_metrics`` adds LLM-free, deterministic defect metrics computed
from the report text alone (duplication, boilerplate, sourcing, format).
"""

from __future__ import annotations

import re
from collections import Counter
from collections.abc import Callable, Sequence
from dataclasses import asdict, dataclass, fields

from acolyte.domain import report_quality as rq

MIN_SECTIONS_FOR_CROSS_SECTION = 2
MULTI_SOURCE_MIN = 2
_SHORT_ID_RE = re.compile(r"\[S(\d+)\]")


def extract_short_ids(body: str) -> list[str]:
    """Return ``[Sn]`` tokens in first-occurrence order, without duplicates."""
    ordered: list[str] = []
    seen: set[str] = set()
    for match in _SHORT_ID_RE.finditer(body):
        short_id = f"S{match.group(1)}"
        if short_id not in seen:
            seen.add(short_id)
            ordered.append(short_id)
    return ordered


def _resolved_source_ids(body: str, source_map: dict[str, dict]) -> list[str]:
    ids: list[str] = []
    for short_id in extract_short_ids(body):
        entry = source_map.get(short_id)
        if entry is None:
            continue
        source_id = entry.get("source_id") or ""
        if source_id:
            ids.append(source_id)
    return ids


def citation_precision(body: str, source_map: dict[str, dict], gold: set[str]) -> float | None:
    """Fraction of cited source_ids present in ``gold``.

    Returns ``None`` when no valid citations are emitted (no denominator).
    """
    resolved = _resolved_source_ids(body, source_map)
    if not resolved:
        return None
    hits = sum(1 for source_id in resolved if source_id in gold)
    return hits / len(resolved)


def lang_mix_ratio(
    body: str,
    source_map: dict[str, dict],
    articles_by_id: dict[str, dict],
) -> dict[str, float]:
    """Per-language share of citations. Missing ``language`` is reported as ``und``."""
    resolved = _resolved_source_ids(body, source_map)
    if not resolved:
        return {}
    counts: Counter[str] = Counter()
    for source_id in resolved:
        article = articles_by_id.get(source_id) or {}
        lang = article.get("language") or "und"
        counts[lang] += 1
    total = sum(counts.values())
    return {lang: count / total for lang, count in counts.items()}


def faithfulness(
    body: str,
    evidence_by_short_id: dict[str, str],
    judge: Callable[[str], float | None],
) -> float | None:
    """Delegate to a caller-supplied judge.

    The judge receives a prompt containing the body + evidence excerpts and
    returns a 0..1 score. Returns ``None`` when no evidence is supplied (there
    is nothing to be faithful to).
    """
    if not evidence_by_short_id:
        return None
    prompt_parts: list[str] = ["<body>", body, "</body>", "<evidence>"]
    for short_id, excerpt in evidence_by_short_id.items():
        prompt_parts.append(f"[{short_id}] {excerpt}")
    prompt_parts.append("</evidence>")
    return judge("\n".join(prompt_parts))


HIGHER_IS_BETTER_METRICS = frozenset({"unique_source_count", "multi_source_paragraph_rate", "numeric_sentence_rate"})
NEUTRAL_METRICS = frozenset(
    {"paragraph_count", "comparable_paragraph_count", "sentence_count", "polite_sentence_share"}
)


def _rate(numerator: int, denominator: int) -> float | None:
    return numerator / denominator if denominator else None


def _involved_rate(pairs: Sequence[rq.SentenceDuplicate], total: int) -> float | None:
    involved = {s.index for pair in pairs for s in (pair.first, pair.second)}
    return _rate(len(involved), total)


@dataclass(frozen=True)
class ReportQualityMetrics:
    paragraph_count: int
    comparable_paragraph_count: int
    sentence_count: int
    opening_similarity_rate: float | None
    topic_echo_rate: float | None
    cross_section_sentence_dup_rate: float | None
    intra_section_sentence_dup_rate: float | None
    repeated_quote_count: int
    boilerplate_paragraph_rate: float | None
    boilerplate_final_sentence_rate: float | None
    single_source_paragraph_rate: float | None
    multi_source_paragraph_rate: float | None
    unique_source_count: int
    numeric_sentence_rate: float | None
    polite_sentence_share: float | None
    style_mixed: bool
    markdown_heading_sections: int
    sections_without_citation_markers: int
    sections_without_stored_citations: int | None
    sections_without_footer: int
    legacy_citation_count: int
    truncated_quote_count: int
    refusal_sections: int
    meta_text_sections: int

    def as_dict(self) -> dict[str, float | int | bool | None]:
        return asdict(self)

    @staticmethod
    def metric_names() -> tuple[str, ...]:
        return tuple(f.name for f in fields(ReportQualityMetrics))


def report_quality_metrics(sections: Sequence[rq.SectionText], request: str) -> ReportQualityMetrics:
    """Compute every deterministic quality metric for one report (current text of each section).

    Rates over paragraphs use every non-empty block; opening and sentence
    similarity use only blocks of at least ``MIN_PARAGRAPH_CHARS``. Report-wide
    counts (sources, quotes, legacy citations) read each section's full text.
    """
    blocks = rq.split_paragraphs(sections)
    comparable = rq.comparable_paragraphs(blocks)
    sentences = rq.split_report_sentences(blocks)
    mains = [rq.split_sources_footer(section.body)[0] for section in sections]

    boilerplate = [rq.find_boilerplate(p.text) for p in blocks]
    cited = [{c.key for c in rq.extract_citations(p.text)} for p in blocks]
    cited_sets = [keys for keys in cited if keys]
    all_citations = [c for main in mains for c in rq.extract_citations(main)]

    quotes = [q for main in mains for q in rq.extract_quotes(main)]
    distinct_quotes = {rq.quote_key(q.text) for q in quotes}

    prose = rq.prose_sentences(blocks)
    polite_share = _rate(sum(rq.is_polite(s) for s in prose), len(prose))

    openings = rq.find_similar_openings(blocks)
    opening_involved = {p.index for match in openings for p in (match.first, match.second)}
    cross = (
        _involved_rate(rq.find_duplicate_sentences(sentences, "cross_section"), len(sentences))
        if len({s.section for s in sentences}) >= MIN_SECTIONS_FOR_CROSS_SECTION
        else None
    )
    stored = [s.citation_count for s in sections if s.citation_count is not None]
    bodies = [section.body for section in sections]

    return ReportQualityMetrics(
        paragraph_count=len(blocks),
        comparable_paragraph_count=len(comparable),
        sentence_count=len(sentences),
        opening_similarity_rate=_rate(len(opening_involved), len(comparable)),
        topic_echo_rate=(
            _rate(len(rq.find_topic_echoes(blocks, request)), len(blocks)) if rq.topic_echo_defined(request) else None
        ),
        cross_section_sentence_dup_rate=cross,
        intra_section_sentence_dup_rate=_involved_rate(
            rq.find_duplicate_sentences(sentences, "intra_section"), len(sentences)
        ),
        repeated_quote_count=len(quotes) - len(distinct_quotes),
        boilerplate_paragraph_rate=_rate(sum(1 for hits in boilerplate if hits), len(blocks)),
        boilerplate_final_sentence_rate=_rate(
            sum(any(h.in_final_sentence for h in hits) for hits in boilerplate), len(blocks)
        ),
        single_source_paragraph_rate=_rate(sum(len(k) == 1 for k in cited_sets), len(cited_sets)),
        multi_source_paragraph_rate=_rate(sum(len(k) >= MULTI_SOURCE_MIN for k in cited_sets), len(cited_sets)),
        unique_source_count=len({c.key for c in all_citations}),
        numeric_sentence_rate=_rate(sum(rq.has_digit(s) for s in prose), len(prose)),
        polite_sentence_share=polite_share,
        style_mixed=polite_share is not None
        and rq.STYLE_MIXED_MIN_POLITE_SHARE <= polite_share <= rq.STYLE_MIXED_MAX_POLITE_SHARE,
        markdown_heading_sections=sum(rq.has_markdown_heading(b) for b in bodies),
        sections_without_citation_markers=sum(not rq.extract_citations(main) for main in mains),
        sections_without_stored_citations=sum(count == 0 for count in stored) if stored else None,
        sections_without_footer=sum(not rq.split_sources_footer(b)[1] for b in bodies),
        legacy_citation_count=sum(c.kind == "legacy" for c in all_citations),
        truncated_quote_count=sum(rq.is_truncated_quote(q) for q in quotes),
        refusal_sections=sum(bool(rq.find_refusal_markers(b)) for b in bodies),
        meta_text_sections=sum(bool(rq.find_meta_markers(main)) for main in mains),
    )
