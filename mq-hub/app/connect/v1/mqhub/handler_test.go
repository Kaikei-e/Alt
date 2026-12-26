package mqhub

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"mq-hub/domain"
	mqhubv1 "mq-hub/gen/proto/services/mqhub/v1"
	"mq-hub/gen/proto/services/mqhub/v1/mqhubv1connect"
	"mq-hub/usecase"
)

// MockStreamPort is a mock implementation of port.StreamPort.
type MockStreamPort struct {
	mock.Mock
}

func (m *MockStreamPort) Publish(ctx context.Context, stream domain.StreamKey, event *domain.Event) (string, error) {
	args := m.Called(ctx, stream, event)
	return args.String(0), args.Error(1)
}

func (m *MockStreamPort) PublishBatch(ctx context.Context, stream domain.StreamKey, events []*domain.Event) ([]string, error) {
	args := m.Called(ctx, stream, events)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]string), args.Error(1)
}

func (m *MockStreamPort) CreateConsumerGroup(ctx context.Context, stream domain.StreamKey, group domain.ConsumerGroup, startID string) error {
	args := m.Called(ctx, stream, group, startID)
	return args.Error(0)
}

func (m *MockStreamPort) GetStreamInfo(ctx context.Context, stream domain.StreamKey) (*domain.StreamInfo, error) {
	args := m.Called(ctx, stream)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.StreamInfo), args.Error(1)
}

func (m *MockStreamPort) Ping(ctx context.Context) error {
	args := m.Called(ctx)
	return args.Error(0)
}

func (m *MockStreamPort) SubscribeWithTimeout(ctx context.Context, stream domain.StreamKey, timeout time.Duration) (*domain.Event, error) {
	args := m.Called(ctx, stream, timeout)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.Event), args.Error(1)
}

func (m *MockStreamPort) DeleteStream(ctx context.Context, stream domain.StreamKey) error {
	args := m.Called(ctx, stream)
	return args.Error(0)
}

func (m *MockStreamPort) Expire(ctx context.Context, stream domain.StreamKey, ttl time.Duration) error {
	args := m.Called(ctx, stream, ttl)
	return args.Error(0)
}

func TestHandler_Publish(t *testing.T) {
	t.Run("publishes event successfully", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc)

		ctx := context.Background()
		now := time.Now()

		mockPort.On("Publish", ctx, domain.StreamKeyArticles, mock.AnythingOfType("*domain.Event")).
			Return("1234567890123-0", nil)

		req := connect.NewRequest(&mqhubv1.PublishRequest{
			Stream: string(domain.StreamKeyArticles),
			Event: &mqhubv1.Event{
				EventId:   "test-1",
				EventType: "ArticleCreated",
				Source:    "alt-backend",
				CreatedAt: timestamppb.New(now),
				Payload:   []byte(`{"article_id": "123"}`),
			},
		})

		resp, err := handler.Publish(ctx, req)

		require.NoError(t, err)
		assert.Equal(t, "1234567890123-0", resp.Msg.GetMessageId())
		assert.True(t, resp.Msg.GetSuccess())
		mockPort.AssertExpectations(t)
	})

	t.Run("returns error when event is nil", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc)

		ctx := context.Background()

		req := connect.NewRequest(&mqhubv1.PublishRequest{
			Stream: string(domain.StreamKeyArticles),
			Event:  nil,
		})

		resp, err := handler.Publish(ctx, req)

		require.Error(t, err)
		assert.False(t, resp.Msg.GetSuccess())
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	})

	t.Run("returns error when publish fails", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc)

		ctx := context.Background()

		mockPort.On("Publish", ctx, domain.StreamKeyArticles, mock.AnythingOfType("*domain.Event")).
			Return("", errors.New("redis error"))

		req := connect.NewRequest(&mqhubv1.PublishRequest{
			Stream: string(domain.StreamKeyArticles),
			Event: &mqhubv1.Event{
				EventId:   "test-1",
				EventType: "ArticleCreated",
				Source:    "alt-backend",
				CreatedAt: timestamppb.New(time.Now()),
			},
		})

		resp, err := handler.Publish(ctx, req)

		require.Error(t, err)
		assert.False(t, resp.Msg.GetSuccess())
		// Redis/driver failures must map to Unavailable, not the generic
		// CodeUnknown, so callers can distinguish "retry me" from a bad
		// request (see mapPublishErr).
		assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		mockPort.AssertExpectations(t)
	})
}

