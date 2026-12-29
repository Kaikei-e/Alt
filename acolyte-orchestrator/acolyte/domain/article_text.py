"""HTML to plain text for article bodies stored as raw HTML."""

from __future__ import annotations

import html as html_lib
import re
from html.parser import HTMLParser

from acolyte.domain.compressed_evidence import split_sentences

_BLOCK_TAGS = frozenset(
    {
        "p", "div", "br", "li", "ul", "ol", "tr", "table", "section", "article", "header", "footer",
        "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "hr", "figure", "figcaption",
        "caption", "dl", "main", "nav", "aside", "details", "summary",
    }
)  # fmt: skip
_CELL_TAGS = frozenset({"td", "th", "dt", "dd"})
_SKIPPED_TAGS = frozenset({"script", "style", "noscript", "template"})
_INLINE_SPACE = re.compile(r"[ \t\r\f\v 　]+")
_REAL_TAG = re.compile(r"<[A-Za-z]")
_ENCODED_TAG = re.compile(r"&lt;[A-Za-z]")
_WORD_CHAR = re.compile(r"\w")


class _TextExtractor(HTMLParser):
    def __init__(self) -> None:
        super().__init__(convert_charrefs=True)
        self._parts: list[str] = []
        self._linked_parts: set[int] = set()
        self._link_start: int | None = None
        self._skip_depth = 0

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        if tag == "a":
            self._link_start = len(self._parts) if any(name == "href" for name, _ in attrs) else None
        elif tag in _SKIPPED_TAGS:
            self._skip_depth += 1
        elif tag in _BLOCK_TAGS:
            self._parts.append("\n")
        elif tag in _CELL_TAGS:
            self._parts.append(" ")

    def handle_endtag(self, tag: str) -> None:
        if tag == "a":
            if self._link_start is not None:
                self._linked_parts.update(range(self._link_start, len(self._parts)))
            self._link_start = None
        elif tag in _SKIPPED_TAGS:
            self._skip_depth = max(0, self._skip_depth - 1)
        elif tag in _BLOCK_TAGS:
            self._parts.append("\n")
        elif tag in _CELL_TAGS:
            self._parts.append(" ")

    def handle_data(self, data: str) -> None:
        if self._skip_depth == 0:
            self._parts.append(data)

    def text(self) -> str:
        """Join the parts, leaving out lines whose every word belongs to a link (related articles, ads)."""
        outside_links = "".join(
            "\n" * part.count("\n") if index in self._linked_parts else part for index, part in enumerate(self._parts)
        )
        lines = zip("".join(self._parts).split("\n"), outside_links.split("\n"), strict=True)
        return "\n".join(line for line, own in lines if line == own or _WORD_CHAR.search(own))


def _convert(html: str) -> str:
    extractor = _TextExtractor()
    extractor.feed(html)
    extractor.close()
    lines = (_INLINE_SPACE.sub(" ", line).strip() for line in extractor.text().split("\n"))
    return "\n".join(line for line in lines if line)


def html_to_text(html: str) -> str:
    """Strip markup and keep block boundaries as line breaks.

    A body with no real tag but entity-encoded ones is encoded HTML as a whole
    and is unescaped once first. Otherwise tags are never re-parsed; only
    entities that survive (double encoding) are decoded.
    """
    if not _REAL_TAG.search(html) and _ENCODED_TAG.search(html):
        html = html_lib.unescape(html)
    return html_lib.unescape(_convert(html))


def truncate_at_sentence(text: str, *, max_chars: int) -> str:
    """Cap text at the last whole sentence within max_chars (hard cut when none fits)."""
    if len(text) <= max_chars:
        return text
    end = max(
        (offset + len(sentence) for sentence, offset in split_sentences(text) if offset + len(sentence) <= max_chars),
        default=0,
    )
    return text[:end] if end else text[:max_chars]
