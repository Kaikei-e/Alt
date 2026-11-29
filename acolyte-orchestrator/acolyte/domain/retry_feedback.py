"""Instruction a rejected paragraph's retry carries: a fixed description of the violation, never the rejected text."""

from __future__ import annotations

from acolyte.domain.citation_format import MISSING_CITATION_MARKER

EMPTY_RESPONSE = "empty_response"
SELF_REFERENCE = "self_reference"
FORMAT_VIOLATION = "citation_format_violation"

_SELF_REFERENCE = "前回の出力は執筆できない旨や依頼への言及だった。根拠の引用に書かれた事実だけを、本文として書くこと。"
_EMPTY = "前回の出力は空だった。根拠の引用に書かれた事実から、本文を書くこと。"
_NO_MARKER = "前回の出力には出典の印がなかった。根拠となる事実を述べた文に [S1] の形式で出典を付けること。"
_FORMAT_BASE = "前回の出力は書式の検証で棄却された（{detail}）。出典は [S1] の形式だけで記し、本文だけを書くこと。"
_FORMAT_DETAILS = {
    "inline_title_in_brackets": "角括弧に記事の題名などを書いていた",
    "bare_url": "URL を本文に書いていた",
    "unknown_citation_id": "与えられた出典にない番号を使っていた",
    "prompt_structure_in_body": "指示文やタグを本文に写していた",
}
_FORMAT_FALLBACK = "書式が規則に合わなかった"


def retry_instruction(reason: str) -> str:
    if reason == EMPTY_RESPONSE:
        return _EMPTY
    if reason == MISSING_CITATION_MARKER:
        return _NO_MARKER
    if reason.startswith(f"{SELF_REFERENCE}:"):
        return _SELF_REFERENCE
    code = reason.removeprefix(f"{FORMAT_VIOLATION}: ").split(":", maxsplit=1)[0].strip()
    return _FORMAT_BASE.format(detail=_FORMAT_DETAILS.get(code, _FORMAT_FALLBACK))
