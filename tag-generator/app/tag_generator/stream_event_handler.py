"""Event handler for tag-generator Redis Streams consumer."""

import asyncio
import contextlib
import time
import uuid
from collections.abc import Callable
from datetime import UTC, datetime
from typing import TYPE_CHECKING

import structlog
from pydantic import ValidationError

from tag_generator.domain.models import TagExtractionResult
from tag_generator.handler.event_payload import TagGenerationRequestPayload
from tag_generator.stream_consumer import Event, EventHandler, StreamConsumer, is_reply_stream_key

if TYPE_CHECKING:
    from tag_generator.service import TagGeneratorService

logger = structlog.get_logger(__name__)

# Matches mq-hub MaxTagGenerationTimeoutMs (120_000 ms). No event metadata carries
# per-request timeout_ms today, so anything older is guaranteed abandoned.
_MAX_TAG_GENERATION_AGE_SECONDS = 120.0


def _event_created_at(event: Event) -> datetime | None:
    if event.created_at is not None:
        if event.created_at.tzinfo is None:
            return event.created_at.replace(tzinfo=UTC)
        return event.created_at
    head, sep, _ = event.message_id.partition("-")
    if sep and head.isdigit():
        with contextlib.suppress(ValueError, OverflowError, OSError):
            return datetime.fromtimestamp(int(head) / 1000, tz=UTC)
    return None


class _TagUpsertFailedError(RuntimeError):
    def __init__(self, article_id: str) -> None:
        super().__init__(f"tag upsert failed for article {article_id}")


class _ReplyConsumerNotConfiguredError(RuntimeError):
    def __init__(self) -> None:
        super().__init__("stream_consumer is not configured for reply publishing")


class _ReplyPublishFailedError(RuntimeError):
    def __init__(self, reply_to: str) -> None:
        super().__init__(f"reply publish failed for stream {reply_to}")


