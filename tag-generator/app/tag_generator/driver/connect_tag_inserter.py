"""Connect-RPC implementation of TagInserterPort.

Replaces BackendAPITagInserter with typed protobuf messages instead of
manual dict[str, Any] construction.
"""

from __future__ import annotations

from typing import Any

import structlog
from connectrpc.errors import ConnectError

from tag_generator.gen.proto.services.datahub.v1 import datahub_pb2
from tag_generator.gen.proto.services.datahub.v1.datahub_connect import (
    DataHubServiceClientSync,
)
from tag_inserter.upsert_tags import BatchResult

logger = structlog.get_logger(__name__)

_TIMEOUT_MS = 30000


class ConnectTagInserter:
    """Upserts tags via typed Connect-RPC client."""

    def __init__(
        self,
        client: DataHubServiceClientSync,
        auth_headers: dict[str, str],
    ) -> None:
        self.client = client
        self.auth_headers = auth_headers

    def upsert_tags(
        self,
        conn: object,
        article_id: str,
        tags: list[str],
        feed_id: str,
        tag_confidences: dict[str, float] | None = None,
    ) -> dict[str, Any]:
        """Upsert tags for a single article via UpsertArticleTags RPC."""
        tag_items = [
            datahub_pb2.TagItem(
                name=tag,
                confidence=tag_confidences.get(tag, 0.5) if tag_confidences else 0.5,
            )
            for tag in tags
        ]

        req = datahub_pb2.UpsertArticleTagsRequest(
            article_id=article_id,
            feed_id=feed_id,
            tags=tag_items,
        )

        try:
            resp = self.client.upsert_article_tags(
                req,
                headers=self.auth_headers,
                timeout_ms=_TIMEOUT_MS,
            )
        except ConnectError as e:
            logger.exception("UpsertArticleTags failed", article_id=article_id, error=str(e))
            return {"success": False, "error": str(e)}
        else:
            return {
                "success": resp.success,
                "upserted_count": resp.upserted_count,
            }

    def batch_upsert_tags_no_commit(self, conn: object, article_tags: list[dict[str, Any]]) -> BatchResult:
        """Batch upsert tags via BatchUpsertArticleTags RPC."""
        items: list[datahub_pb2.UpsertArticleTagsRequest] = []
        skipped_reasons: dict[str, int] = {}

        for entry in article_tags:
            article_id = entry.get("article_id", "")
            feed_id = entry.get("feed_id", "")
            tags = entry.get("tags", [])
            tag_confidences = entry.get("tag_confidences", {})

            if not feed_id:
                skipped_reasons["missing_feed_id"] = skipped_reasons.get("missing_feed_id", 0) + 1
                continue
            if not tags:
                skipped_reasons["empty_tags"] = skipped_reasons.get("empty_tags", 0) + 1
                continue

            tag_items = [
                datahub_pb2.TagItem(
                    name=tag,
                    confidence=tag_confidences.get(tag, 0.5) if tag_confidences else 0.5,
                )
                for tag in tags
            ]

            items.append(
                datahub_pb2.UpsertArticleTagsRequest(
                    article_id=article_id,
                    feed_id=feed_id,
                    tags=tag_items,
                )
            )

        skipped_count = sum(skipped_reasons.values())
        if skipped_count > 0:
            logger.info(
                "Skipping articles in batch tag upsert",
                skipped_articles=skipped_count,
                skipped_reasons=skipped_reasons,
            )

        if not items:
            return BatchResult(
                success=True,
                processed_articles=0,
                failed_articles=0,
                skipped_articles=skipped_count,
                skipped_reasons=skipped_reasons,
                errors=[],
                message=f"All {skipped_count} article(s) skipped" if skipped_count else None,
            )

        req = datahub_pb2.BatchUpsertArticleTagsRequest(items=items)

        try:
            resp = self.client.batch_upsert_article_tags(
                req,
                headers=self.auth_headers,
                timeout_ms=_TIMEOUT_MS,
            )
            # Server runs the batch in one transaction and reports total_upserted as a
            # tag count, not an article count, so map success directly to sent articles.
            if resp.success:
                processed = len(items)
                failed = 0
                errors: list[str] = []
            else:
                processed = 0
                failed = len(items)
                errors = [f"{failed} article(s) not upserted"]
            return BatchResult(
                success=resp.success,
                processed_articles=processed,
                failed_articles=failed,
                skipped_articles=skipped_count,
                skipped_reasons=skipped_reasons,
                errors=errors,
                message=None,
            )
        except ConnectError as e:
            logger.exception("BatchUpsertArticleTags failed", error=str(e))
            return BatchResult(
                success=False,
                processed_articles=0,
                failed_articles=len(items),
                skipped_articles=skipped_count,
                skipped_reasons=skipped_reasons,
                errors=[str(e)],
                message=str(e),
            )

    def batch_upsert_tags_with_comparison(self, conn: object, article_tags: list[dict[str, Any]]) -> BatchResult:
        """Batch upsert with comparison — delegates to batch_upsert_tags_no_commit in API mode."""
        return self.batch_upsert_tags_no_commit(conn, article_tags)
