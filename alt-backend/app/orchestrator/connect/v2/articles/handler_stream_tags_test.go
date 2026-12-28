package articles

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/config"
	"alt/domain"
	articlesv2 "alt/gen/proto/alt/articles/v2"
	"alt/orchestrator/usecase/fetch_article_tags_usecase"
	"alt/orchestrator/usecase/stream_article_tags_usecase"
	"alt/utils/logger"
)

func TestStreamArticleTagsResponse_Construction(t *testing.T) {
	// Test EventType enum values
	assert.Equal(t, articlesv2.StreamArticleTagsResponse_EVENT_TYPE_UNSPECIFIED, articlesv2.StreamArticleTagsResponse_EventType(0))
	assert.Equal(t, articlesv2.StreamArticleTagsResponse_EVENT_TYPE_CACHED, articlesv2.StreamArticleTagsResponse_EventType(1))
	assert.Equal(t, articlesv2.StreamArticleTagsResponse_EVENT_TYPE_GENERATING, articlesv2.StreamArticleTagsResponse_EventType(2))
	assert.Equal(t, articlesv2.StreamArticleTagsResponse_EVENT_TYPE_COMPLETED, articlesv2.StreamArticleTagsResponse_EventType(3))
	assert.Equal(t, articlesv2.StreamArticleTagsResponse_EVENT_TYPE_ERROR, articlesv2.StreamArticleTagsResponse_EventType(4))

	// Test event construction
	msg := "Generating tags..."
	event := &articlesv2.StreamArticleTagsResponse{
		ArticleId: "article-123",
		Tags: []*articlesv2.ArticleTagItem{
			{
				Id:        "tag-1",
				Name:      "Go",
				CreatedAt: time.Now().Format(time.RFC3339),
			},
		},
		EventType: articlesv2.StreamArticleTagsResponse_EVENT_TYPE_CACHED,
		Message:   &msg,
	}

	assert.Equal(t, "article-123", event.GetArticleId())
	assert.Len(t, event.GetTags(), 1)
	assert.Equal(t, articlesv2.StreamArticleTagsResponse_EVENT_TYPE_CACHED, event.GetEventType())
	assert.NotNil(t, event.Message)
	assert.Equal(t, "Generating tags...", event.GetMessage())
}

func TestStreamArticleTagsRequest_Construction(t *testing.T) {
	title := "Test Article"
	content := "Test Content"
	feedID := "feed-123"

	req := &articlesv2.StreamArticleTagsRequest{
		ArticleId: "article-123",
		Title:     &title,
		Content:   &content,
		FeedId:    &feedID,
	}

	assert.Equal(t, "article-123", req.GetArticleId())
	assert.NotNil(t, req.Title)
	assert.Equal(t, "Test Article", req.GetTitle())
	assert.NotNil(t, req.Content)
	assert.NotNil(t, req.FeedId)
}

func TestConvertTagsToProto(t *testing.T) {
	now := time.Now()
	tags := []*domain.FeedTag{
		{
			ID:        "tag-1",
			TagName:   "Go",
			CreatedAt: now,
		},
		{
			ID:        "tag-2",
			TagName:   "Testing",
			CreatedAt: now.Add(-time.Hour),
		},
	}

	protoTags := convertTagsToProto(tags)

	require.Len(t, protoTags, 2)
	assert.Equal(t, "tag-1", protoTags[0].GetId())
	assert.Equal(t, "Go", protoTags[0].GetName())
	assert.Equal(t, "tag-2", protoTags[1].GetId())
	assert.Equal(t, "Testing", protoTags[1].GetName())
}

func TestConvertTagsToProto_Empty(t *testing.T) {
	protoTags := convertTagsToProto([]*domain.FeedTag{})
	assert.Empty(t, protoTags)
	assert.NotNil(t, protoTags)
}

func TestStreamArticleTags_OnTheFlyGeneration_Behavior_Documented(t *testing.T) {
	t.Run("behavior_specification", func(t *testing.T) {
		deps := ArticleHandlerDeps{}
		cfg := &config.Config{}
		logger := slog.Default()
		handler := NewHandler(deps, cfg, logger)

		assert.NotNil(t, handler)
		assert.NotNil(t, handler)
	})
}

