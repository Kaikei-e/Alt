"""Normalise the （原文: "…"）annotation the writer adds after a foreign-language gist."""

from __future__ import annotations

import re

_ANNOTATION_RE = re.compile(r"[（(]原文[:：]\s*[\"“「『]([^\"”」』\n]*)[\"”」』]\s*[）)]")


def _cut_at_word_boundary(text: str, max_chars: int) -> str:
    if len(text) <= max_chars:
        return text
    window = text[: max_chars + 1]
    boundary = window.rfind(" ")
    cut = window[:boundary] if boundary >= max_chars // 2 else text[:max_chars]
    return f"{cut.rstrip()}…"


def normalize_original_annotations(body: str, *, max_chars: int) -> str:
    """Rewrite every 原文 annotation in the canonical form, cut to ``max_chars``."""
    return _ANNOTATION_RE.sub(
        lambda m: f'（原文: "{_cut_at_word_boundary(m.group(1).strip(), max_chars)}"）',
        body,
    )
