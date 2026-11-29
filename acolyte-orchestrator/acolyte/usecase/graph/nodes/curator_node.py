"""Curator node — per-section evidence ranking and filtering.

For each section in the outline, filters evidence by section_key tag
and curates to max_evidence items. Uses LLM for sections exceeding
the limit. Outputs both curated_by_section and backward-compat curated.
"""

from __future__ import annotations

import json
from typing import TYPE_CHECKING

import structlog

from acolyte.domain.language_quota import rebalance_by_language
from acolyte.domain.prompt_safety import escape_xml_delimiters, neutralize_evidence_line
from acolyte.domain.source_map import SourceMap
from acolyte.port.llm_provider import LLMMode

if TYPE_CHECKING:
    from acolyte.config.settings import Settings
    from acolyte.port.llm_provider import LLMProviderPort
    from acolyte.usecase.graph.state import ReportGenerationState

logger = structlog.get_logger(__name__)

CURATOR_PROMPT = """You are an evidence curator. Given these evidence items, select the top {limit} most relevant for a report section about: {topic} — {section_title}

Evidence:
{evidence}

Return a JSON array of the selected item IDs in order of relevance.
"""


class CuratorNode:
    def __init__(
        self,
        llm: LLMProviderPort,
        *,
        max_evidence: int = 10,
        settings: Settings | None = None,
    ) -> None:
        self._llm = llm
        self._max_evidence = max_evidence
        self._settings = settings

    def _language_quota(
        self,
        section_role: str | None = None,
        report_type: str | None = None,
    ) -> dict[str, float]:
        if self._settings is None:
            return {}
        return self._settings.get_language_quota(section_role, report_type)

    async def __call__(self, state: ReportGenerationState) -> dict:
        evidence = state.get("evidence", [])
        brief = state.get("brief") or state.get("scope") or {}
        outline = state.get("outline", [])
        topic = brief.get("topic", "")
        report_type = brief.get("report_type")
        if not isinstance(report_type, str):
            report_type = None

        # Per-section curation
        curated_by_section: dict[str, list[dict]] = {}

        for section in outline:
            section_key = section.get("key", "")
            section_title = section.get("title", section_key)
            section_role = section.get("role") or section.get("section_role") or section_key

            # Filter evidence tagged for this section
            section_evidence = [e for e in evidence if section_key in e.get("section_keys", [])]

            if len(section_evidence) <= self._max_evidence:
                curated = section_evidence
            else:
                # LLM curation for sections exceeding limit
                curated = await self._curate_with_llm(section_evidence, topic, str(section_title or section_key))

            quota = self._language_quota(section_role, report_type)
            if quota:
                curated = rebalance_by_language(curated, section_evidence, quota)
            curated_by_section[section_key] = curated

        # Backward compat: flatten curated_by_section into a deduplicated curated list
        seen_ids: set[str] = set()
        curated_flat: list[dict] = []
        for items in curated_by_section.values():
            for item in items:
                item_id = item.get("id", "")
                if item_id not in seen_ids:
                    seen_ids.add(item_id)
                    curated_flat.append(item)

        # If no outline-based curation happened, fall back to global curation
        if not curated_by_section and evidence:
            curated_flat = evidence if len(evidence) <= self._max_evidence else evidence[: self._max_evidence]

        # Build source map from all curated evidence
        source_map = SourceMap()
        for item in curated_flat:
            source_map.register(
                source_id=item.get("id", ""),
                title=item.get("title", ""),
                publisher=item.get("publisher", ""),
                url=item.get("url", ""),
                source_type=item.get("type", "article"),
                language=item.get("language") or "und",
                published_at=item.get("published_at"),
            )

        logger.info(
            "Curator completed",
            sections_curated=len(curated_by_section),
            total_curated=len(curated_flat),
            source_map_size=len(source_map.all_entries()),
        )
        return {"curated_by_section": curated_by_section, "curated": curated_flat, "source_map": source_map.to_dict()}

    async def _curate_with_llm(self, section_evidence: list[dict], topic: str, section_title: str) -> list[dict]:
        """Use LLM to select top evidence items for a section.

        The evidence is attacker-controlled RSS content, but ``json.dumps``
        already escapes every newline and quote, so it lands on a single
        ASCII line and cannot forge the prompt's ``Evidence:`` block. No
        extra neutralisation (``domain.prompt_safety``) is needed here.
        """
        prompt = CURATOR_PROMPT.format(
            limit=self._max_evidence,
            topic=neutralize_evidence_line(topic),
            section_title=neutralize_evidence_line(section_title),
            evidence=escape_xml_delimiters(json.dumps(section_evidence[:30])),
        )
        response = await self._llm.generate(prompt, mode=LLMMode.STRUCTURED)

        try:
            selected_ids = json.loads(response.text)
            by_id = {e.get("id"): e for e in section_evidence}
            # Small models echo back every candidate they were shown, so the
            # cap has to hold on the success path too — otherwise the whole
            # section pool floods hydrate/compress/quote_selector. Walk the
            # model's order (the prompt asks for relevance order) so the
            # truncation keeps its top picks, not the pool's head.
            selected: list[dict] = []
            seen: set[str] = set()
            for selected_id in selected_ids:
                item = by_id.get(selected_id)
                if item is None or selected_id in seen:
                    continue
                seen.add(selected_id)
                selected.append(item)
                if len(selected) >= self._max_evidence:
                    break
        except (json.JSONDecodeError, TypeError):  # fmt: skip
            return section_evidence[: self._max_evidence]
        return selected