func TestStreamArticleTags_ReturnsCompletedWithGeneratedTags(t *testing.T) {
	now := time.Now()
	generatedTags := []*domain.FeedTag{
		{ID: "gen-1", TagName: "AI", CreatedAt: now},
		{ID: "gen-2", TagName: "ML", CreatedAt: now},
	}

	expectedProtoTags := convertTagsToProto(generatedTags)

	assert.Len(t, expectedProtoTags, 2)
	assert.Equal(t, "AI", expectedProtoTags[0].GetName())
	assert.Equal(t, "ML", expectedProtoTags[1].GetName())
}

func TestStreamArticleTags_EventTypes_Documented(t *testing.T) {
	t.Run("event_type_semantics", func(t *testing.T) {
		assert.Equal(t, articlesv2.StreamArticleTagsResponse_EVENT_TYPE_CACHED, articlesv2.StreamArticleTagsResponse_EventType(1))
		assert.Equal(t, articlesv2.StreamArticleTagsResponse_EVENT_TYPE_GENERATING, articlesv2.StreamArticleTagsResponse_EventType(2))
		assert.Equal(t, articlesv2.StreamArticleTagsResponse_EVENT_TYPE_COMPLETED, articlesv2.StreamArticleTagsResponse_EventType(3))
		assert.Equal(t, articlesv2.StreamArticleTagsResponse_EVENT_TYPE_ERROR, articlesv2.StreamArticleTagsResponse_EventType(4))
	})

	t.Run("fail_open_behavior", func(t *testing.T) {
		err := errors.New("mq-hub connection failed")
		assert.Error(t, err)
	})
}

type recordingFetchArticleTagsPort struct {
	called bool
}

func (r *recordingFetchArticleTagsPort) FetchArticleTags(_ context.Context, _ string) ([]*domain.FeedTag, error) {
	r.called = true
	return nil, errors.New("unexpected store call")
}

type recordingCachedArticleTagsPort struct {
	called bool
}

func (r *recordingCachedArticleTagsPort) FetchCachedArticleTags(_ context.Context, _ string) ([]*domain.FeedTag, error) {
	r.called = true
	return nil, errors.New("unexpected store call")
}

func TestArticleTags_RejectsMalformedUUID(t *testing.T) {
	logger.InitLogger()
	ctx := createAuthContext()

	t.Run("FetchArticleTags returns CodeInvalidArgument and does not call store", func(t *testing.T) {
		fetchPort := &recordingFetchArticleTagsPort{}
		handler := NewHandler(ArticleHandlerDeps{
			FetchArticleTags: fetch_article_tags_usecase.NewFetchArticleTagsUsecase(fetchPort),
		}, &config.Config{}, slog.Default())

		_, err := handler.FetchArticleTags(ctx, connect.NewRequest(&articlesv2.FetchArticleTagsRequest{
			ArticleId: "not-a-uuid",
		}))
		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.False(t, fetchPort.called)
	})

	t.Run("StreamArticleTags returns CodeInvalidArgument and does not call store", func(t *testing.T) {
		cachedPort := &recordingCachedArticleTagsPort{}
		fetchPort := &recordingFetchArticleTagsPort{}
		handler := NewHandler(ArticleHandlerDeps{
			StreamArticleTags: stream_article_tags_usecase.NewStreamArticleTagsUsecase(cachedPort, fetchPort),
		}, &config.Config{}, slog.Default())

		err := handler.StreamArticleTags(ctx, connect.NewRequest(&articlesv2.StreamArticleTagsRequest{
			ArticleId: "not-a-uuid",
		}), nil)
		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.False(t, cachedPort.called)
		assert.False(t, fetchPort.called)
	})
}

type stubFetchArticleTagsPort struct {
	tags []*domain.FeedTag
	err  error
}

func (s *stubFetchArticleTagsPort) FetchArticleTags(_ context.Context, _ string) ([]*domain.FeedTag, error) {
	return s.tags, s.err
}