func TestHandler_PublishBatch(t *testing.T) {
	t.Run("publishes batch successfully", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc)

		ctx := context.Background()

		mockPort.On("PublishBatch", ctx, domain.StreamKeyArticles, mock.AnythingOfType("[]*domain.Event")).
			Return([]string{"123-0", "123-1"}, nil)

		req := connect.NewRequest(&mqhubv1.PublishBatchRequest{
			Stream: string(domain.StreamKeyArticles),
			Events: []*mqhubv1.Event{
				{
					EventId:   "test-1",
					EventType: "ArticleCreated",
					Source:    "alt-backend",
					CreatedAt: timestamppb.New(time.Now()),
				},
				{
					EventId:   "test-2",
					EventType: "ArticleCreated",
					Source:    "alt-backend",
					CreatedAt: timestamppb.New(time.Now()),
				},
			},
		})

		resp, err := handler.PublishBatch(ctx, req)

		require.NoError(t, err)
		assert.Len(t, resp.Msg.GetMessageIds(), 2)
		assert.Equal(t, int32(2), resp.Msg.GetSuccessCount())
		assert.Equal(t, int32(0), resp.Msg.GetFailureCount())
		mockPort.AssertExpectations(t)
	})

	t.Run("returns error when batch publish fails", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc)

		ctx := context.Background()

		mockPort.On("PublishBatch", ctx, domain.StreamKeyArticles, mock.AnythingOfType("[]*domain.Event")).
			Return(nil, errors.New("redis error"))

		req := connect.NewRequest(&mqhubv1.PublishBatchRequest{
			Stream: string(domain.StreamKeyArticles),
			Events: []*mqhubv1.Event{
				{
					EventId:   "test-1",
					EventType: "ArticleCreated",
					Source:    "alt-backend",
					CreatedAt: timestamppb.New(time.Now()),
				},
			},
		})

		resp, err := handler.PublishBatch(ctx, req)

		require.Error(t, err)
		assert.Equal(t, int32(0), resp.Msg.GetSuccessCount())
		assert.Equal(t, int32(1), resp.Msg.GetFailureCount())
		assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		mockPort.AssertExpectations(t)
	})

	t.Run("returns partial result with OK status over Connect client when some events fail", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc)
		_, httpHandler := mqhubv1connect.NewMQHubServiceHandler(handler)
		srv := httptest.NewServer(httpHandler)
		defer srv.Close()
		client := mqhubv1connect.NewMQHubServiceClient(srv.Client(), srv.URL)

		partialErr := &domain.PartialPublishError{
			TotalEvents: 2,
			Failures: []domain.PublishFailure{
				{Index: 1, Err: errors.New("connection reset")},
			},
		}
		mockPort.On("PublishBatch", mock.Anything, domain.StreamKeyArticles, mock.AnythingOfType("[]*domain.Event")).
			Return([]string{"123-0", ""}, partialErr)

		req := connect.NewRequest(&mqhubv1.PublishBatchRequest{
			Stream: string(domain.StreamKeyArticles),
			Events: []*mqhubv1.Event{
				{EventId: "test-1", EventType: "ArticleCreated", Source: "alt-backend", CreatedAt: timestamppb.New(time.Now())},
				{EventId: "test-2", EventType: "ArticleCreated", Source: "alt-backend", CreatedAt: timestamppb.New(time.Now())},
			},
		})

		resp, err := client.PublishBatch(context.Background(), req)

		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.Equal(t, []string{"123-0", ""}, resp.Msg.GetMessageIds())
		assert.Equal(t, int32(1), resp.Msg.GetSuccessCount())
		assert.Equal(t, int32(1), resp.Msg.GetFailureCount())
		require.Len(t, resp.Msg.GetErrors(), 1)
		assert.Equal(t, int32(1), resp.Msg.GetErrors()[0].GetIndex())
		assert.Equal(t, "connection reset", resp.Msg.GetErrors()[0].GetErrorMessage())
		mockPort.AssertExpectations(t)
	})

	t.Run("returns unavailable error over Connect client when every event fails in pipeline", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc)
		_, httpHandler := mqhubv1connect.NewMQHubServiceHandler(handler)
		srv := httptest.NewServer(httpHandler)
		defer srv.Close()
		client := mqhubv1connect.NewMQHubServiceClient(srv.Client(), srv.URL)

		partialErr := &domain.PartialPublishError{
			TotalEvents: 2,
			Failures: []domain.PublishFailure{
				{Index: 0, Err: errors.New("oom")},
				{Index: 1, Err: errors.New("oom")},
			},
		}
		mockPort.On("PublishBatch", mock.Anything, domain.StreamKeyArticles, mock.AnythingOfType("[]*domain.Event")).
			Return([]string{"", ""}, partialErr)

		req := connect.NewRequest(&mqhubv1.PublishBatchRequest{
			Stream: string(domain.StreamKeyArticles),
			Events: []*mqhubv1.Event{
				{EventId: "test-1", EventType: "ArticleCreated", Source: "alt-backend", CreatedAt: timestamppb.New(time.Now())},
				{EventId: "test-2", EventType: "ArticleCreated", Source: "alt-backend", CreatedAt: timestamppb.New(time.Now())},
			},
		})

		resp, err := client.PublishBatch(context.Background(), req)

		require.Error(t, err)
		assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		assert.Nil(t, resp)
		mockPort.AssertExpectations(t)
	})

	t.Run("returns invalid argument when batch size exceeds the configured limit", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecaseWithOptions(mockPort, &usecase.PublishUsecaseOptions{MaxBatchSize: 1})
		handler := NewHandler(uc)

		ctx := context.Background()

		req := connect.NewRequest(&mqhubv1.PublishBatchRequest{
			Stream: string(domain.StreamKeyArticles),
			Events: []*mqhubv1.Event{
				{EventId: "test-1", EventType: "ArticleCreated", Source: "alt-backend", CreatedAt: timestamppb.New(time.Now())},
				{EventId: "test-2", EventType: "ArticleCreated", Source: "alt-backend", CreatedAt: timestamppb.New(time.Now())},
			},
		})

		resp, err := handler.PublishBatch(ctx, req)

		require.Error(t, err)
		// Caller error (bad request), not an upstream/Redis problem: must be
		// InvalidArgument so it is not classified alongside retryable
		// Unavailable failures.
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.Equal(t, int32(0), resp.Msg.GetSuccessCount())
		assert.Equal(t, int32(2), resp.Msg.GetFailureCount())
		mockPort.AssertNotCalled(t, "PublishBatch")
	})
}

