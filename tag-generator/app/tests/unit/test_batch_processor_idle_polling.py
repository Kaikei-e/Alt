"""How many times one cycle reads the untagged list, against an in-memory backlog."""

from typing import Any
from unittest.mock import MagicMock

from tag_generator.batch_processor import BatchProcessor
from tag_generator.config import TagGeneratorConfig
from tag_generator.cursor_manager import CursorManager


class _Backlog:
    """ListUntaggedArticles over a list: newest first, keyset cursor, tagged articles drop out."""

    def __init__(self, articles: list[dict[str, Any]]) -> None:
        self._articles = sorted(articles, key=lambda a: a["created_at"], reverse=True)
        self.tagged: list[str] = []
        self.reads = 0

    def _page(self, before: str, limit: int) -> list[dict[str, Any]]:
        self.reads += 1
        untagged = [a for a in self._articles if a["id"] not in self.tagged and a["created_at"] < before]
        return untagged[:limit]

    def fetch_new_articles(
        self, _conn: object, _created_at: str, _last_id: str, custom_batch_size: int | None = None
    ) -> list[dict[str, Any]]:
        return self._page("9999", custom_batch_size or 75)

    def fetch_articles(
        self, _conn: object, last_created_at: str, _last_id: str, custom_batch_size: int | None = None
    ) -> list[dict[str, Any]]:
        return self._page(last_created_at, custom_batch_size or 75)

    def count_untagged_articles(self, _conn: object) -> int:
        self.reads += 1
        return len(self._articles) - len(self.tagged)

    def batch_upsert_tags_no_commit(self, _conn: object, batch: list[dict[str, Any]]) -> dict[str, Any]:
        self.tagged.extend(item["article_id"] for item in batch)
        return {"success": True, "processed_articles": len(batch), "failed_articles": 0, "errors": []}


def _articles(count: int, *, taggable: bool = True) -> list[dict[str, Any]]:
    return [
        {
            "id": f"art-{i}",
            "title": "taggable" if taggable else "nothing to extract",
            "content": "synthetic body",
            # Over a year old, so the cursor manager restarts from now every cycle, as in production.
            "created_at": f"2024-12-{i + 1:02d}T00:00:00Z",
            "feed_id": "feed-1",
        }
        for i in range(count)
    ]


def _processor(backlog: _Backlog, batch_limit: int) -> tuple[BatchProcessor, CursorManager]:
    extractor = MagicMock()
    extractor.extract_tags_with_metrics.side_effect = lambda title, _content: MagicMock(
        tags=["tag"] if title == "taggable" else [], tag_confidences={"tag": 0.9}
    )
    cursors = CursorManager()
    processor = BatchProcessor(
        config=TagGeneratorConfig(batch_limit=batch_limit, max_empty_extraction_retries=3),
        article_fetcher=backlog,  # ty: ignore[invalid-argument-type]
        tag_extractor=extractor,
        tag_inserter=backlog,  # ty: ignore[invalid-argument-type]
        cascade_controller=MagicMock(),
        cursor_manager=cursors,
    )
    return processor, cursors


def test_cycle_with_only_untaggable_articles_reads_the_list_once() -> None:
    backlog = _Backlog(_articles(12, taggable=False))
    processor, cursors = _processor(backlog, batch_limit=75)
    for _ in range(5):
        processor.process_article_batch(None, cursors)

    backlog.reads = 0
    stats = processor.process_article_batch(None, cursors)

    assert backlog.reads == 1
    assert stats["skipped"] == 12  # noqa: PLR2004 - the whole backlog
    assert stats["has_more_pending"] is False


def test_cycle_with_nothing_untagged_reads_the_list_once() -> None:
    backlog = _Backlog(_articles(2))
    processor, cursors = _processor(backlog, batch_limit=75)
    processor.process_article_batch(None, cursors)
    assert sorted(backlog.tagged) == ["art-0", "art-1"]

    backlog.reads = 0
    stats = processor.process_article_batch(None, cursors)

    assert backlog.reads == 1
    assert stats["total_processed"] == 0


def test_backlog_larger_than_a_page_is_still_drained() -> None:
    backlog = _Backlog(_articles(20))
    processor, cursors = _processor(backlog, batch_limit=3)

    for _ in range(10):
        processor.process_article_batch(None, cursors)

    assert len(backlog.tagged) == 20  # noqa: PLR2004 - the whole backlog


def test_page_full_of_untaggable_articles_does_not_hide_older_ones() -> None:
    untaggable = _articles(4, taggable=False)
    for article in untaggable:
        article["id"] = f"stuck-{article['id']}"
        article["created_at"] = article["created_at"].replace("2024-12", "2025-01")
    backlog = _Backlog(untaggable + _articles(2))
    processor, cursors = _processor(backlog, batch_limit=4)

    for _ in range(5):
        processor.process_article_batch(None, cursors)

    assert sorted(backlog.tagged) == ["art-0", "art-1"]
