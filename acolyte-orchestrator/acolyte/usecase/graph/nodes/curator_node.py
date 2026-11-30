"""Curator node — relevance scoring and per-section evidence selection.

Candidate articles are scored by a cross-encoder on their title and the
search snippet the gatherer kept in state, each against exactly one query: the
request subject or, when the request yields none, the query of the first facet
that found it. At most ``rerank_max_candidates`` are scored; a second tranche of
the same size follows only when the first leaves fewer than
``min_relevant_evidence`` survivors. Candidates under the floor are dropped, and
each section keeps up to ``curator_max_evidence`` of the survivors, taking turns
across the facets that retrieved them. The language quota runs last, over the
survivors only. Non-article evidence has no text to
score and is not selected. Registers the SourceMap.
"""

from __future__ import annotations

import statistics
from typing import TYPE_CHECKING

import structlog

from acolyte.domain.article_text import truncate_at_sentence
from acolyte.domain.evidence_selection import RankedCandidate, select_across_facets
from acolyte.domain.language_quota import rebalance_by_language
from acolyte.domain.report_subject import derive_subject
from acolyte.domain.source_map import SourceMap
from acolyte.port.relevance_scorer import RelevanceScoringError

if TYPE_CHECKING:
    from acolyte.config.settings import Settings
    from acolyte.port.relevance_scorer import RelevanceScorerPort
    from acolyte.usecase.graph.state import ReportGenerationState

logger = structlog.get_logger(__name__)

# Surfaced via state["failure_code"] when scoring the candidates failed. Not
# in start_run_uc's circuit-breaker set: it clears when news-creator does.
RERANK_FAILED_FAILURE_CODE = "rerank_failed"

# A second tranche is the most that is scored when the first leaves too few survivors.
_MAX_TRANCHES = 2
_GLOBAL_SECTION = "_global"
_HYDE_FACET = "hyde"


