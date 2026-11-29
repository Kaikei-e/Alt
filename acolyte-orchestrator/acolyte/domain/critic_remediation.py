"""Deterministic critic remediation over written paragraphs.

Every finding maps to one action: drop the claim written later (duplicates),
send the paragraph back once with concrete feedback (defects a rewrite can
fix), or only warn (a rewrite was already spent, or no pass is left, or the
wording is merely suspect). Nothing here sends the same input back twice, and
nothing here rejects: unambiguous model self-reference is rejected by the
writer before a claim counts as accepted.
"""

from __future__ import annotations

import re
from collections import Counter
from collections.abc import Callable, Mapping, Sequence
from dataclasses import dataclass, field
from typing import Literal

from acolyte.domain.report_quality import (
    LEAD_CHARS,
    SELF_REFERENCE_MARKERS,
    STYLE_MIXED_MAX_POLITE_SHARE,
    STYLE_MIXED_MIN_POLITE_SHARE,
    Paragraph,
    extract_citations,
    find_boilerplate,
    find_duplicate_sentences,
    find_meta_markers,
    find_refusal_markers,
    find_similar_openings,
    is_polite,
    make_paragraph,
    normalize_for_comparison,
    own_words,
    prose_sentences,
    split_report_sentences,
    split_sentences,
)
from acolyte.domain.report_quality import has_markdown_heading as _has_markdown_heading

RewriteCode = Literal["duplicate_sentence", "similar_opening", "boilerplate_ending", "mixed_style", "markdown_heading"]
WarnCode = RewriteCode | Literal["suspect_phrase"]
ClaimKey = tuple[str, str]

_QUOTE_MAX_CHARS = 80
_EXECUTIVE_SUMMARY = "executive_summary"
_LEADING_CITATION_RE = re.compile(r"^\s*(?:\[S\d[^\]]*\]\s*)+")

_INSTRUCTIONS: dict[RewriteCode, str] = {
    "duplicate_sentence": "この文は別の段落と同じ内容である。この文を書かず、この段落の根拠だけが述べている事実を書くこと。",
    "similar_opening": "この書き出しは別の段落の書き出しと似ている。固有名詞・数値・日付のうち、この段落だけが持つ事実から書き始めること。",
    "boilerplate_ending": "この最後の文は根拠を示さない定型の締めである。削るか、出典のある具体的な事実の記述に置き換えること。",
    "mixed_style": "この文は です・ます調 である。レポート全体が である調（常体）で書かれているので、段落全体を常体で書くこと。",
    "markdown_heading": "段落に見出し記法がある。見出しを付けず、本文だけを書くこと。",
}
_LABELS: dict[RewriteCode, str] = {
    "duplicate_sentence": "重複する文",
    "similar_opening": "似た書き出し",
    "boilerplate_ending": "定型の締め",
    "mixed_style": "文体の混在",
    "markdown_heading": "見出し記法",
}
_SELF_REFERENCE_LOWERED = tuple(m.lower() for m in SELF_REFERENCE_MARKERS)


@dataclass(frozen=True)
class ParagraphInput:
    section: str
    claim_id: str
    body: str


@dataclass(frozen=True)
class Drop:
    section: str
    claim_id: str


@dataclass(frozen=True)
class Rewrite:
    section: str
    claim_id: str
    codes: tuple[RewriteCode, ...]
    feedback: str


@dataclass(frozen=True)
class Warn:
    section: str
    claim_id: str
    code: WarnCode


@dataclass
class Assessment:
    drops: list[Drop] = field(default_factory=list)
    rewrites: dict[ClaimKey, Rewrite] = field(default_factory=dict)
    warnings: list[Warn] = field(default_factory=list)

    @property
    def findings_by_section(self) -> dict[str, int]:
        """Actionable findings per section; suspect phrases are recorded but never counted."""
        counts: Counter[str] = Counter()
        counts.update(d.section for d in self.drops)
        counts.update(r.section for r in self.rewrites.values() for _ in r.codes)
        counts.update(w.section for w in self.warnings if w.code != "suspect_phrase")
        return dict(counts)


def suspect_phrases(body: str) -> list[str]:
    """Refusal/meta wording from the wider lists that is not unambiguous self-reference, in the writer's own voice."""
    lowered = own_words(body).lower()
    wider = [*find_refusal_markers(lowered), *find_meta_markers(lowered)]
    return [m for m in dict.fromkeys(wider) if m.lower() not in _SELF_REFERENCE_LOWERED]


def _quote(text: str) -> str:
    cleaned = " ".join(text.split())
    return cleaned if len(cleaned) <= _QUOTE_MAX_CHARS else f"{cleaned[:_QUOTE_MAX_CHARS]}…"


def _final_sentence(paragraph: Paragraph) -> str:
    sentences = [s for s in split_sentences(paragraph.raw) if normalize_for_comparison(s)]
    if not sentences:
        return ""
    tail = sentences[-1]
    return _LEADING_CITATION_RE.sub("", paragraph.raw[paragraph.raw.rfind(tail) :])


