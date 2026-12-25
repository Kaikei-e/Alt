"""Unit tests for stream event handler."""

from datetime import UTC, datetime
from unittest.mock import AsyncMock, MagicMock, patch

import pytest

from tag_generator.stream_consumer import Event
from tag_generator.stream_event_handler import TagGeneratorEventHandler

# mq-hub names the reply stream ReplyStreamPrefix + uuid.New().String().
REPLY_TO = "alt:replies:tags:0f8e3c1a-5b2d-4c7e-9a10-3d4f5e6a7b8c"


@pytest.fixture
def mock_service() -> MagicMock:
    """Create a mock TagGeneratorService."""
    service = MagicMock()
    # Mock tag_extractor
    service.tag_extractor = MagicMock()
    outcome = MagicMock()
    outcome.tags = ["technology", "testing"]
    outcome.tag_confidences = {"technology": 0.95, "testing": 0.85}
    service.tag_extractor.extract_tags_with_metrics.return_value = outcome
    return service


@pytest.fixture
def mock_stream_consumer() -> MagicMock:
    """Create a mock StreamConsumer."""
    consumer = MagicMock()
    consumer.publish_reply = AsyncMock(return_value="msg-123")
    return consumer


@pytest.fixture
def handler(mock_service: MagicMock, mock_stream_consumer: MagicMock) -> TagGeneratorEventHandler:
    """Create handler with mocks."""
    return TagGeneratorEventHandler(mock_service, mock_stream_consumer)


@pytest.fixture
def tag_generation_request_event() -> Event:
    """Create a TagGenerationRequested event."""
    return Event(
        message_id="msg-1",
        event_id="evt-1",
        event_type="TagGenerationRequested",
        source="mq-hub",
        created_at=datetime.now(tz=UTC),
        payload={
            "article_id": "article-123",
            "title": "Test Article Title",
            "content": "This is the content of the test article.",
            "feed_id": "feed-456",
        },
        metadata={
            "correlation_id": "corr-123",
            "reply_to": REPLY_TO,
        },
    )


