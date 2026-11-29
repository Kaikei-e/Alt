"""Deterministic, item-level detectors for report quality defects.

Pure functions over report text. Every detector returns the items it matched
(which paragraph, which sentence, which phrase) so that both offline
measurement and a runtime critic can use the same definitions.
"""

from __future__ import annotations

import re
import unicodedata
from collections.abc import Sequence
from dataclasses import dataclass
from itertools import combinations
from typing import Literal

from acolyte.domain.meta_patterns import META_PATTERNS

NGRAM_SIZE = 3
LEAD_CHARS = 40
MIN_PARAGRAPH_CHARS = 30
SENTENCE_MIN_CHARS = 20
OPENING_SIMILARITY_THRESHOLD = 0.30
TOPIC_ECHO_THRESHOLD = 0.35
TOPIC_ECHO_MIN_REQUEST_CHARS = LEAD_CHARS
SENTENCE_DUPLICATE_THRESHOLD = 0.30
TRUNCATED_QUOTE_MIN_CHARS = 100
STYLE_MIXED_MIN_POLITE_SHARE = 0.10
STYLE_MIXED_MAX_POLITE_SHARE = 0.90
QUOTE_KEY_CHARS = 40
ENGLISH_DOMINANT_SHARE = 0.5
LEGACY_NUMERIC_MAX_DIGITS = 3
LEGACY_TITLE_MIN_CHARS = 4
CITATION_RANGE_MAX_SPAN = 50

FREQUENT_BOILERPLATE_PHRASES: tuple[str, ...] = (
    "示唆",
    "結論付けられ",
    "浮き彫り",
    "読み取れ",
    "不可欠",
    "必要がある",
    "必要があります",
    "指摘されて",
    "主要因となって",
    "明確に示",
    "裏付け",
    "求められ",
)
REVIEWED_BOILERPLATE_PHRASES: tuple[str, ...] = ("多層防御", "抜本的", "急務", "喫緊", "最優先")

REFUSAL_MARKERS: tuple[str, ...] = (
    "執筆は不可能",
    "執筆いたします",
    "ご提供いただければ",
    "全く無関係",
    "記述は避け",
    "作成できません",
)

MEASUREMENT_META_MARKERS: tuple[str, ...] = (
    "ご提示",
    "supporting_quotes",
    "提供された証拠",
    "分析ポイント",
    "提供された情報",
)

SELF_REFERENCE_MARKERS: tuple[str, ...] = (
    "執筆は不可能",
    "執筆いたします",
    "ご提供いただければ",
    "トピックが明示されて",
    "データを提供してください",
    "As an AI",
    "As a language model",
)

SentenceScope = Literal["cross_section", "intra_section"]
CitationKind = Literal["short_id", "legacy"]
BoilerplateOrigin = Literal["frequent", "reviewed"]

_FOOTER_RE = re.compile(r"\n-{3,}\s*\nSources:\s*\n")
_BLOCK_SEPARATOR_RE = re.compile(r"\n\s*\n")
_MARKDOWN_HEADING_RE = re.compile(r"^[ \t]*(?:#{1,6}[ \t]+|#{2,6}(?=\S))")
_BOLD_HEADING_LINE_RE = re.compile(r"^[ \t]*\*\*【[^\n]*】\*\*[ \t]*$")
_HEADING_FLAG_RE = re.compile(r"^[ \t]*(?:#{1,6}[ \t]+|#{2,6}(?=\S)|\*\*【)", re.MULTILINE)
_QUOTE_OPEN_RE = re.compile(r'（原文:[ \t　]*"')
_BRACKET_QUOTE_RE = re.compile(r"「[^」]*」|『[^』]*』")
_QUOTE_CLOSE_RE = re.compile(r'"[ \t　]*）')
_CITATION_START_RE = re.compile(r"\[S\d")
_BRACKET_RE = re.compile(r"\[([^\[\]\n]{1,200})\](?!\()")
_SHORT_ID_ITEM = r"S?\d+(?:\s*-\s*S?\d+)?"
_SHORT_ID_LIST_RE = re.compile(rf"S\d+(?:\s*-\s*S?\d+)?(?:\s*,\s*{_SHORT_ID_ITEM})*")
_SHORT_ID_ITEM_RE = re.compile(r"S?(\d+)(?:\s*-\s*S?(\d+))?")
_NOT_A_TITLE_RE = re.compile(r"[\d\s.,:/\-〜~年月日時分秒%円ドル億万兆]+")
_TERMINATOR_RE = re.compile(r"[。！？]+")
_POLITE_RE = re.compile(r"(ます|です|ました|でした|ません|ましょう|でしょう)$")
_SENTENCE_TAIL_RE = re.compile(r"[\s。！？」）)\"]+$")
_QUOTE_KEY_STRIP_RE = re.compile(r"\W")
_WHITESPACE_RE = re.compile(r"\s+")
_LATIN_RE = re.compile(r"[A-Za-z]")
_DIGIT_RE = re.compile(r"\d")
_TRAILING_PUNCT_RE = re.compile(r"[.。!?」\"')）]$")
_BRACKET_PAIRS = {"「": "」", "『": "』"}