def _has_boilerplate_ending(paragraph: Paragraph) -> str:
    """The unsupported final sentence when it carries boilerplate, else ``""``."""
    if not any(hit.in_final_sentence for hit in find_boilerplate(paragraph.text)):
        return ""
    final = _final_sentence(paragraph)
    return "" if not final or extract_citations(final) else final


def _heading_line(body: str) -> str:
    return next((line.strip() for line in body.splitlines() if _has_markdown_heading(line)), "")


def _plan_duplicates(
    paragraphs: Sequence[Paragraph],
    live: Sequence[ParagraphInput],
    roles: Mapping[str, str],
) -> tuple[dict[int, Drop], dict[int, str]]:
    """Drop the later paragraph of each duplicate pair; ``flagged`` holds those whose section cannot lose a claim.

    A summary restates its sections by design, so pairs with a summary on either side are not findings.
    """
    remaining = Counter(item.section for item in live)
    dropped: dict[int, Drop] = {}
    flagged: dict[int, str] = {}
    sentences = split_report_sentences(paragraphs)
    pairs = [
        *find_duplicate_sentences(sentences, "cross_section"),
        *find_duplicate_sentences(sentences, "intra_section"),
    ]
    pairs.sort(key=lambda p: (p.second.paragraph_index, p.first.paragraph_index))
    for pair in pairs:
        later, earlier = pair.second.paragraph_index, pair.first.paragraph_index
        if later in dropped or earlier in dropped:
            continue
        if _EXECUTIVE_SUMMARY in (roles.get(live[later].section), roles.get(live[earlier].section)):
            continue
        section = live[later].section
        if remaining[section] > 1:
            dropped[later] = Drop(section, live[later].claim_id)
            remaining[section] -= 1
        else:
            flagged.setdefault(later, _quote(pair.second.text))
    return dropped, flagged


def _flag_mixed_style(paragraphs: Sequence[Paragraph], flag: Callable[[int, RewriteCode, str], None]) -> None:
    """Flag paragraphs with polite sentences when the report as a whole mixes both styles."""
    first_polite: dict[int, str] = {}
    total = polite_count = 0
    for paragraph in paragraphs:
        for sentence in prose_sentences([paragraph]):
            total += 1
            if is_polite(sentence):
                polite_count += 1
                first_polite.setdefault(paragraph.index, sentence)
    if total and STYLE_MIXED_MIN_POLITE_SHARE <= polite_count / total <= STYLE_MIXED_MAX_POLITE_SHARE:
        for index, sentence in first_polite.items():
            flag(index, "mixed_style", _quote(sentence))


def _flag_rewritable_defects(
    kept: Sequence[Paragraph], roles: Mapping[str, str], flag: Callable[[int, RewriteCode, str], None]
) -> None:
    for match in find_similar_openings(kept):
        if _EXECUTIVE_SUMMARY not in (roles.get(match.first.section), roles.get(match.second.section)):
            flag(match.second.index, "similar_opening", _quote(match.second.text[:LEAD_CHARS]))
    for paragraph in kept:
        if final := _has_boilerplate_ending(paragraph):
            flag(paragraph.index, "boilerplate_ending", _quote(final))
        if heading := _heading_line(paragraph.raw):
            flag(paragraph.index, "markdown_heading", _quote(heading))
    _flag_mixed_style(kept, flag)


def assess_paragraphs(
    paragraphs: Sequence[ParagraphInput],
    *,
    roles: Mapping[str, str],
    rewritten: frozenset[ClaimKey],
    can_rewrite: bool,
) -> Assessment:
    """Assess the live paragraphs given in writing order (the executive summary last).

    ``rewritten`` holds the (section, claim id) pairs whose one rewrite is spent.
    """
    result = Assessment()
    live = [item for item in paragraphs if item.body.strip()]

    block_counts: Counter[str] = Counter()
    quality: list[Paragraph] = []
    for index, item in enumerate(live):
        quality.append(make_paragraph(item.section, block_counts[item.section], item.body.strip(), index=index))
        block_counts[item.section] += 1

    findings: dict[int, dict[RewriteCode, str]] = {}

    def flag(index: int, code: RewriteCode, quoted: str) -> None:
        findings.setdefault(index, {}).setdefault(code, quoted)

    dropped, flagged = _plan_duplicates(quality, live, roles)
    result.drops.extend(dropped.values())
    for index, quoted in flagged.items():
        flag(index, "duplicate_sentence", quoted)
    _flag_rewritable_defects([p for p in quality if p.index not in dropped], roles, flag)

    for index, codes in sorted(findings.items()):
        item = live[index]
        key = (item.section, item.claim_id)
        if can_rewrite and key not in rewritten:
            feedback = "\n".join(
                f"- {_LABELS[code]}「{quoted}」: {_INSTRUCTIONS[code]}" for code, quoted in codes.items()
            )
            result.rewrites[key] = Rewrite(item.section, item.claim_id, tuple(codes), feedback)
        else:
            result.warnings.extend(Warn(item.section, item.claim_id, code) for code in codes)
    for index, item in enumerate(live):
        if index not in dropped and suspect_phrases(item.body):
            result.warnings.append(Warn(item.section, item.claim_id, "suspect_phrase"))
    return result