class TestTagGeneratorEventHandler:
    """Tests for TagGeneratorEventHandler."""

    @pytest.mark.anyio
    async def test_handle_event_routes_tag_generation_requested(
        self, handler: TagGeneratorEventHandler, tag_generation_request_event: Event
    ) -> None:
        """Test that TagGenerationRequested events are routed correctly."""
        with patch.object(handler, "_handle_tag_generation_requested", new_callable=AsyncMock) as mock_handle:
            await handler.handle_event(tag_generation_request_event)
            mock_handle.assert_called_once_with(tag_generation_request_event)

    @pytest.mark.anyio
    async def test_handle_tag_generation_requested_success(
        self,
        handler: TagGeneratorEventHandler,
        mock_service: MagicMock,
        mock_stream_consumer: MagicMock,
        tag_generation_request_event: Event,
    ) -> None:
        """Test successful tag generation with reply."""
        await handler._handle_tag_generation_requested(tag_generation_request_event)

        # Verify tag extraction was called
        mock_service.tag_extractor.extract_tags_with_metrics.assert_called_once_with(
            "Test Article Title",
            "This is the content of the test article.",
        )

        # Verify reply was published
        mock_stream_consumer.publish_reply.assert_called_once()
        call_args = mock_stream_consumer.publish_reply.call_args

        assert call_args[0][0] == REPLY_TO

        event_data = call_args[0][1]
        assert event_data["event_type"] == "TagGenerationCompleted"
        assert event_data["payload"]["success"] is True
        assert event_data["payload"]["article_id"] == "article-123"
        expected_tags = mock_service.tag_extractor.extract_tags_with_metrics.return_value.tags
        assert len(event_data["payload"]["tags"]) == len(expected_tags)
        assert event_data["payload"]["tags"][0]["name"] == "technology"

    @pytest.mark.anyio
    async def test_handle_tag_generation_requested_missing_reply_to(
        self, handler: TagGeneratorEventHandler, mock_stream_consumer: MagicMock
    ) -> None:
        """Test that missing reply_to is handled gracefully."""
        event = Event(
            message_id="msg-1",
            event_id="evt-1",
            event_type="TagGenerationRequested",
            source="mq-hub",
            created_at=datetime.now(tz=UTC),
            payload={"article_id": "article-123"},
            metadata={},  # No reply_to
        )

        await handler._handle_tag_generation_requested(event)

        # Should not publish reply
        mock_stream_consumer.publish_reply.assert_not_called()

    @pytest.mark.anyio
    @pytest.mark.parametrize(
        "reply_to",
        [
            "alt:events:articles",
            "alt:replies:tags:corr-123",
            "alt:replies:tags:0F8E3C1A-5B2D-4C7E-9A10-3D4F5E6A7B8C",
            "alt:replies:tags:0f8e3c1a-5b2d-4c7e-9a10-3d4f5e6a7b8c\n",
            "alt:replies:tags:0f8e3c1a-5b2d-4c7e-9a10-3d4f5e6a7b8c:x",
            12345,
        ],
    )
    async def test_handle_tag_generation_requested_rejects_forged_reply_to(
        self,
        handler: TagGeneratorEventHandler,
        mock_service: MagicMock,
        mock_stream_consumer: MagicMock,
        reply_to: object,
    ) -> None:
        """A reply_to that mq-hub could not have generated is dropped: XADD with
        MAXLEN would otherwise write into, and trim, any stream it names."""
        event = Event(
            message_id="msg-1",
            event_id="evt-1",
            event_type="TagGenerationRequested",
            source="mq-hub",
            created_at=datetime.now(tz=UTC),
            payload={"article_id": "article-123", "title": "Title", "content": "Content"},
            metadata={"correlation_id": "corr-123", "reply_to": reply_to},  # type: ignore[dict-item]
        )

        await handler._handle_tag_generation_requested(event)

        mock_stream_consumer.publish_reply.assert_not_called()
        mock_service.tag_extractor.extract_tags_with_metrics.assert_not_called()

    @pytest.mark.anyio
    async def test_handle_tag_generation_requested_no_consumer(
        self, mock_service: MagicMock, tag_generation_request_event: Event
    ) -> None:
        """An unwired stream_consumer must raise RuntimeError before extraction so
        StreamConsumer withholds XACK instead of silently dropping the request.
        """
        handler = TagGeneratorEventHandler(mock_service, stream_consumer=None)

        with pytest.raises(RuntimeError, match="stream_consumer"):
            await handler.handle_event(tag_generation_request_event)

        mock_service.tag_extractor.extract_tags_with_metrics.assert_not_called()

    @pytest.mark.anyio
    async def test_publish_reply_without_consumer_raises(self, mock_service: MagicMock) -> None:
        """Direct _publish_reply with stream_consumer=None must also raise RuntimeError."""
        handler = TagGeneratorEventHandler(mock_service, stream_consumer=None)

        with pytest.raises(RuntimeError, match="stream_consumer"):
            await handler._publish_reply(REPLY_TO, "corr-123", {"success": True})

    @pytest.mark.anyio
    async def test_handle_tag_generation_requested_extraction_error(
        self,
        handler: TagGeneratorEventHandler,
        mock_service: MagicMock,
        mock_stream_consumer: MagicMock,
        tag_generation_request_event: Event,
    ) -> None:
        """Test error handling during tag extraction."""
        mock_service.tag_extractor.extract_tags_with_metrics.side_effect = Exception("Model inference failed")

        await handler._handle_tag_generation_requested(tag_generation_request_event)

        # Verify error reply was published
        mock_stream_consumer.publish_reply.assert_called_once()
        call_args = mock_stream_consumer.publish_reply.call_args

        event_data = call_args[0][1]
        assert event_data["payload"]["success"] is False
        assert "Model inference failed" in event_data["payload"]["error_message"]

    @pytest.mark.anyio
    async def test_handle_tag_generation_requested_invalid_payload(
        self, handler: TagGeneratorEventHandler, mock_service: MagicMock, mock_stream_consumer: MagicMock
    ) -> None:
        """Test that oversized or invalid payloads are rejected with error reply."""
        event = Event(
            message_id="msg-1",
            event_id="evt-1",
            event_type="TagGenerationRequested",
            source="mq-hub",
            created_at=datetime.now(tz=UTC),
            payload={
                "article_id": "",  # Empty article_id should fail validation
                "title": "Title",
                "content": "Content",
            },
            metadata={
                "correlation_id": "corr-123",
                "reply_to": REPLY_TO,
            },
        )

        await handler._handle_tag_generation_requested(event)

        # Should publish error reply, not call tag extraction
        mock_service.tag_extractor.extract_tags_with_metrics.assert_not_called()
        mock_stream_consumer.publish_reply.assert_called_once()
        call_args = mock_stream_consumer.publish_reply.call_args
        event_data = call_args[0][1]
        assert event_data["payload"]["success"] is False
        assert "Invalid payload" in event_data["payload"]["error_message"]

    @pytest.mark.anyio
    async def test_handle_article_created_passes_feed_id(
        self, handler: TagGeneratorEventHandler, mock_service: MagicMock
    ) -> None:
        """Test that feed_id from event payload is supplemented into the article dict."""
        event = Event(
            message_id="msg-1",
            event_id="evt-1",
            event_type="ArticleCreated",
            source="alt-backend",
            created_at=datetime.now(tz=UTC),
            payload={
                "article_id": "article-123",
                "title": "Test Article",
                "feed_id": "feed-456",
            },
            metadata={},
        )

        # fetch_article_by_id returns article without feed_id (simulating GetArticleContent RPC)
        mock_service.article_fetcher.fetch_article_by_id.return_value = {
            "article_id": "article-123",
            "title": "Test Article",
            "content": "Some content",
        }
        await handler._handle_article_created(event)

        # Verify the upsert received the feed_id supplemented from the event
        mock_service.tag_inserter.upsert_tags.assert_called_once()
        assert mock_service.tag_inserter.upsert_tags.call_args[0][3] == "feed-456"

    @pytest.mark.anyio
    async def test_handle_article_created_keeps_tag_confidences(
        self, handler: TagGeneratorEventHandler, mock_service: MagicMock
    ) -> None:
        """Article tags are ordered by confidence, so the event path must store what the batch path stores."""
        event = Event(
            message_id="msg-1",
            event_id="evt-1",
            event_type="ArticleCreated",
            source="alt-backend",
            created_at=datetime.now(tz=UTC),
            payload={"article_id": "article-123", "title": "Test Article", "feed_id": "feed-456"},
            metadata={},
        )
        mock_service.article_fetcher.fetch_article_by_id.return_value = {
            "article_id": "article-123",
            "title": "Test Article",
            "content": "Some content",
        }

        await handler._handle_article_created(event)

        outcome = mock_service.tag_extractor.extract_tags_with_metrics.return_value
        assert outcome.tag_confidences
        assert mock_service.tag_inserter.upsert_tags.call_args.kwargs["tag_confidences"] == outcome.tag_confidences

    @pytest.mark.anyio
    async def test_handle_article_created_without_feed_id(
        self, handler: TagGeneratorEventHandler, mock_service: MagicMock
    ) -> None:
        """Test that missing feed_id in payload preserves existing behavior."""
        event = Event(
            message_id="msg-1",
            event_id="evt-1",
            event_type="ArticleCreated",
            source="alt-backend",
            created_at=datetime.now(tz=UTC),
            payload={
                "article_id": "article-123",
                "title": "Test Article",
            },
            metadata={},
        )

        mock_service.article_fetcher.fetch_article_by_id.return_value = {
            "article_id": "article-123",
            "title": "Test Article",
            "content": "Some content",
        }
        await handler._handle_article_created(event)

        # No feed_id anywhere means the upsert is told so explicitly
        assert mock_service.tag_inserter.upsert_tags.call_args[0][3] == ""

    @pytest.mark.anyio
    async def test_handle_article_created_does_not_overwrite_existing_feed_id(
        self, handler: TagGeneratorEventHandler, mock_service: MagicMock
    ) -> None:
        """Test that existing feed_id on article is not overwritten."""
        event = Event(
            message_id="msg-1",
            event_id="evt-1",
            event_type="ArticleCreated",
            source="alt-backend",
            created_at=datetime.now(tz=UTC),
            payload={
                "article_id": "article-123",
                "title": "Test Article",
                "feed_id": "feed-new",
            },
            metadata={},
        )

        # Article already has feed_id
        mock_service.article_fetcher.fetch_article_by_id.return_value = {
            "article_id": "article-123",
            "title": "Test Article",
            "content": "Some content",
            "feed_id": "feed-existing",
        }
        await handler._handle_article_created(event)

        assert mock_service.tag_inserter.upsert_tags.call_args[0][3] == "feed-existing"

    @pytest.mark.anyio
    async def test_handle_event_ignores_unknown_events(
        self, handler: TagGeneratorEventHandler, mock_stream_consumer: MagicMock
    ) -> None:
        """Test that unknown events are ignored."""
        event = Event(
            message_id="msg-1",
            event_id="evt-1",
            event_type="SomeUnknownEvent",
            source="test",
            created_at=datetime.now(tz=UTC),
            payload={},
            metadata={},
        )

        await handler.handle_event(event)

        # Should not publish anything
        mock_stream_consumer.publish_reply.assert_not_called()

    @pytest.mark.anyio
    async def test_handle_article_created_raises_when_upsert_fails(
        self, handler: TagGeneratorEventHandler, mock_service: MagicMock
    ) -> None:
        """A failed upsert must propagate as an exception so the stream consumer
        does not XACK the message -- otherwise the article's tags are silently
        lost with no redelivery/DLQ path (see event-stream-consumer.md ACK
        discipline).
        """
        event = Event(
            message_id="msg-1",
            event_id="evt-1",
            event_type="ArticleCreated",
            source="alt-backend",
            created_at=datetime.now(tz=UTC),
            payload={"article_id": "article-123", "title": "Test Article"},
            metadata={},
        )

        mock_service.article_fetcher.fetch_article_by_id.return_value = {
            "article_id": "article-123",
            "title": "Test Article",
            "content": "Some content",
        }
        mock_service.tag_inserter.upsert_tags.return_value = {"success": False}

        with pytest.raises(RuntimeError, match="tag upsert failed for article article-123"):
            await handler._handle_article_created(event)

    @pytest.mark.anyio
    async def test_handle_article_created_does_not_raise_when_nothing_is_extractable(
        self, handler: TagGeneratorEventHandler, mock_service: MagicMock
    ) -> None:
        """The counterpart: zero extracted tags is a terminal answer, not a
        failure. Raising here re-ran the ML pipeline on every reclaim pass and
        dead-lettered the article on the fifth.
        """
        event = Event(
            message_id="msg-1",
            event_id="evt-1",
            event_type="ArticleCreated",
            source="alt-backend",
            created_at=datetime.now(tz=UTC),
            payload={"article_id": "article-123", "title": "Test Article"},
            metadata={},
        )

        mock_service.article_fetcher.fetch_article_by_id.return_value = {
            "article_id": "article-123",
            "title": "Test Article",
            "content": "Some content",
        }
        mock_service.tag_extractor.extract_tags_with_metrics.return_value.tags = []

        await handler._handle_article_created(event)

        mock_service.tag_inserter.upsert_tags.assert_not_called()

    @pytest.mark.anyio
    async def test_handle_tag_generation_requested_raises_when_reply_publish_returns_none(
        self, handler: TagGeneratorEventHandler, mock_stream_consumer: MagicMock, tag_generation_request_event: Event
    ) -> None:
        """A failed reply publish must raise so StreamConsumer does not XACK."""
        mock_stream_consumer.publish_reply.return_value = None

        with pytest.raises(RuntimeError, match="reply publish failed"):
            await handler._handle_tag_generation_requested(tag_generation_request_event)

        mock_stream_consumer.publish_reply.assert_called_once()