func TestHandler_CreateConsumerGroup(t *testing.T) {
	t.Run("creates consumer group successfully", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc)

		ctx := context.Background()

		mockPort.On("CreateConsumerGroup", ctx, domain.StreamKeyArticles, domain.ConsumerGroupPreProcessor, "0").
			Return(nil)

		req := connect.NewRequest(&mqhubv1.CreateConsumerGroupRequest{
			Stream:  string(domain.StreamKeyArticles),
			Group:   string(domain.ConsumerGroupPreProcessor),
			StartId: "0",
		})

		resp, err := handler.CreateConsumerGroup(ctx, req)

		require.NoError(t, err)
		assert.True(t, resp.Msg.GetSuccess())
		assert.Equal(t, "consumer group created", resp.Msg.GetMessage())
		mockPort.AssertExpectations(t)
	})

	t.Run("returns error when create fails", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc)

		ctx := context.Background()

		mockPort.On("CreateConsumerGroup", ctx, domain.StreamKeyArticles, domain.ConsumerGroupPreProcessor, "0").
			Return(errors.New("stream not found"))

		req := connect.NewRequest(&mqhubv1.CreateConsumerGroupRequest{
			Stream:  string(domain.StreamKeyArticles),
			Group:   string(domain.ConsumerGroupPreProcessor),
			StartId: "0",
		})

		resp, err := handler.CreateConsumerGroup(ctx, req)

		require.Error(t, err)
		assert.False(t, resp.Msg.GetSuccess())
		mockPort.AssertExpectations(t)
	})
}