@dataclass(frozen=True)
class SectionText:
    key: str
    body: str
    citation_count: int | None = None


@dataclass(frozen=True)
class Paragraph:
    """One blank-line-separated block of a section.

    ``raw`` is a substring of the section body (``body[start:end]`` when the
    offsets are known); ``text`` is ``raw`` without heading lines and bold
    markers; ``clean`` is the comparison form (no citations, quotes, spaces).
    ``block_index`` counts blocks within the section before any filtering;
    ``index`` is the position in the report-wide list.
    """

    section: str
    index: int
    block_index: int
    raw: str
    text: str
    clean: str
    start: int | None = None
    end: int | None = None

    @property
    def opening(self) -> str:
        return self.clean[:LEAD_CHARS]

    @property
    def comparable(self) -> bool:
        return len(self.clean) >= MIN_PARAGRAPH_CHARS


@dataclass(frozen=True)
class Sentence:
    index: int
    section: str
    block_index: int
    paragraph_index: int
    text: str
    clean: str


@dataclass(frozen=True)
class OpeningMatch:
    first: Paragraph
    second: Paragraph
    similarity: float


@dataclass(frozen=True)
class TopicEcho:
    paragraph: Paragraph
    containment: float


@dataclass(frozen=True)
class SentenceDuplicate:
    first: Sentence
    second: Sentence
    similarity: float


@dataclass(frozen=True)
class BoilerplateHit:
    phrase: str
    origin: BoilerplateOrigin
    in_final_sentence: bool


@dataclass(frozen=True)
class Citation:
    kind: CitationKind
    key: str


@dataclass(frozen=True)
class Quote:
    text: str
    complete: bool


@dataclass(frozen=True)
class _Span:
    start: int
    end: int


@dataclass(frozen=True)
class _QuoteSpan(_Span):
    text: str
    complete: bool


@dataclass(frozen=True)
class _CitationSpan(_Span):
    citations: tuple[Citation, ...]


def char_ngrams(text: str, n: int = NGRAM_SIZE) -> set[str]:
    return {text[i : i + n] for i in range(max(0, len(text) - n + 1))}


def jaccard(a: set[str], b: set[str]) -> float:
    if not a or not b:
        return 0.0
    return len(a & b) / len(a | b)


def split_sources_footer(body: str) -> tuple[str, bool]:
    match = _FOOTER_RE.search(body)
    if match is None:
        return body, False
    return body[: match.start()].rstrip(), True


def _quote_spans(text: str) -> list[_QuoteSpan]:
    """Quote annotations; a quote ends at its closing mark, the next line break or the next opener."""
    openers = list(_QUOTE_OPEN_RE.finditer(text))
    spans: list[_QuoteSpan] = []
    for i, opener in enumerate(openers):
        limit = len(text)
        newline = text.find("\n", opener.end())
        if newline != -1:
            limit = newline
        if i + 1 < len(openers):
            limit = min(limit, openers[i + 1].start())
        segment = text[opener.end() : limit]
        close = _QUOTE_CLOSE_RE.search(segment)
        if close is not None:
            spans.append(
                _QuoteSpan(opener.start(), opener.end() + close.end(), segment[: close.start()], complete=True)
            )
        else:
            citation = _CITATION_START_RE.search(segment)
            end = opener.end() + citation.start() if citation else limit
            spans.append(_QuoteSpan(opener.start(), end, text[opener.end() : end], complete=False))
    return spans