class TagGeneratorEventHandler(EventHandler):
    """Handles events for tag-generator service."""

    EVENT_TYPE_ARTICLE_CREATED = "ArticleCreated"
    EVENT_TYPE_TAG_GENERATION_REQUESTED = "TagGenerationRequested"

    def __init__(
        self,
        service: TagGeneratorService,
        stream_consumer: StreamConsumer | None = None,
        *,
        max_request_age_seconds: float = _MAX_TAG_GENERATION_AGE_SECONDS,
        now_fn: Callable[[], datetime] | None = None,
    ) -> None:
        self.service = service
        self.stream_consumer = stream_consumer
        self._max_request_age_seconds = max_request_age_seconds
        self._now_fn = now_fn or (lambda: datetime.now(tz=UTC))
        self.expired_requests_skipped = 0

    def _is_request_expired(self, event: Event) -> tuple[bool, float | None]:
        created_at = _event_created_at(event)
        if created_at is None:
            return False, None
        age_seconds = (self._now_fn() - created_at).total_seconds()
        return age_seconds > self._max_request_age_seconds, age_seconds

    async def handle_event(self, event: Event) -> None:
        """Handle a single event based on its type."""
        logger.info(
            "handling_event",
            event_id=event.event_id,
            event_type=event.event_type,
            message_id=event.message_id,
        )

        if event.event_type == self.EVENT_TYPE_ARTICLE_CREATED:
            await self._handle_article_created(event)
        elif event.event_type == self.EVENT_TYPE_TAG_GENERATION_REQUESTED:
            await self._handle_tag_generation_requested(event)
        else:
            logger.debug(
                "ignoring_unknown_event",
                event_type=event.event_type,
            )

    async def _handle_article_created(self, event: Event) -> None:
        """Process an ArticleCreated event."""
        article_id = event.payload.get("article_id")
        title = event.payload.get("title", "")

        if not article_id:
            logger.warning(
                "missing_article_id",
                event_id=event.event_id,
            )
            return

        logger.info(
            "processing_article_created",
            article_id=article_id,
            title=title[:50] if title else "",
        )

        feed_id = event.payload.get("feed_id", "")

        try:
            # Process article for tag generation
            # The service will fetch content from DB and generate tags
            await self._process_article(article_id, feed_id=feed_id)
        except Exception as e:
            logger.exception(
                "tag_generation_failed",
                article_id=article_id,
                error=str(e),
            )
            raise

    async def _process_article(self, article_id: str, *, feed_id: str = "") -> None:
        """Process a single article for tag generation.

        This delegates to the TagGeneratorService for the actual processing.
        Uses an executor to run the sync method without blocking the event loop.
        """
        loop = asyncio.get_running_loop()
        await loop.run_in_executor(
            None,
            self._process_article_sync,
            article_id,
            feed_id,
        )

    def _process_article_sync(self, article_id: str, feed_id: str = "") -> None:
        """Synchronous wrapper for processing an article.

        Runs the two steps of `TagGeneratorService._process_single_article`
        separately instead of calling it, because its single bool answer cannot
        say *which* step declined: an article with no extractable tags (short
        body, or one the sanitizer strips) and a failed UpsertArticleTags RPC
        both come back False. Raising on both re-ran the whole ML pipeline
        every reclaim interval and dead-lettered an article whose only fault was
        having nothing to tag -- the batch path has always treated an empty
        extraction as terminal (`max_empty_extraction_retries`).
        """
        # API mode: conn is None, backend handles everything
        article = self.service.article_fetcher.fetch_article_by_id(None, article_id)
        if not article:
            logger.warning(
                "article_not_found",
                article_id=article_id,
            )
            return

        if feed_id and not article.get("feed_id"):
            article["feed_id"] = feed_id

        # An extraction that raises is a broken run, not a verdict on the
        # article, so it propagates: _handle_article_created re-raises and
        # stream_consumer leaves the entry in the PEL for redelivery.
        outcome = self.service.tag_extractor.extract_tags_with_metrics(
            article.get("title", ""),
            article.get("content", ""),
        )
        extraction = TagExtractionResult.from_outcome(article_id, outcome)

        if extraction.is_empty:
            # Terminal: redelivering this costs a full inference and yields the
            # same nothing. Returning normally lets the consumer XACK.
            logger.info(
                "no_tags_extracted_for_article",
                article_id=article_id,
            )
            return

        result = self.service.tag_inserter.upsert_tags(
            None,
            article_id,
            extraction.tag_names,
            article.get("feed_id") or "",
        )
        if not result.get("success"):
            # Retryable: the tags exist, only persisting them failed. Raise so
            # the message stays in the PEL for XAUTOCLAIM redelivery / DLQ
            # instead of being silently dropped.
            raise _TagUpsertFailedError(article_id)

        logger.info(
            "article_processed_for_tags",
            article_id=article_id,
            tag_count=len(extraction.tags),
        )

    async def _handle_tag_generation_requested(self, event: Event) -> None:
        """Handle a synchronous tag generation request with reply.

        This processes tag generation inline (without database fetch)
        and publishes a reply to the reply_to stream.
        """
        reply_to = event.metadata.get("reply_to")
        correlation_id = event.metadata.get("correlation_id")

        if not reply_to:
            logger.warning(
                "missing_reply_to_in_tag_generation_request",
                event_id=event.event_id,
            )
            return

        if not is_reply_stream_key(reply_to):
            logger.warning(
                "invalid_reply_to_in_tag_generation_request",
                event_id=event.event_id,
                message_id=event.message_id,
                reply_to=str(reply_to)[:128],
            )
            return

        if not self.stream_consumer:
            logger.error(
                "stream_consumer_not_configured_for_reply",
                event_id=event.event_id,
            )
            raise _ReplyConsumerNotConfiguredError

        expired, age_seconds = self._is_request_expired(event)
        if expired:
            self.expired_requests_skipped += 1
            logger.warning(
                "tag_generation_request_expired",
                event_id=event.event_id,
                message_id=event.message_id,
                correlation_id=correlation_id,
                reply_to=reply_to,
                age_seconds=round(age_seconds, 3) if age_seconds is not None else None,
                max_age_seconds=self._max_request_age_seconds,
                expired_requests_skipped=self.expired_requests_skipped,
            )
            return

        # Validate payload with size limits
        try:
            validated = TagGenerationRequestPayload.model_validate(event.payload)
        except ValidationError as e:
            logger.warning(
                "invalid_tag_generation_payload",
                event_id=event.event_id,
                error=str(e),
            )
            await self._publish_reply(
                reply_to,
                correlation_id,
                {
                    "success": False,
                    "article_id": event.payload.get("article_id", ""),
                    "error_message": f"Invalid payload: {e}",
                    "inference_ms": 0,
                },
            )
            return

        article_id = validated.article_id
        title = validated.title
        content = validated.content
        feed_id = validated.feed_id

        logger.info(
            "processing_tag_generation_request",
            article_id=article_id,
            correlation_id=correlation_id,
            reply_to=reply_to,
            title_preview=title[:50] if title else "",
        )

        start_time = time.perf_counter()

        try:
            # Generate tags inline using title and content from the request
            tags, inference_ms = await self._generate_tags_inline(article_id, title, content, feed_id)
        except Exception as e:
            elapsed_ms = (time.perf_counter() - start_time) * 1000
            logger.exception(
                "tag_generation_request_failed",
                article_id=article_id,
                error=str(e),
                elapsed_ms=elapsed_ms,
            )
            # Publish error reply
            await self._publish_reply(
                reply_to,
                correlation_id,
                {
                    "success": False,
                    "article_id": article_id,
                    "error_message": str(e),
                    "inference_ms": elapsed_ms,
                },
            )
            return

        # Publish success reply
        await self._publish_reply(
            reply_to,
            correlation_id,
            {
                "success": True,
                "article_id": article_id,
                "tags": tags,
                "inference_ms": inference_ms,
            },
        )

    async def _generate_tags_inline(
        self, article_id: str, title: str, content: str, feed_id: str
    ) -> tuple[list[dict], float]:
        """Generate tags without database access.

        Returns:
            Tuple of (tags_list, inference_ms)
        """
        loop = asyncio.get_running_loop()

        def generate_sync() -> tuple[list[dict], float]:
            start = time.perf_counter()

            # Use tag extractor directly
            outcome = self.service.tag_extractor.extract_tags_with_metrics(title, content)

            inference_ms = (time.perf_counter() - start) * 1000

            # Convert tags to list of dicts with ID and confidence
            tags = []
            for tag_name in outcome.tags:
                confidence = outcome.tag_confidences.get(tag_name, 0.5)
                tags.append(
                    {
                        "id": str(uuid.uuid4()),
                        "name": tag_name,
                        "confidence": confidence,
                    }
                )

            return tags, inference_ms

        return await loop.run_in_executor(None, generate_sync)

    async def _publish_reply(
        self,
        reply_to: str,
        correlation_id: str | None,
        payload: dict,
    ) -> None:
        """Publish a reply event to the reply stream."""
        if not self.stream_consumer:
            logger.error("cannot_publish_reply_no_consumer")
            raise _ReplyConsumerNotConfiguredError

        event_data = {
            "event_id": str(uuid.uuid4()),
            "event_type": "TagGenerationCompleted",
            "payload": payload,
            "metadata": {"correlation_id": correlation_id or ""},
        }

        message_id = await self.stream_consumer.publish_reply(reply_to, event_data)
        if not message_id:
            raise _ReplyPublishFailedError(reply_to)

        logger.info(
            "tag_generation_reply_published",
            reply_to=reply_to,
            correlation_id=correlation_id,
            success=payload.get("success", False),
        )
