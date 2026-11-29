"""Test helper: complete a fake model's body with the ``[Sn]`` markers its prompt makes valid."""

from __future__ import annotations

import re

_EVIDENCE_IDS_RE = re.compile(r"<evidence_ids>([^<]*)</evidence_ids>")


def with_markers(prompt: str, text: str) -> str:
    if "<source_claims>" in prompt:
        block = prompt.split("<source_claims>")[1].split("</source_claims>", maxsplit=1)[0]
        return text + "".join(dict.fromkeys(re.findall(r"\[S\d+\]", block)))
    found = _EVIDENCE_IDS_RE.search(prompt)
    if found:
        return text + "".join(f"[{i.strip()}]" for i in found.group(1).split(",") if i.strip())
    return text