def strip_quotes(text: str) -> str:
    spans = _quote_spans(text)
    if not spans:
        return text
    parts: list[str] = []
    position = 0
    for span in spans:
        parts.append(text[position : span.start])
        position = span.end
    parts.append(text[position:])
    return "".join(parts)


def _classify_bracket(content: str) -> tuple[Citation, ...]:
    normalised = (
        unicodedata.normalize("NFKC", content)
        .replace("、", ",")
        .replace("−", "-")
        .replace("–", "-")
        .replace("〜", "-")
        .replace("~", "-")
    )
    normalised = normalised.strip()
    if _SHORT_ID_LIST_RE.fullmatch(normalised):
        citations: list[Citation] = []
        for item in normalised.split(","):
            match = _SHORT_ID_ITEM_RE.fullmatch(item.strip())
            if match is None:
                continue
            low = int(match.group(1))
            high = int(match.group(2)) if match.group(2) else low
            numbers = range(low, high + 1) if 0 <= high - low < CITATION_RANGE_MAX_SPAN else (low, high)
            citations.extend(Citation(kind="short_id", key=f"S{n}") for n in dict.fromkeys(numbers))
        return tuple(citations)
    if normalised.isdigit():
        if len(normalised) <= LEGACY_NUMERIC_MAX_DIGITS:
            return (Citation(kind="legacy", key=normalised),)
        return ()
    if len(normalised) >= LEGACY_TITLE_MIN_CHARS and not _NOT_A_TITLE_RE.fullmatch(normalised):
        return (Citation(kind="legacy", key=content.strip()),)
    return ()


def _citation_spans(text: str) -> list[_CitationSpan]:
    spans: list[_CitationSpan] = []
    for match in _BRACKET_RE.finditer(text):
        citations = _classify_bracket(match.group(1))
        if citations:
            spans.append(_CitationSpan(match.start(), match.end(), citations))
    return spans


def strip_citations(text: str) -> str:
    spans = _citation_spans(text)
    if not spans:
        return text
    parts: list[str] = []
    position = 0
    for span in spans:
        parts.append(text[position : span.start])
        position = span.end
    parts.append(text[position:])
    return "".join(parts)


def normalize_for_comparison(text: str) -> str:
    text = strip_citations(strip_quotes(text)).replace("**", "")
    return _WHITESPACE_RE.sub("", text)


def _is_heading_line(line: str) -> bool:
    return _MARKDOWN_HEADING_RE.match(line) is not None or _BOLD_HEADING_LINE_RE.match(line) is not None


def _display_text(raw: str) -> str:
    lines = [line for line in raw.split("\n") if not _is_heading_line(line)]
    return "\n".join(lines).replace("**", "").strip()


def _masked(line: str) -> str:
    """Replace quote annotations and 「」/『』 interiors so sentence terminators inside them are ignored."""
    chars = list(line)
    for span in _quote_spans(line):
        chars[span.start : span.end] = "x" * (span.end - span.start)
    masked = "".join(chars)
    i = 0
    while i < len(masked):
        opener = masked[i]
        closer = _BRACKET_PAIRS.get(opener)
        if closer is None:
            i += 1
            continue
        depth = 1
        j = i + 1
        while j < len(masked) and depth:
            if masked[j] == opener:
                depth += 1
            elif masked[j] == closer:
                depth -= 1
            j += 1
        if depth == 0:
            masked = masked[: i + 1] + "x" * (j - i - 2) + masked[j - 1 :]
            i = j
        else:
            i += 1
    return masked


