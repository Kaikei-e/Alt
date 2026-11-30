"""Best-revision bookkeeping shared by the critic (which records it) and the finalizer (which reads it)."""

from __future__ import annotations

from collections.abc import Mapping, Sequence
from dataclasses import dataclass, field
from typing import TYPE_CHECKING, Any

if TYPE_CHECKING:
    from acolyte.usecase.graph.state import SectionCitationDict


@dataclass(frozen=True)
class BestSections:
    """Best body per section with the findings it had and the claims it was built from."""

    sections: dict[str, str] = field(default_factory=dict)
    metrics: dict[str, dict] = field(default_factory=dict)
    citations: dict[str, list[SectionCitationDict]] = field(default_factory=dict)

    @classmethod
    def empty(cls) -> BestSections:
        return cls()

    @classmethod
    def from_state(cls, state: Mapping[str, Any]) -> BestSections:
        return cls(
            sections=dict(state.get("best_sections", {})),
            metrics={k: dict(v) for k, v in dict(state.get("best_section_metrics", {})).items()},
            citations=dict(state.get("best_section_citations", {})),
        )

    def to_state(self) -> dict:
        return {
            "best_sections": self.sections,
            "best_section_metrics": self.metrics,
            "best_section_citations": self.citations,
        }

    def update(
        self,
        section_key: str,
        body: str,
        findings: int,
        citations: list[SectionCitationDict],
        claim_ids: Sequence[str],
    ) -> BestSections:
        """Record ``body`` unless the kept entry has fewer findings.

        An entry built from a different claim set (a claim was dropped since) is stale and goes first. Equal
        findings prefer the latest body.
        """
        current = sorted(claim_ids)
        sections, metrics, cites = dict(self.sections), dict(self.metrics), dict(self.citations)
        existing = metrics.get(section_key)
        if existing is not None and existing.get("claim_ids", current) != current:
            for store in (sections, metrics, cites):
                store.pop(section_key, None)
            existing = None
        if body and (existing is None or findings <= existing["blocking_count"]):
            sections[section_key] = body
            metrics[section_key] = {"blocking_count": findings, "char_len": len(body), "claim_ids": current}
            cites[section_key] = list(citations)
        return BestSections(sections, metrics, cites)


def select_final_sections(
    sections: dict[str, str],
    section_citations: dict[str, list[SectionCitationDict]],
    best_sections: dict[str, str],
    best_citations: dict[str, list[SectionCitationDict]],
) -> tuple[dict[str, str], dict[str, list[SectionCitationDict]]]:
    """Bodies and citations that would be persisted: the best revision of each section when one was recorded."""
    final = dict(sections)
    citations = dict(section_citations)
    for key, latest in sections.items():
        best = best_sections.get(key)
        if not best:
            continue
        if key in best_citations:
            citations[key] = best_citations[key]
        elif best != latest:
            citations[key] = []
        final[key] = best
    return final, citations
