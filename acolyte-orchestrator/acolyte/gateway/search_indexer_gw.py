"""Search-indexer gateway — EvidenceProviderPort implementation via search-indexer REST API.

Uses GET /v1/search?q={query}&limit={limit} — the search-indexer's own REST endpoint.

Response schema: {query: str, hits: [{id, title, content, tags, score, published_at}]}
Note: search-indexer does NOT return url.
score is Meilisearch _rankingScore (0.0-1.0).

The cropped content of each hit travels on the ArticleHit as its snippet; the
article text itself is read from alt-data-hub for the curated top-N.
"""

from __future__ import annotations

from typing import TYPE_CHECKING
from uuid import UUID

import httpx
import structlog

from acolyte.port.evidence_provider import (
    ArticleHit,
    EvidenceProviderError,
    EvidenceStatusError,
)

if TYPE_CHECKING:
    from datetime import datetime

    from acolyte.config.settings import Settings

from acolyte.infra.user_identity import get_acting_user_jwt

logger = structlog.get_logger(__name__)

# Cap the query string logged at INFO so HyDE-generated hypothetical passages
# (hundreds of chars of synthetic topic content) do not flood observability
# pipelines. Full query is still sent to the search-indexer over mTLS.
_LOG_QUERY_MAX_CHARS = 120


class SearchIndexerGateway:
    """Evidence retrieval via search-indexer REST API."""

    def __init__(self, http_client: httpx.AsyncClient, settings: Settings) -> None:
        self._client = http_client
        self._base_url = settings.search_indexer_url

    async def search_articles(
        self,
        query: str,
        *,
        user_id: UUID,
        limit: int = 20,
        published_after: datetime | None = None,
        published_before: datetime | None = None,
    ) -> list[ArticleHit]:
        """Search articles via GET /v1/search.

        Returns ArticleHits carrying the search snippet.
        Authentication is established at the TLS transport layer (mTLS) and verified via JWT.
        """
        if not isinstance(user_id, UUID):
            msg = "user_id must be a UUID for article search"
            raise TypeError(msg)

        params: dict[str, str | int] = {
            "q": query,
            "limit": limit,
            "user_id": str(user_id),
        }
        if published_after is not None:
            params["published_after"] = published_after.isoformat()
        if published_before is not None:
            params["published_before"] = published_before.isoformat()

        headers = {}
        token = get_acting_user_jwt()
        if token:
            headers["x-alt-backend-token"] = token

        try:
            resp = await self._client.get(
                f"{self._base_url}/v1/search",
                params=params,
                headers=headers,
            )
            resp.raise_for_status()
        except httpx.HTTPStatusError as exc:
            raise EvidenceStatusError(exc.response.status_code, exc.response.text) from exc
        except httpx.HTTPError as exc:
            raise EvidenceProviderError(exc) from exc

        data = resp.json()

        hits = []
        for hit in data.get("hits", []):
            article_id = str(hit.get("id", ""))

            content = hit.get("content", "")
            if not content:
                logger.warning("search_articles_empty_content", article_id=article_id)

            hits.append(
                ArticleHit(
                    article_id=article_id,
                    title=hit.get("title", ""),
                    tags=hit.get("tags"),
                    score=float(hit.get("score", 0.0)),
                    language=str(hit.get("language") or "und"),
                    published_at=hit.get("published_at"),
                    snippet=content,
                )
            )

        logger.info(
            "search_articles",
            query=query[:_LOG_QUERY_MAX_CHARS],
            query_full_len=len(query),
            hits=len(hits),
        )
        return hits