func TestHandler_GetStreamInfo(t *testing.T) {
	t.Run("returns stream info successfully", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc)

		ctx := context.Background()
		expectedInfo := &domain.StreamInfo{
			Length:         100,
			RadixTreeKeys:  5,
			RadixTreeNodes: 10,
			FirstEntryID:   "123-0",
			LastEntryID:    "123-99",
			Groups: []domain.ConsumerGroupInfo{
				{
					Name:            string(domain.ConsumerGroupPreProcessor),
					Consumers:       2,
					Pending:         5,
					LastDeliveredID: "123-50",
				},
			},
		}

		mockPort.On("GetStreamInfo", ctx, domain.StreamKeyArticles).Return(expectedInfo, nil)

		req := connect.NewRequest(&mqhubv1.GetStreamInfoRequest{
			Stream: string(domain.StreamKeyArticles),
		})

		resp, err := handler.GetStreamInfo(ctx, req)

		require.NoError(t, err)
		assert.Equal(t, int64(100), resp.Msg.GetLength())
		assert.Equal(t, int64(5), resp.Msg.GetRadixTreeKeys())
		assert.Equal(t, int64(10), resp.Msg.GetRadixTreeNodes())
		assert.Equal(t, "123-0", resp.Msg.GetFirstEntryId())
		assert.Equal(t, "123-99", resp.Msg.GetLastEntryId())
		assert.Len(t, resp.Msg.GetGroups(), 1)
		assert.Equal(t, string(domain.ConsumerGroupPreProcessor), resp.Msg.GetGroups()[0].GetName())
		mockPort.AssertExpectations(t)
	})

	t.Run("returns error when stream not found", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc)

		ctx := context.Background()

		req := connect.NewRequest(&mqhubv1.GetStreamInfoRequest{
			Stream: "nonexistent",
		})

		_, err := handler.GetStreamInfo(ctx, req)

		require.Error(t, err)
		mockPort.AssertExpectations(t)
	})
}

func TestHandler_HealthCheck(t *testing.T) {
	t.Run("returns healthy when Redis is available", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc)

		ctx := context.Background()

		mockPort.On("Ping", ctx).Return(nil)

		req := connect.NewRequest(&mqhubv1.HealthCheckRequest{})

		resp, err := handler.HealthCheck(ctx, req)

		require.NoError(t, err)
		assert.True(t, resp.Msg.GetHealthy())
		assert.Equal(t, "connected", resp.Msg.GetRedisStatus())
		mockPort.AssertExpectations(t)
	})

	t.Run("returns unhealthy when Redis is unavailable", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc)

		ctx := context.Background()

		mockPort.On("Ping", ctx).Return(errors.New("connection refused"))

		req := connect.NewRequest(&mqhubv1.HealthCheckRequest{})

		resp, err := handler.HealthCheck(ctx, req)

		require.NoError(t, err)
		assert.False(t, resp.Msg.GetHealthy())
		assert.Equal(t, "disconnected", resp.Msg.GetRedisStatus())
		mockPort.AssertExpectations(t)
	})

	t.Run("does not leak redis error details when unhealthy", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc)

		ctx := context.Background()

		mockPort.On("Ping", ctx).Return(errors.New("dial tcp 10.0.0.5:6379: WRONGPASS invalid password"))

		req := connect.NewRequest(&mqhubv1.HealthCheckRequest{})

		resp, err := handler.HealthCheck(ctx, req)

		require.NoError(t, err)
		assert.False(t, resp.Msg.GetHealthy())
		assert.Equal(t, "disconnected", resp.Msg.GetRedisStatus())
		assert.NotContains(t, resp.Msg.GetRedisStatus(), "10.0.0.5")
		assert.NotContains(t, resp.Msg.GetRedisStatus(), "WRONGPASS")
		mockPort.AssertExpectations(t)
	})
}