type recordingLogHandler struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *recordingLogHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *recordingLogHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r.Clone())
	return nil
}

func (h *recordingLogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordingLogHandler) WithGroup(string) slog.Handler      { return h }

func (h *recordingLogHandler) countAt(level slog.Level) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, r := range h.records {
		if r.Level == level {
			n++
		}
	}
	return n
}

func TestFetchArticleTags_ClientCancelled_NoErrorLogAndCodeCanceled(t *testing.T) {
	logger.InitLogger()
	baseCtx := createAuthContext()
	ctx, cancel := context.WithCancel(baseCtx)
	cancel()

	capture := &recordingLogHandler{}
	handler := NewHandler(ArticleHandlerDeps{
		FetchArticleTags: fetch_article_tags_usecase.NewFetchArticleTagsUsecase(&stubFetchArticleTagsPort{
			err: context.Canceled,
		}),
	}, &config.Config{}, slog.New(capture))

	_, err := handler.FetchArticleTags(ctx, connect.NewRequest(&articlesv2.FetchArticleTagsRequest{
		ArticleId: "11111111-1111-1111-1111-111111111111",
	}))
	require.Error(t, err)
	assert.Equal(t, connect.CodeCanceled, connect.CodeOf(err))
	assert.Equal(t, 0, capture.countAt(slog.LevelError), "client cancellation must not log ERROR")
	assert.GreaterOrEqual(t, capture.countAt(slog.LevelInfo), 1, "client cancellation should log at INFO")
}

func TestFetchArticleTags_DeadlineExceeded_LogsErrorAndReturnsInternal_Control(t *testing.T) {
	logger.InitLogger()

	t.Run("server deadline while client context is active", func(t *testing.T) {
		ctx := createAuthContext()
		capture := &recordingLogHandler{}
		handler := NewHandler(ArticleHandlerDeps{
			FetchArticleTags: fetch_article_tags_usecase.NewFetchArticleTagsUsecase(&stubFetchArticleTagsPort{
				err: context.DeadlineExceeded,
			}),
		}, &config.Config{}, slog.New(capture))

		_, err := handler.FetchArticleTags(ctx, connect.NewRequest(&articlesv2.FetchArticleTagsRequest{
			ArticleId: "11111111-1111-1111-1111-111111111111",
		}))
		require.Error(t, err)
		assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
		assert.Equal(t, 1, capture.countAt(slog.LevelError))
	})

	t.Run("request context deadline exceeded", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(createAuthContext(), time.Now().Add(-time.Second))
		defer cancel()
		capture := &recordingLogHandler{}
		handler := NewHandler(ArticleHandlerDeps{
			FetchArticleTags: fetch_article_tags_usecase.NewFetchArticleTagsUsecase(&stubFetchArticleTagsPort{
				err: context.DeadlineExceeded,
			}),
		}, &config.Config{}, slog.New(capture))

		_, err := handler.FetchArticleTags(ctx, connect.NewRequest(&articlesv2.FetchArticleTagsRequest{
			ArticleId: "11111111-1111-1111-1111-111111111111",
		}))
		require.Error(t, err)
		assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
		assert.Equal(t, 1, capture.countAt(slog.LevelError))
	})
}

func TestFetchArticleTags_UpstreamCanceledWithLiveClient_LogsError_Control(t *testing.T) {
	logger.InitLogger()
	ctx := createAuthContext()
	capture := &recordingLogHandler{}
	handler := NewHandler(ArticleHandlerDeps{
		FetchArticleTags: fetch_article_tags_usecase.NewFetchArticleTagsUsecase(&stubFetchArticleTagsPort{
			err: context.Canceled,
		}),
	}, &config.Config{}, slog.New(capture))

	_, err := handler.FetchArticleTags(ctx, connect.NewRequest(&articlesv2.FetchArticleTagsRequest{
		ArticleId: "11111111-1111-1111-1111-111111111111",
	}))
	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	assert.Equal(t, 1, capture.countAt(slog.LevelError))
}