def _sentence_spans(text: str) -> list[tuple[int, int]]:
    spans: list[tuple[int, int]] = []
    offset = 0
    for line in text.split("\n"):
        if not _is_heading_line(line):
            masked = _masked(line)
            position = 0
            boundaries = [m.end() for m in _TERMINATOR_RE.finditer(masked)]
            if not boundaries or boundaries[-1] != len(line):
                boundaries.append(len(line))
            for end in boundaries:
                piece = line[position:end]
                stripped = piece.strip()
                if stripped:
                    lead = len(piece) - len(piece.lstrip())
                    spans.append((offset + position + lead, offset + position + lead + len(stripped)))
                position = end
        offset += len(line) + 1
    return spans


def split_sentences(text: str) -> list[str]:
    return [text[start:end] for start, end in _sentence_spans(text)]


def make_paragraph(section: str, block_index: int, raw: str, *, index: int, start: int | None = None) -> Paragraph:
    text = _display_text(raw)
    return Paragraph(
        section=section,
        index=index,
        block_index=block_index,
        raw=raw,
        text=text,
        clean=normalize_for_comparison(text),
        start=start,
        end=None if start is None else start + len(raw),
    )


def split_paragraphs(sections: Sequence[SectionText]) -> list[Paragraph]:
    """Every non-empty block of every section, headings removed; ``comparable`` marks the long ones."""
    paragraphs: list[Paragraph] = []
    for section in sections:
        main, _ = split_sources_footer(section.body)
        block_index = 0
        position = 0
        bounds = [(m.start(), m.end()) for m in _BLOCK_SEPARATOR_RE.finditer(main)]
        segments = []
        for sep_start, sep_end in bounds:
            segments.append((position, sep_start))
            position = sep_end
        segments.append((position, len(main)))
        for seg_start, seg_end in segments:
            piece = main[seg_start:seg_end]
            raw = piece.strip()
            if not raw:
                continue
            start = seg_start + (len(piece) - len(piece.lstrip()))
            paragraph = make_paragraph(section.key, block_index, raw, index=len(paragraphs), start=start)
            block_index += 1
            if paragraph.text:
                paragraphs.append(paragraph)
    return paragraphs


def comparable_paragraphs(paragraphs: Sequence[Paragraph]) -> list[Paragraph]:
    return [p for p in paragraphs if p.comparable]


def split_report_sentences(paragraphs: Sequence[Paragraph]) -> list[Sentence]:
    """Sentences of comparable paragraphs that are long enough to compare."""
    sentences: list[Sentence] = []
    for paragraph in comparable_paragraphs(paragraphs):
        for text in split_sentences(paragraph.raw):
            clean = normalize_for_comparison(text)
            if len(clean) >= SENTENCE_MIN_CHARS:
                sentences.append(
                    Sentence(
                        index=len(sentences),
                        section=paragraph.section,
                        block_index=paragraph.block_index,
                        paragraph_index=paragraph.index,
                        text=text,
                        clean=clean,
                    )
                )
    return sentences


def prose_sentences(paragraphs: Sequence[Paragraph]) -> list[str]:
    """Sentences of any length with citations and quotes removed, excluding English-dominant ones."""
    out: list[str] = []
    for paragraph in paragraphs:
        for raw in split_sentences(paragraph.text):
            sentence = strip_citations(strip_quotes(raw)).strip()
            if sentence and len(_LATIN_RE.findall(sentence)) < ENGLISH_DOMINANT_SHARE * len(sentence):
                out.append(sentence)
    return out


def find_similar_openings(paragraphs: Sequence[Paragraph]) -> list[OpeningMatch]:
    """Every pair of comparable paragraphs whose openings reach the threshold, in document order."""
    candidates = comparable_paragraphs(paragraphs)
    grams = [char_ngrams(p.opening) for p in candidates]
    matches: list[OpeningMatch] = []
    for i, j in combinations(range(len(candidates)), 2):
        similarity = jaccard(grams[i], grams[j])
        if similarity >= OPENING_SIMILARITY_THRESHOLD:
            matches.append(OpeningMatch(first=candidates[i], second=candidates[j], similarity=similarity))
    return matches


def topic_echo_defined(request: str) -> bool:
    return len(_WHITESPACE_RE.sub("", request)) >= TOPIC_ECHO_MIN_REQUEST_CHARS