func TestHandler_GenerateTagsForArticle(t *testing.T) {
	t.Run("returns invalid argument when request message is nil", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		genUc := usecase.NewGenerateTagsUsecase(mockPort)
		handler := NewHandlerWithGenerateTags(uc, genUc)

		req := connect.NewRequest((*mqhubv1.GenerateTagsForArticleRequest)(nil))

		_, err := handler.GenerateTagsForArticle(t.Context(), req)

		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		mockPort.AssertNotCalled(t, "Publish")
	})

	t.Run("returns unimplemented when usecase is nil", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		handler := NewHandler(uc) // No generate tags usecase

		ctx := context.Background()

		req := connect.NewRequest(&mqhubv1.GenerateTagsForArticleRequest{
			ArticleId: "article-123",
			Title:     "Test Article",
			Content:   "Test content",
			FeedId:    "feed-456",
			TimeoutMs: 5000,
		})

		_, err := handler.GenerateTagsForArticle(ctx, req)

		require.Error(t, err)
		assert.Equal(t, connect.CodeUnimplemented, connect.CodeOf(err))
	})

	t.Run("generates tags successfully", func(t *testing.T) {
		mockPort := new(MockStreamPort)
		uc := usecase.NewPublishUsecase(mockPort)
		genUc := usecase.NewGenerateTagsUsecase(mockPort)
		handler := NewHandlerWithGenerateTags(uc, genUc)

		ctx := context.Background()

		// Create reply event with tags
		replyPayload := []byte(`{
			"success": true,
			"article_id": "article-123",
			"inference_ms": 150.5,
			"tags": [
				{"id": "tag-1", "name": "technology", "confidence": 0.95},
				{"id": "tag-2", "name": "testing", "confidence": 0.85}
			]
		}`)
		replyEvent := &domain.Event{
			EventID:   "reply-1",
			EventType: domain.EventTypeTagGenerationCompleted,
			Payload:   replyPayload,
		}

		// Mock the publish and echo its correlation_id into the reply fixture
		mockPort.On("Publish", ctx, domain.StreamKeyTags, mock.AnythingOfType("*domain.Event")).
			Run(func(args mock.Arguments) {
				ev := args.Get(2).(*domain.Event)
				replyEvent.Metadata = map[string]string{"correlation_id": ev.Metadata["correlation_id"]}
			}).
			Return("123-0", nil)

		mockPort.On("SubscribeWithTimeout", ctx, mock.AnythingOfType("domain.StreamKey"), 5*time.Second).
			Return(replyEvent, nil)

		mockPort.On("Expire", mock.Anything, mock.AnythingOfType("domain.StreamKey"), mock.AnythingOfType("time.Duration")).Return(nil)
		mockPort.On("DeleteStream", mock.Anything, mock.AnythingOfType("domain.StreamKey")).Return(nil)

		req := connect.NewRequest(&mqhubv1.GenerateTagsForArticleRequest{
			ArticleId: "article-123",
			Title:     "Test Article",
			Content:   "Test content",
			FeedId:    "feed-456",
			TimeoutMs: 5000,
		})

		resp, err := handler.GenerateTagsForArticle(ctx, req)

		require.NoError(t, err)
		assert.True(t, resp.Msg.GetSuccess())
		assert.Equal(t, "article-123", resp.Msg.GetArticleId())
		assert.Len(t, resp.Msg.GetTags(), 2)
		assert.Equal(t, "technology", resp.Msg.GetTags()[0].GetName())
		assert.InDelta(t, 0.95, float64(resp.Msg.GetTags()[0].GetConfidence()), 0.01)
		mockPort.AssertExpectations(t)
	})
}

func TestProtoEventToDomain(t *testing.T) {
	t.Run("converts proto event to domain event", func(t *testing.T) {
		now := time.Now()
		protoEvent := &mqhubv1.Event{
			EventId:   "test-1",
			EventType: "ArticleCreated",
			Source:    "alt-backend",
			CreatedAt: timestamppb.New(now),
			Payload:   []byte(`{"article_id": "123"}`),
			Metadata:  map[string]string{"trace_id": "abc123"},
		}

		domainEvent := protoEventToDomain(protoEvent)

		assert.Equal(t, "test-1", domainEvent.EventID)
		assert.Equal(t, domain.EventType("ArticleCreated"), domainEvent.EventType)
		assert.Equal(t, "alt-backend", domainEvent.Source)
		assert.Equal(t, now.Unix(), domainEvent.CreatedAt.Unix())
		assert.True(t, bytes.Equal([]byte(`{"article_id": "123"}`), domainEvent.Payload), "payload must pass through byte-for-byte")
		assert.Equal(t, "abc123", domainEvent.Metadata["trace_id"])
	})

	t.Run("returns nil for nil input", func(t *testing.T) {
		domainEvent := protoEventToDomain(nil)
		assert.Nil(t, domainEvent)
	})

	t.Run("uses current time when created_at is nil", func(t *testing.T) {
		before := time.Now()
		protoEvent := &mqhubv1.Event{
			EventId:   "test-1",
			EventType: "ArticleCreated",
			Source:    "alt-backend",
			CreatedAt: nil,
		}

		domainEvent := protoEventToDomain(protoEvent)
		after := time.Now()

		assert.True(t, domainEvent.CreatedAt.After(before) || domainEvent.CreatedAt.Equal(before))
		assert.True(t, domainEvent.CreatedAt.Before(after) || domainEvent.CreatedAt.Equal(after))
	})
}
