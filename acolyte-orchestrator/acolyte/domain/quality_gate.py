"""Content gate: sections that must never be persisted as a report version."""

from __future__ import annotations

from collections.abc import Mapping
from dataclasses import dataclass
from typing import Literal

from acolyte.domain.report_quality import extract_citations

GateCode = Literal["empty_body", "missing_citations"]

_DEFAULT_CITATION_REQUIRED_ROLES = frozenset({"analysis"})


@dataclass(frozen=True)
class GateFailure:
    section: str
    code: GateCode


def visible_citation_count(body: str) -> int:
    """Distinct ``[Sn]`` markers actually present in the text; stored citation records are not evidence of one."""
    return len({c.key for c in extract_citations(body) if c.kind == "short_id"})


def evaluate_quality_gate(
    bodies: Mapping[str, str],
    citation_counts: Mapping[str, int],
    roles: Mapping[str, str],
    *,
    citation_required_roles: frozenset[str] = _DEFAULT_CITATION_REQUIRED_ROLES,
) -> list[GateFailure]:
    """Failures for every section in ``roles`` that is empty or lacks required citations."""
    failures: list[GateFailure] = []
    for key, role in roles.items():
        body = bodies.get(key, "")
        if not body.strip():
            failures.append(GateFailure(key, "empty_body"))
        elif role in citation_required_roles and citation_counts.get(key, 0) == 0:
            failures.append(GateFailure(key, "missing_citations"))
    return failures