def find_topic_echoes(paragraphs: Sequence[Paragraph], request: str) -> list[TopicEcho]:
    """Paragraphs whose opening restates the request; undefined (empty) for a short request."""
    if not topic_echo_defined(request):
        return []
    request_grams = char_ngrams(_WHITESPACE_RE.sub("", request))
    echoes: list[TopicEcho] = []
    for paragraph in paragraphs:
        lead = char_ngrams(paragraph.opening)
        if not lead:
            continue
        containment = len(lead & request_grams) / len(lead)
        if containment >= TOPIC_ECHO_THRESHOLD:
            echoes.append(TopicEcho(paragraph=paragraph, containment=containment))
    return echoes


def find_duplicate_sentences(sentences: Sequence[Sentence], scope: SentenceScope) -> list[SentenceDuplicate]:
    grams = [char_ngrams(s.clean) for s in sentences]
    pairs: list[SentenceDuplicate] = []
    for i, j in combinations(range(len(sentences)), 2):
        first, second = sentences[i], sentences[j]
        if scope == "cross_section":
            if first.section == second.section:
                continue
        elif first.section != second.section or first.block_index == second.block_index:
            continue
        similarity = jaccard(grams[i], grams[j])
        if similarity >= SENTENCE_DUPLICATE_THRESHOLD:
            pairs.append(SentenceDuplicate(first=first, second=second, similarity=similarity))
    return pairs


def find_boilerplate(text: str) -> list[BoilerplateHit]:
    sentences = [normalize_for_comparison(s) for s in split_sentences(text)]
    sentences = [s for s in sentences if s]
    final = sentences[-1] if sentences else ""
    joined = "".join(sentences)
    lexicon: tuple[tuple[BoilerplateOrigin, tuple[str, ...]], ...] = (
        ("frequent", FREQUENT_BOILERPLATE_PHRASES),
        ("reviewed", REVIEWED_BOILERPLATE_PHRASES),
    )
    return [
        BoilerplateHit(phrase=phrase, origin=origin, in_final_sentence=phrase in final)
        for origin, phrases in lexicon
        for phrase in phrases
        if phrase in joined
    ]


def extract_citations(text: str) -> list[Citation]:
    """Citation markers outside 原文 quotes: ``[S1]``, ``[S1, S3]``, ``[S1-S3]`` and legacy forms."""
    return [c for span in _citation_spans(strip_quotes(text)) for c in span.citations]


def extract_quotes(text: str) -> list[Quote]:
    return [Quote(text=span.text, complete=span.complete) for span in _quote_spans(text)]


def is_truncated_quote(quote: Quote) -> bool:
    if not quote.complete:
        return True
    text = quote.text.strip()
    return len(text) >= TRUNCATED_QUOTE_MIN_CHARS and not _TRAILING_PUNCT_RE.search(text)


def quote_key(text: str) -> str:
    return _QUOTE_KEY_STRIP_RE.sub("", text.lower())[:QUOTE_KEY_CHARS]


def has_markdown_heading(body: str) -> bool:
    return _HEADING_FLAG_RE.search(body) is not None


def is_polite(sentence: str) -> bool:
    cleaned = strip_citations(strip_quotes(sentence)).strip()
    return _POLITE_RE.search(_SENTENCE_TAIL_RE.sub("", cleaned)) is not None


def find_refusal_markers(text: str) -> list[str]:
    return [m for m in REFUSAL_MARKERS if m in text]


def own_words(text: str) -> str:
    """The text without 「」 / 『』 interiors and 原文 annotations: what the writer says in its own voice."""
    return _BRACKET_QUOTE_RE.sub("", strip_quotes(text))


def find_self_reference_markers(text: str) -> list[str]:
    """Wording in which the model talks about itself or the task, outside 「」 quotes and 原文 annotations."""
    lowered = own_words(text).lower()
    return [m for m in SELF_REFERENCE_MARKERS if m.lower() in lowered]


def find_meta_markers(text: str) -> list[str]:
    lowered = text.lower()
    return [m for m in (*META_PATTERNS, *MEASUREMENT_META_MARKERS) if m.lower() in lowered]


def has_digit(sentence: str) -> bool:
    return _DIGIT_RE.search(sentence) is not None
