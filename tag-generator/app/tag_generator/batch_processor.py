"""Batch processing logic for tag generation."""

import gc
from collections import OrderedDict
from typing import TYPE_CHECKING, Any, cast

import structlog

from tag_generator.exceptions import BatchProcessingError, ModelLoadError

logger = structlog.get_logger(__name__)

# Cap process-local poison-pill tracking to avoid unbounded growth.
_EMPTY_EXTRACTION_COUNTS_MAX = 10_000


class _BatchFailedError(BatchProcessingError):
    def __init__(self, failed_count: int) -> None:
        super().__init__(f"Batch processing failed for {failed_count} articles")


if TYPE_CHECKING:
    from tag_generator.cascade import CascadeController
    from tag_generator.config import TagGeneratorConfig
    from tag_generator.cursor_manager import CursorManager
    from tag_generator.ports import ArticleFetcherPort, TagExtractorPort, TagInserterPort


class BatchProcessor:
    """Handles batch processing of articles for tag generation."""

    def __init__(  # noqa: PLR0913, PLR0917 - dependency-injected collaborators
        self,
        config: TagGeneratorConfig,
        article_fetcher: ArticleFetcherPort,
        tag_extractor: TagExtractorPort,
        tag_inserter: TagInserterPort,
        cascade_controller: CascadeController,
        cursor_manager: CursorManager,
    ) -> None:
        """Initialize batch processor with dependencies."""
        self.config = config
        self.article_fetcher = article_fetcher
        self.tag_extractor = tag_extractor
        self.tag_inserter = tag_inserter
        self.cascade_controller = cascade_controller
        self.cursor_manager = cursor_manager

        # Backfill state management
        self.backfill_completed: bool = False
        self.consecutive_empty_backfill_fetches: int = 0
        self.max_empty_backfill_fetches: int = 3  # Consider backfill complete after 3 empty fetches

        # Process-local empty-extraction tracking (poison pill defence).
        # article_id -> consecutive empty-extraction count.
        # Bounded LRU: oldest entries evicted when over capacity.
        self._empty_extraction_counts: OrderedDict[str, int] = OrderedDict()
        self._empty_extraction_counts_max = _EMPTY_EXTRACTION_COUNTS_MAX

    def _record_empty_extraction(self, article_id: str) -> int:
        """Increment empty-extraction count for article_id; enforce LRU cap."""
        count = self._empty_extraction_counts.get(article_id, 0) + 1
        if article_id in self._empty_extraction_counts:
            self._empty_extraction_counts.move_to_end(article_id)
        self._empty_extraction_counts[article_id] = count
        while len(self._empty_extraction_counts) > self._empty_extraction_counts_max:
            self._empty_extraction_counts.popitem(last=False)
        return count

    def _cleanup_memory(self) -> None:
        """Explicit memory cleanup to prevent accumulation."""
        if self.config.enable_gc_collection:
            gc.collect()

    def _page_past_poison_pills(self, conn: object, articles: list[dict[str, Any]]) -> list[dict[str, Any]]:
        """When all articles on the current page are known poison pills,
        paginate to the next page using backward keyset pagination.

        Preserves first-page semantics: the newest articles are always
        checked first. Only pages forward when the entire page is blocked.
        """
        max_retries = self.config.max_empty_extraction_retries
        max_pages = 5  # Safety bound to prevent infinite pagination

        for _ in range(max_pages):
            # Check if any article on this page is processable
            has_processable = any(self._empty_extraction_counts.get(a["id"], 0) < max_retries for a in articles)
            if has_processable:
                return articles

            # All articles on this page are poison-pilled — get cursor
            # from the last article and fetch the next page
            last = articles[-1]
            last_created_at = (
                last["created_at"] if isinstance(last["created_at"], str) else last["created_at"].isoformat()
            )

            logger.info(
                "All articles on page are poison-pilled, fetching next page",
                skipped=len(articles),
                cursor=last_created_at,
            )

            next_page = self.article_fetcher.fetch_articles(
                conn,
                last_created_at,
                last["id"],
            )
            if not next_page:
                return articles  # No more pages — return what we have

            articles = articles + next_page

        return articles

    def _filter_poison_pilled_articles(self, articles: list[dict[str, Any]]) -> tuple[list[dict[str, Any]], int]:
        max_retries = self.config.max_empty_extraction_retries
        filtered: list[dict[str, Any]] = []
        skipped = 0
        for article in articles:
            if self._empty_extraction_counts.get(article["id"], 0) >= max_retries:
                skipped += 1
                continue
            filtered.append(article)
        if skipped:
            logger.info(
                "Skipped articles after repeated empty extraction",
                skipped_articles=skipped,
                threshold=max_retries,
            )
        return filtered, skipped

    def _handle_empty_extraction(self, article_id: str) -> None:
        max_retries = self.config.max_empty_extraction_retries
        count = self._record_empty_extraction(article_id)
        if count == max_retries:
            logger.warning(
                "Article reached empty-extraction skip threshold",
                article_id=article_id,
                failure_count=count,
                threshold=max_retries,
            )

    def _extract_batch_tag_payloads(
        self,
        articles: list[dict[str, Any]],
        batch_stats: dict[str, int],
    ) -> list[dict[str, Any]]:
        article_tags_batch: list[dict[str, Any]] = []
        cascade_refine_requests = 0

        for i, article in enumerate(articles):
            try:
                article_id = article["id"]
                outcome = self.tag_extractor.extract_tags_with_metrics(article["title"], article["content"])
                if not outcome.tags:
                    self._handle_empty_extraction(article_id)
                    continue

                self._empty_extraction_counts.pop(article_id, None)
                decision = self.cascade_controller.evaluate(outcome)
                if decision.needs_refine:
                    cascade_refine_requests += 1

                article_tags_batch.append(
                    {
                        "article_id": article_id,
                        "feed_id": article.get("feed_id", ""),
                        "tags": outcome.tags,
                        "tag_confidences": outcome.tag_confidences,
                        "cascade": decision.as_dict(),
                    }
                )
                logger.debug("Cascade decision recorded", article_id=article_id, **decision.as_dict())
                if (i + 1) % self.config.progress_log_interval == 0:
                    logger.debug("Extracted tags progress", completed=i + 1, total=len(articles))
                if (i + 1) % self.config.memory_cleanup_interval == 0:
                    self._cleanup_memory()
            except ModelLoadError:
                raise
            except Exception as e:
                article_id = article.get("id", "unknown")
                logger.exception("Error extracting tags for article", article_id=article_id, error=str(e))
                if "id" in article:
                    self._handle_empty_extraction(article["id"])
                batch_stats["failed"] += 1

        logger.info(
            "Prepared batch with cascade metrics",
            batch_articles=len(article_tags_batch),
            refine_candidates=cascade_refine_requests,
        )
        return article_tags_batch

    def _upsert_batch_tags(
        self,
        conn: object,
        articles: list[dict[str, Any]],
        article_tags_batch: list[dict[str, Any]],
        batch_stats: dict[str, int],
    ) -> None:
        logger.info("Upserting tags via API", article_count=len(article_tags_batch))
        result = self.tag_inserter.batch_upsert_tags_no_commit(conn, article_tags_batch)
        batch_stats["successful"] = result.get("processed_articles", 0)
        batch_stats["failed"] += result.get("failed_articles", 0)
        batch_stats["skipped"] = batch_stats.get("skipped", 0) + result.get("skipped_articles", 0)
        batch_stats["total_processed"] = len(articles)
        skipped_reasons = result.get("skipped_reasons")
        if skipped_reasons:
            logger.info(
                "Batch upsert skipped articles",
                skipped_articles=result.get("skipped_articles", 0),
                skipped_reasons=skipped_reasons,
            )

        if result.get("success"):
            logger.info("Successfully batch processed articles", successful=batch_stats["successful"])
            return
        logger.warning("Batch processing completed with failures", failed=batch_stats["failed"])
        if batch_stats["failed"] > 0:
            raise _BatchFailedError(batch_stats["failed"])

    def process_articles_as_batch(self, conn: object, articles: list[dict[str, Any]]) -> dict[str, Any]:
        """
        Process multiple articles as a single batch transaction.

        Args:
            conn: Database connection (unused in API mode, kept for interface compatibility)
            articles: List of articles to process

        Returns:
            Dictionary with batch processing results
        """
        batch_stats: dict[str, int] = {
            "total_processed": 0,
            "successful": 0,
            "failed": 0,
            "skipped": 0,
        }

        articles, skipped_articles = self._filter_poison_pilled_articles(articles)
        batch_stats["skipped"] = skipped_articles

        article_tags_batch = self._extract_batch_tag_payloads(articles, batch_stats)

        if article_tags_batch:
            try:
                self._upsert_batch_tags(conn, articles, article_tags_batch, batch_stats)
            except Exception as e:
                logger.exception("Batch upsert failed", error=str(e))
                batch_stats["failed"] = len(articles)
                batch_stats["total_processed"] = len(articles)
                raise
        else:
            logger.warning("No articles with tags to process")
            batch_stats["total_processed"] = len(articles)

        return batch_stats

    def process_article_batch_forward(
        self, conn: object, cursor_manager: CursorManager, _from_backfill: bool = False
    ) -> dict[str, Any]:
        """Process articles newer than the current forward cursor.
        If no new articles are found and backfill is not completed, fall back to backfill processing.

        Args:
            conn: Connection (unused in API mode, kept for interface compatibility)
            cursor_manager: Cursor manager for position tracking
            _from_backfill: Internal flag to prevent recursive call back to backfill
        """
        start_created_at, start_id = cursor_manager.get_forward_cursor_position(conn)

        batch_stats = {
            "total_processed": 0,
            "successful": 0,
            "failed": 0,
            "last_created_at": start_created_at,
            "last_id": start_id,
            "has_more_pending": False,
        }

        articles = self.article_fetcher.fetch_new_articles(conn, start_created_at, start_id, self.config.batch_limit)

        batch_stats["has_more_pending"] = len(articles) >= self.config.batch_limit

        if not articles:
            logger.info("No new articles found for forward processing")
            # If backfill is not completed and not called from backfill, fall back to backfill processing
            if not self.backfill_completed and not _from_backfill:
                logger.info("Backfill not completed, falling back to backfill processing")
                return self.process_article_batch_backfill(conn, cursor_manager)
            if _from_backfill:
                logger.debug("Called from backfill, skipping backfill fallback to prevent recursion")
            return batch_stats

        # Head-of-line blocking mitigation: if all first-page articles are
        # poison-pilled, paginate to next pages using the last article's cursor
        # to find processable articles.  first-page semantics is preserved —
        # the newest untagged articles are always checked first.
        articles = self._page_past_poison_pills(conn, articles)

        batch_stats = self.process_articles_as_batch(conn, articles)

        last_article = articles[-1]
        latest_created_at = (
            last_article["created_at"]
            if isinstance(last_article["created_at"], str)
            else last_article["created_at"].isoformat()
        )

        batch_stats["last_created_at"] = latest_created_at
        batch_stats["last_id"] = last_article["id"]
        batch_stats["has_more_pending"] = len(articles) >= self.config.batch_limit

        if cast(int, batch_stats.get("successful", 0)) > 0:
            cursor_manager.update_forward_cursor_position(latest_created_at, last_article["id"])
            cursor_manager.update_cursor_position(latest_created_at, last_article["id"])
        else:
            logger.warning(
                "Forward batch had no successful articles",
                skipped=batch_stats.get("skipped", 0),
                failed=batch_stats.get("failed", 0),
                fetched=len(articles),
            )

        return batch_stats

    def _try_hybrid_forward_batch(
        self, conn: object, cursor_manager: CursorManager
    ) -> tuple[int, dict[str, Any] | None]:
        if not (cursor_manager.forward_cursor_created_at and cursor_manager.forward_cursor_id):
            return 0, None
        try:
            forward_stats = self.process_article_batch_forward(conn, cursor_manager, _from_backfill=True)
            new_articles_processed = cast(int, forward_stats.get("successful", 0))
            if new_articles_processed > 0:
                logger.info(
                    "Hybrid mode: processed new articles before backfill",
                    new_articles_processed=new_articles_processed,
                )
                if cast(int, forward_stats.get("total_processed", 0)) >= self.config.batch_limit:
                    return new_articles_processed, forward_stats
        except ModelLoadError:
            raise
        except Exception as exc:  # noqa: BLE001 - hybrid forward-batch failure must not abort backfill
            logger.warning("Hybrid mode: failed to process new articles, continuing with backfill", error=str(exc))
            return 0, None
        return new_articles_processed, None

    def _collect_backfill_articles(
        self, conn: object, last_created_at: str, last_id: str
    ) -> tuple[list[dict[str, Any]], str, str]:
        articles_to_process: list[dict[str, Any]] = []
        while len(articles_to_process) < int(self.config.batch_limit):
            try:
                articles = self.article_fetcher.fetch_articles(conn, last_created_at, last_id)
                if not articles:
                    self.consecutive_empty_backfill_fetches += 1
                    logger.info("No articles found with cursor pagination")
                    if (
                        self.consecutive_empty_backfill_fetches >= self.max_empty_backfill_fetches
                        and not self.backfill_completed
                    ):
                        logger.info("Backfill completed: no more articles found in consecutive fetches")
                        self.backfill_completed = True
                    logger.info(
                        "No more articles found. Collected articles for batch processing",
                        collected=len(articles_to_process),
                    )
                    break

                logger.debug("Fetched articles", article_count=len(articles))
                self.consecutive_empty_backfill_fetches = 0

                for article in articles:
                    if len(articles_to_process) >= self.config.batch_limit:
                        logger.info("Reached batch limit", batch_limit=self.config.batch_limit)
                        break
                    articles_to_process.append(article)
                    last_created_at = (
                        article["created_at"]
                        if isinstance(article["created_at"], str)
                        else article["created_at"].isoformat()
                    )
                    last_id = article["id"]

                if len(articles_to_process) >= self.config.batch_limit:
                    break
            except Exception as e:
                logger.exception("Error during article collection", error=str(e))
                break
        return articles_to_process, last_created_at, last_id

    def _advance_cursors_after_backfill(
        self,
        cursor_manager: CursorManager,
        articles_to_process: list[dict[str, Any]],
        batch_stats: dict[str, Any],
        last_created_at: str,
        last_id: str,
    ) -> None:
        total_processed = cast(int, batch_stats.get("total_processed", 0))
        failed = cast(int, batch_stats.get("failed", 0))
        successful = cast(int, batch_stats.get("successful", 0))
        skipped = cast(int, batch_stats.get("skipped", 0))

        if (total_processed > 0 or skipped > 0) and failed == 0:
            cursor_manager.update_cursor_position(last_created_at, last_id)
            newest_article = articles_to_process[0]
            newest_created_at = (
                newest_article["created_at"]
                if isinstance(newest_article["created_at"], str)
                else newest_article["created_at"].isoformat()
            )
            cursor_manager.update_forward_cursor_position(newest_created_at, newest_article["id"])
            logger.info(
                "Cursor advanced",
                total_processed=total_processed,
                successful=successful,
                position=last_created_at,
                last_id=last_id,
            )
        elif failed > 0:
            logger.warning("Batch had processing errors", failed=failed)

    def process_article_batch_backfill(self, conn: object, cursor_manager: CursorManager) -> dict[str, Any]:
        """
        Process a batch of articles for tag generation using true batch processing.
        In hybrid mode, checks for new articles first, then processes backfill.

        Args:
            conn: Connection (unused in API mode, kept for interface compatibility)
            cursor_manager: Cursor manager for position tracking

        Returns:
            Dictionary with batch processing results
        """
        new_articles_processed, early_stats = self._try_hybrid_forward_batch(conn, cursor_manager)
        if early_stats is not None:
            return early_stats

        last_created_at, last_id = cursor_manager.get_initial_cursor_position()

        batch_stats: dict[str, Any] = {
            "total_processed": 0,
            "successful": 0,
            "failed": 0,
            "last_created_at": last_created_at,
            "last_id": last_id,
            "has_more_pending": False,
        }

        try:
            untagged_count = self.article_fetcher.count_untagged_articles(conn)
            if untagged_count == 0:
                logger.info("No untagged articles available; skipping backfill batch")
                if new_articles_processed > 0:
                    return {
                        "total_processed": new_articles_processed,
                        "successful": new_articles_processed,
                        "failed": 0,
                        "has_more_pending": False,
                    }
                return batch_stats
        except Exception as exc:  # noqa: BLE001 - diagnostic untagged-count failure must not abort backfill
            logger.warning("Could not count untagged articles before backfill", error=str(exc))

        articles_to_process, last_created_at, last_id = self._collect_backfill_articles(conn, last_created_at, last_id)

        if articles_to_process:
            logger.info("Processing batch", article_count=len(articles_to_process))
            batch_stats = self.process_articles_as_batch(conn, articles_to_process)
            batch_stats["last_created_at"] = last_created_at
            batch_stats["last_id"] = last_id
            batch_stats["has_more_pending"] = len(articles_to_process) >= self.config.batch_limit
            self._advance_cursors_after_backfill(
                cursor_manager, articles_to_process, batch_stats, last_created_at, last_id
            )
        elif new_articles_processed > 0:
            batch_stats["total_processed"] = new_articles_processed
            batch_stats["successful"] = new_articles_processed
            batch_stats["failed"] = 0
            return batch_stats

        return batch_stats

    def process_article_batch(self, conn: object, cursor_manager: CursorManager) -> dict[str, Any]:
        """Choose processing strategy based on tagging state and backfill completion."""
        # If backfill is completed, prioritize forward processing
        if self.backfill_completed:
            return self.process_article_batch_forward(conn, cursor_manager)

        # If backfill is not completed, do backfill processing
        # This will also check for new articles in hybrid mode
        return self.process_article_batch_backfill(conn, cursor_manager)

    def _extract_regeneration_payloads(
        self,
        articles: list[dict[str, Any]],
        batch_stats: dict[str, Any],
    ) -> list[dict[str, Any]]:
        article_tags_batch: list[dict[str, Any]] = []
        cascade_refine_requests = 0

        for i, article in enumerate(articles):
            try:
                article_id = article["id"]
                outcome = self.tag_extractor.extract_tags_with_metrics(article["title"], article["content"])
                if not outcome.tags:
                    logger.debug("No tags extracted for article during regeneration", article_id=article_id)
                    continue

                decision = self.cascade_controller.evaluate(outcome)
                if decision.needs_refine:
                    cascade_refine_requests += 1

                article_tags_batch.append(
                    {
                        "article_id": article_id,
                        "feed_id": article.get("feed_id", ""),
                        "tags": outcome.tags,
                        "tag_confidences": outcome.tag_confidences,
                        "cascade": decision.as_dict(),
                        "old_avg_confidence": article.get("avg_confidence"),
                        "new_confidence": outcome.confidence,
                    }
                )
                logger.debug(
                    "Regeneration cascade decision recorded",
                    article_id=article_id,
                    old_confidence=article.get("avg_confidence"),
                    new_confidence=outcome.confidence,
                    **decision.as_dict(),
                )
                if (i + 1) % self.config.progress_log_interval == 0:
                    logger.debug("Regenerated tags progress", completed=i + 1, total=len(articles))
                if (i + 1) % self.config.memory_cleanup_interval == 0:
                    self._cleanup_memory()
            except ModelLoadError:
                raise
            except Exception as e:
                logger.exception(
                    "Error extracting tags for article during regeneration",
                    article_id=article.get("id", "unknown"),
                    error=str(e),
                )
                batch_stats["failed"] += 1

        logger.info(
            "Prepared regeneration batch with cascade metrics",
            batch_articles=len(article_tags_batch),
            refine_candidates=cascade_refine_requests,
        )
        return article_tags_batch

    def _upsert_regeneration_tags(
        self,
        conn: object,
        articles: list[dict[str, Any]],
        article_tags_batch: list[dict[str, Any]],
        batch_stats: dict[str, Any],
    ) -> None:
        try:
            logger.info("Upserting regenerated tags", article_count=len(article_tags_batch))
            result = self.tag_inserter.batch_upsert_tags_with_comparison(conn, article_tags_batch)
            batch_stats["successful"] = result.get("processed_articles", 0)
            batch_stats["failed"] += result.get("failed_articles", 0)
            batch_stats["skipped"] = batch_stats.get("skipped", 0) + result.get("skipped_articles", 0)
            batch_stats["total_processed"] = len(articles)
            skipped_reasons = result.get("skipped_reasons")
            if skipped_reasons:
                logger.info(
                    "Regeneration batch upsert skipped articles",
                    skipped_articles=result.get("skipped_articles", 0),
                    skipped_reasons=skipped_reasons,
                )
            batch_stats["skipped_lower_confidence"] = result.get("skipped_lower_confidence", 0)
            batch_stats["updated_higher_confidence"] = result.get("updated_higher_confidence", 0)

            if result.get("success"):
                logger.info(
                    "Successfully regenerated tags",
                    processed=batch_stats["successful"],
                    updated=batch_stats.get("updated_higher_confidence", 0),
                    skipped=batch_stats.get("skipped_lower_confidence", 0),
                )
            else:
                logger.warning("Regeneration batch completed with failures", failed=batch_stats["failed"])
        except Exception as e:
            logger.exception("Regeneration batch upsert failed", error=str(e))
            batch_stats["failed"] = len(articles)
            batch_stats["total_processed"] = len(articles)
            batch_stats["error"] = str(e)

    def process_regeneration_batch(
        self,
        conn: object,
        confidence_threshold: float = 0.5,
    ) -> dict[str, Any]:
        """
        Process a batch of low-confidence articles for tag regeneration.

        This method fetches articles with average tag confidence below the threshold
        and regenerates their tags. Tags are only updated when the new confidence
        is higher than the existing one.

        Args:
            conn: Connection (unused in API mode, kept for interface compatibility)
            confidence_threshold: Maximum average confidence to include (default: 0.5)

        Returns:
            Dictionary with batch processing results including regeneration stats
        """
        batch_stats: dict[str, Any] = {
            "total_processed": 0,
            "successful": 0,
            "failed": 0,
            "regeneration_mode": True,
            "confidence_threshold": confidence_threshold,
        }

        try:
            articles = self.article_fetcher.fetch_low_confidence_articles(
                conn,
                confidence_threshold=confidence_threshold,
                limit=self.config.batch_limit,
            )
        except Exception as e:
            logger.exception("Failed to fetch low-confidence articles", error=str(e))
            batch_stats["failed"] = 1
            batch_stats["error"] = str(e)
            return batch_stats

        if not articles:
            logger.info("No low-confidence articles found for regeneration", threshold=confidence_threshold)
            return batch_stats

        logger.info("Processing regeneration batch", article_count=len(articles), threshold=confidence_threshold)
        article_tags_batch = self._extract_regeneration_payloads(articles, batch_stats)

        if article_tags_batch:
            self._upsert_regeneration_tags(conn, articles, article_tags_batch, batch_stats)
        else:
            logger.warning("No articles with regenerated tags to process")
            batch_stats["total_processed"] = len(articles)

        return batch_stats
