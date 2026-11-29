"""Hydrator node — reads full article text from alt-data-hub for curated evidence.

Only hydrates article-type evidence (not recaps).
Outputs hydrated_evidence: dict[article_id, body_text]. An article whose text
cannot be read is removed from the evidence rather than replaced by its search
snippet.
"""

from __future__ import annotations

import asyncio
from typing import TYPE_CHECKING
from uuid import UUID

import structlog

from acolyte.domain.article_text import html_to_text, truncate_at_sentence
from acolyte.domain.prompt_safety import escape_xml_delimiters
from acolyte.port.article_content import ArticleContentError

if TYPE_CHECKING:
    from acolyte.port.article_content import ArticleContentPort
    from acolyte.usecase.graph.state import ReportGenerationState

logger = structlog.get_logger(__name__)


def _article_ids(items: list[dict]) -> list[str]:
    return [item["id"] for item in items if item.get("type") == "article"]


def _without(items: list[dict], dropped: set[str]) -> list[dict]:
    return [item for item in items if not (item.get("type") == "article" and item.get("id") in dropped)]


class HydratorNode:
    def __init__(self, article_content: ArticleContentPort, *, max_body_chars: int, concurrency: int) -> None:
        self._article_content = article_content
        self._max_body_chars = max_body_chars
        self._concurrency = concurrency

    async def __call__(self, state: ReportGenerationState) -> dict:
        curated_by_section = state.get("curated_by_section")
        curated = state.get("curated", [])

        if curated_by_section:
            ordered = [aid for items in curated_by_section.values() for aid in _article_ids(items)]
        else:
            ordered = _article_ids(curated)
        article_ids = list(dict.fromkeys(ordered))

        if not article_ids:
            return {"hydrated_evidence": {}}

        user_id = state.get("user_id")
        if not isinstance(user_id, UUID):
            msg = "user_id UUID is required in pipeline state to read article content"
            raise TypeError(msg)

        semaphore = asyncio.Semaphore(self._concurrency)

        async def fetch(article_id: str) -> tuple[str, str | None]:
            async with semaphore:
                try:
                    content = await self._article_content.fetch_content(article_id, user_id)
                except ArticleContentError as exc:
                    logger.error("article_hydrate_failed", article_id=article_id, reason=str(exc))  # noqa: TRY400 — expected upstream failure, no traceback needed
                    return article_id, None
            full_text = html_to_text(content.body)
            if not full_text:
                logger.error(
                    "article_hydrate_failed",
                    article_id=article_id,
                    reason="extracted text is empty",
                    raw_chars=len(content.body),
                )
                return article_id, None
            text = truncate_at_sentence(full_text, max_chars=self._max_body_chars)
            if len(text) < len(full_text):
                logger.info(
                    "article_body_truncated",
                    article_id=article_id,
                    original_chars=len(full_text),
                    kept_chars=len(text),
                )
            return article_id, escape_xml_delimiters(text)

        results = await asyncio.gather(*(fetch(aid) for aid in article_ids))
        hydrated = {aid: body for aid, body in results if body is not None}

        logger.info("Hydrator completed", requested=len(article_ids), hydrated=len(hydrated))

        if not hydrated:
            # Leave the curated lists untouched so hydration_guard fails the run
            # with the evidence it was asked to read still visible.
            return {"hydrated_evidence": {}}

        dropped = set(article_ids) - set(hydrated)
        result: dict = {"hydrated_evidence": hydrated}
        if dropped:
            result["curated"] = _without(curated, dropped)
            if curated_by_section:
                result["curated_by_section"] = {k: _without(v, dropped) for k, v in curated_by_section.items()}
        return result