class CuratorNode:
    def __init__(self, scorer: RelevanceScorerPort, settings: Settings) -> None:
        self._scorer = scorer
        self._settings = settings

    def _language_quota(
        self,
        section_role: str | None = None,
        report_type: str | None = None,
    ) -> dict[str, float]:
        return self._settings.get_language_quota(section_role, report_type)

    async def __call__(self, state: ReportGenerationState) -> dict:
        evidence = state.get("evidence", [])
        brief = state.get("brief") or state.get("scope") or {}
        outline = state.get("outline") or [{"key": _GLOBAL_SECTION, "title": _GLOBAL_SECTION}]
        topic = brief.get("topic", "")
        report_type = brief.get("report_type")
        if not isinstance(report_type, str):
            report_type = None

        section_keys = {section.get("key", "") for section in outline}
        articles = [
            item
            for item in evidence
            if item.get("type") == "article" and section_keys.intersection(item.get("section_keys", []))
        ]
        try:
            scored_articles, scores = await self._score(articles, outline, topic)
        except RelevanceScoringError as exc:
            logger.exception("curator_rerank_failed", error=str(exc), candidates=len(articles))
            return {"error": str(exc), "failure_code": RERANK_FAILED_FAILURE_CODE}

        floor = self._settings.rerank_score_floor
        scored: list[dict] = [{**item, "relevance_score": scores[item["id"]]} for item in scored_articles]
        unscored = len(articles) - len(scored)
        survivors = [item for item in scored if item["relevance_score"] >= floor]
        self._log_distribution(list(scores.values()), dropped=len(scored) - len(survivors), floor=floor)

        curated_by_section: dict[str, list[dict]] = {}
        for section in outline:
            section_key = section.get("key", "")
            section_role = section.get("role") or section.get("section_role") or section_key
            pool = [item for item in survivors if section_key in item.get("section_keys", [])]
            picked = select_across_facets(
                [
                    RankedCandidate(
                        id=item["id"],
                        score=item["relevance_score"],
                        lanes=_lanes(item, section_key),
                    )
                    for item in pool
                ],
                limit=self._settings.curator_max_evidence,
            )
            by_id = {item["id"]: item for item in pool}
            curated = [by_id[article_id] for article_id in picked]
            quota = self._language_quota(section_role, report_type)
            if quota:
                curated = rebalance_by_language(curated, pool, quota, score_key="relevance_score")
            curated_by_section[section_key] = curated

        seen_ids: set[str] = set()
        curated_flat: list[dict] = []
        for items in curated_by_section.values():
            for item in items:
                if item["id"] not in seen_ids:
                    seen_ids.add(item["id"])
                    curated_flat.append(item)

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

        relevant = len({item["id"] for item in survivors})
        logger.info(
            "Curator completed",
            sections_curated=len(curated_by_section),
            total_curated=len(curated_flat),
            relevant_evidence=relevant,
            scored_evidence=len(scored),
            unscored_evidence=unscored,
            source_map_size=len(source_map.all_entries()),
        )
        return {
            "curated_by_section": curated_by_section,
            "curated": curated_flat,
            "source_map": source_map.to_dict(),
            "relevant_evidence_count": relevant,
            "scored_evidence_count": len(scored),
            "unscored_evidence_count": unscored,
        }

    async def _score(
        self, articles: list[dict], outline: list[dict], topic: str
    ) -> tuple[list[dict], dict[str, float]]:
        """The articles that were scored, and the relevance score of each."""
        if not articles:
            return [], {}
        missing = sum(1 for item in articles if "snippet" not in item)
        if missing:
            raise RelevanceScoringError.stale_evidence(missing)
        floor = self._settings.rerank_score_floor
        remaining = articles
        scored: list[dict] = []
        scores: dict[str, float] = {}
        for _ in range(_MAX_TRANCHES):
            tranche = self._within_scoring_cap(remaining)
            await self._score_tranche(tranche, outline, topic, scores)
            scored.extend(tranche)
            taken = {item["id"] for item in tranche}
            remaining = [item for item in remaining if item["id"] not in taken]
            survivors = sum(1 for score in scores.values() if score >= floor)
            if survivors >= self._settings.min_relevant_evidence or not remaining:
                break
        if remaining:
            logger.info(
                "curator_candidates_unscored",
                unscored=len(remaining),
                scored=len(scored),
                cap=self._settings.rerank_max_candidates,
            )
        title_only = sum(1 for item in scored if not item["snippet"])
        if title_only:
            logger.info("curator_candidates_title_only", title_only=title_only, scored=len(scored))
        return scored, scores

    async def _score_tranche(
        self, candidates: list[dict], outline: list[dict], topic: str, scores: dict[str, float]
    ) -> None:
        for query, members in self._query_groups(candidates, outline, topic).items():
            texts = [self._candidate_text(candidates[index]) for index in members]
            results = await self._scorer.score(query, texts)
            if len(results) != len(members):
                raise RelevanceScoringError.count_mismatch(len(results), len(members))
            for index, result in zip(members, results, strict=True):
                scores[candidates[index]["id"]] = result

    def _within_scoring_cap(self, articles: list[dict]) -> list[dict]:
        """At most ``rerank_max_candidates`` articles, taken round-robin across facets in search-rank order."""
        cap = self._settings.rerank_max_candidates
        if len(articles) <= cap:
            return articles
        chosen = set(
            select_across_facets(
                [
                    RankedCandidate(id=item["id"], score=-rank, lanes=tuple(item.get("facet_ids", [])))
                    for rank, item in enumerate(articles)
                ],
                limit=cap,
            )
        )
        return [item for item in articles if item["id"] in chosen]

    def _query_groups(self, candidates: list[dict], outline: list[dict], topic: str) -> dict[str, list[int]]:
        """Query -> indexes of the candidates scored against it; every candidate is in exactly one group."""
        limit = self._settings.rerank_query_max_chars
        request = topic.strip()[:limit]
        subject = derive_subject(topic, max_chars=self._settings.subject_max_chars)[:limit]
        if subject:
            return {subject: list(range(len(candidates)))}
        facet_queries = _facet_queries(outline)
        groups: dict[str, list[int]] = {}
        for index, item in enumerate(candidates):
            query = _item_query(item, facet_queries)[:limit] if facet_queries else request
            if not query:
                raise RelevanceScoringError.empty_query()
            groups.setdefault(query, []).append(index)
        return groups

    def _candidate_text(self, item: dict) -> str:
        snippet = truncate_at_sentence(item["snippet"], max_chars=self._settings.rerank_candidate_max_chars)
        title = item.get("title", "")
        return f"{title}\n{snippet}" if snippet else title

    @staticmethod
    def _log_distribution(values: list[float], *, dropped: int, floor: float) -> None:
        if not values:
            return
        logger.info(
            "curator_relevance_scores",
            count=len(values),
            min=min(values),
            median=statistics.median(values),
            max=max(values),
            dropped=dropped,
            floor=floor,
        )


def _facet_queries(outline: list[dict]) -> dict[str, str]:
    """Facet id -> the query text the planner wrote for it."""
    queries: dict[str, str] = {}
    for section in outline:
        key = section.get("key", "")
        facets = section.get("query_facets") or [{"raw_query": q} for q in section.get("search_queries") or []]
        for index, facet in enumerate(facets):
            text = str(facet.get("raw_query") or "").strip()
            if text:
                queries[f"{key}#{index}"] = text
    return queries


def _item_query(item: dict, facet_queries: dict[str, str]) -> str:
    """Query of the first facet that found the item; a HyDE-only item uses the first facet query of the outline."""
    for facet_id in item.get("facet_ids", []):
        if facet_id in facet_queries:
            return facet_queries[facet_id]
    return next(iter(facet_queries.values()))


def _lanes(item: dict, section_key: str) -> tuple[str, ...]:
    """Facets of ``section_key`` that retrieved the item, plus the shared HyDE lane."""
    prefix = f"{section_key}#"
    return tuple(facet for facet in item.get("facet_ids", []) if facet.startswith(prefix) or facet == _HYDE_FACET) or (
        f"{prefix}?",
    )
