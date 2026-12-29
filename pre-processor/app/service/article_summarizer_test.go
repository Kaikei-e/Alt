package service

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"testing"
	"time"

	"pre-processor/domain"
	"pre-processor/repository"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testLoggerSummarizer() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelError, // Only errors in tests
	}))
}

func TestArticleSummarizerService_InterfaceCompliance(t *testing.T) {
	t.Run("should implement ArticleSummarizerService interface", func(t *testing.T) {
		// GREEN PHASE: Test that service implements interface
		service := NewArticleSummarizerService(nil, nil, nil, testLoggerSummarizer())

		// Verify interface compliance at compile time
		var _ = service

		assert.NotNil(t, service)
	})
}

func TestArticleSummarizerService_SummarizeArticles(t *testing.T) {
	t.Run("should return empty result when no articles need summarization", func(t *testing.T) {
		service := NewArticleSummarizerService(
			&stubArticleRepo{articles: nil},
			&noopSummaryRepo{},
			&trackingAPIRepo{},
			testLoggerSummarizer(),
		)

		result, err := service.SummarizeArticles(context.Background(), 10)

		require.NoError(t, err)
		assert.NotNil(t, result)
		assert.Equal(t, 0, result.ProcessedCount)
		assert.Equal(t, 0, result.SuccessCount)
		assert.Equal(t, 0, result.ErrorCount)
		assert.False(t, result.HasMore)
		assert.Empty(t, result.Errors)
	})
}

func TestArticleSummarizerService_HasUnsummarizedArticles(t *testing.T) {
	t.Run("should return false when no articles need summarization", func(t *testing.T) {
		service := NewArticleSummarizerService(
			&stubArticleRepoHasUnsummarized{has: false},
			&noopSummaryRepo{},
			&trackingAPIRepo{},
			testLoggerSummarizer(),
		)

		hasArticles, err := service.HasUnsummarizedArticles(context.Background())

		require.NoError(t, err)
		assert.False(t, hasArticles)
	})
}

// stubArticleRepoHasUnsummarized returns a fixed value for HasUnsummarizedArticles.
type stubArticleRepoHasUnsummarized struct {
	repository.ArticleRepository
	has bool
}

func (m *stubArticleRepoHasUnsummarized) HasUnsummarizedArticles(_ context.Context) (bool, error) {
	return m.has, nil
}

func (m *stubArticleRepoHasUnsummarized) FindForSummarization(_ context.Context, _ *domain.Cursor, _ int) ([]*domain.Article, *domain.Cursor, error) {
	return nil, nil, nil
}

func TestArticleSummarizerService_ResetPagination(t *testing.T) {
	t.Run("should reset pagination without error", func(t *testing.T) {
		// GREEN PHASE: Test minimal implementation
		service := NewArticleSummarizerService(nil, nil, nil, testLoggerSummarizer())

		err := service.ResetPagination()

		assert.NoError(t, err)
	})
}

// --- Local mocks for context cancellation tests ---

// stubArticleRepo returns a fixed set of articles from FindForSummarization.
type stubArticleRepo struct {
	repository.ArticleRepository
	articles []*domain.Article
}

func (m *stubArticleRepo) FindForSummarization(_ context.Context, _ *domain.Cursor, _ int) ([]*domain.Article, *domain.Cursor, error) {
	return m.articles, nil, nil
}

// trackingAPIRepo tracks calls to SummarizeArticle and optionally cancels a context.
type trackingAPIRepo struct {
	repository.ExternalAPIRepository
	callCount    int
	cancelOnCall int // cancel the context on this call number (1-indexed), 0 = never
	cancelFunc   context.CancelFunc
}

func (m *trackingAPIRepo) SummarizeArticle(_ context.Context, article *domain.Article, _ string) (*domain.SummarizedContent, error) {
	m.callCount++
	if m.cancelOnCall > 0 && m.callCount == m.cancelOnCall {
		m.cancelFunc()
	}
	return &domain.SummarizedContent{
		ArticleID:       article.ID,
		SummaryJapanese: "テスト要約",
	}, nil
}

// noopSummaryRepo accepts all Create calls without error.
type noopSummaryRepo struct {
	repository.SummaryRepository
}

func (m *noopSummaryRepo) Create(_ context.Context, _ *domain.ArticleSummary) error {
	return nil
}

// failingAPIRepo always returns an error from SummarizeArticle.
type failingAPIRepo struct {
	repository.ExternalAPIRepository
	callCount int
}

func (m *failingAPIRepo) SummarizeArticle(_ context.Context, _ *domain.Article, _ string) (*domain.SummarizedContent, error) {
	m.callCount++
	return nil, fmt.Errorf("context deadline exceeded (Client.Timeout exceeded)")
}

func TestArticleSummarizerService_SummarizeArticles_FailureTracker(t *testing.T) {
	t.Run("should skip article after maxBatchFailures consecutive failures", func(t *testing.T) {
		articles := []*domain.Article{
			{ID: "timeout-article", Content: "very large content", UserID: "user1", Title: "title1"},
		}

		apiRepo := &failingAPIRepo{}

		svc := NewArticleSummarizerService(
			&stubArticleRepo{articles: articles},
			&noopSummaryRepo{},
			apiRepo,
			testLoggerSummarizer(),
		)

		// Run batch 3 times to hit maxBatchFailures
		for i := 0; i < maxBatchFailures; i++ {
			result, err := svc.SummarizeArticles(context.Background(), 10)
			require.NoError(t, err)
			assert.Equal(t, 1, result.ErrorCount, "attempt %d should fail", i+1)
		}

		assert.Equal(t, maxBatchFailures, apiRepo.callCount,
			"API should have been called exactly maxBatchFailures times")

		// 4th attempt: article should be blocked
		result, err := svc.SummarizeArticles(context.Background(), 10)
		require.NoError(t, err)
		assert.Equal(t, 0, result.ErrorCount, "blocked article should be skipped, not counted as error")
		assert.Equal(t, maxBatchFailures, apiRepo.callCount,
			"API should not be called for blocked article")
	})

	t.Run("should expire failure entries after TTL and keep blocked articles blocked until window ends", func(t *testing.T) {
		const n = 50
		now := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)

		svc := NewArticleSummarizerService(
			&stubArticleRepo{},
			&noopSummaryRepo{},
			&failingAPIRepo{},
			testLoggerSummarizer(),
		).(*articleSummarizerService)
		if c, ok := any(svc).(interface{ setClock(func() time.Time) }); ok {
			c.setClock(func() time.Time { return now })
		}

		for i := 0; i < n; i++ {
			id := fmt.Sprintf("article-%d", i)
			svc.recordFailure(id)
			if i%2 == 0 {
				for j := 1; j < maxBatchFailures; j++ {
					svc.recordFailure(id)
				}
			}
		}

		now = now.Add(30 * time.Minute)
		for i := 0; i < maxBatchFailures; i++ {
			svc.recordFailure("blocked-article")
		}
		assert.True(t, svc.isBlocked("blocked-article"), "article at maxBatchFailures must be blocked within window")

		now = now.Add(31 * time.Minute)
		assert.True(t, svc.isBlocked("blocked-article"), "article at maxBatchFailures must remain blocked until its window ends")

		now = now.Add(30 * time.Minute)
		assert.False(t, svc.isBlocked("blocked-article"), "article should unblock once its window ends")

		svc.failureMu.Lock()
		remaining := len(svc.failureTracker)
		svc.failureMu.Unlock()
		assert.Equal(t, 0, remaining, "expired failure entries must be pruned so map size returns to zero")
	})
}

func TestArticleSummarizerService_SummarizeArticles_ContextCanceled(t *testing.T) {
	t.Run("should skip remaining articles when context is canceled mid-batch", func(t *testing.T) {
		articles := []*domain.Article{
			{ID: "1", Content: "content1", UserID: "user1", Title: "title1"},
			{ID: "2", Content: "content2", UserID: "user1", Title: "title2"},
			{ID: "3", Content: "content3", UserID: "user1", Title: "title3"},
		}

		ctx, cancel := context.WithCancel(context.Background())
		apiRepo := &trackingAPIRepo{
			cancelOnCall: 1, // cancel after processing the first article
			cancelFunc:   cancel,
		}

		svc := NewArticleSummarizerService(
			&stubArticleRepo{articles: articles},
			&noopSummaryRepo{},
			apiRepo,
			testLoggerSummarizer(),
		)

		result, err := svc.SummarizeArticles(ctx, 10)

		require.NoError(t, err)
		assert.NotNil(t, result)
		// Only the first article should have been processed via the API
		assert.Equal(t, 1, apiRepo.callCount,
			"only 1 article should be processed before context cancellation stops the loop")
		assert.Equal(t, 1, result.SuccessCount,
			"only 1 article should succeed")
	})

	t.Run("should process zero articles when context is already canceled", func(t *testing.T) {
		articles := []*domain.Article{
			{ID: "1", Content: "content1", UserID: "user1", Title: "title1"},
			{ID: "2", Content: "content2", UserID: "user1", Title: "title2"},
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel() // cancel before processing

		apiRepo := &trackingAPIRepo{}

		svc := NewArticleSummarizerService(
			&stubArticleRepo{articles: articles},
			&noopSummaryRepo{},
			apiRepo,
			testLoggerSummarizer(),
		)

		result, err := svc.SummarizeArticles(ctx, 10)

		require.NoError(t, err)
		assert.NotNil(t, result)
		assert.Equal(t, 0, apiRepo.callCount,
			"no articles should be processed when context is already canceled")
		assert.Equal(t, 0, result.SuccessCount)
	})
}

type capturingSummaryRepo struct {
	repository.SummaryRepository
	created []*domain.ArticleSummary
}

func (m *capturingSummaryRepo) Create(_ context.Context, s *domain.ArticleSummary) error {
	m.created = append(m.created, s)
	return nil
}

type fixedErrorAPIRepo struct {
	repository.ExternalAPIRepository
	err error
}

func (m *fixedErrorAPIRepo) SummarizeArticle(_ context.Context, _ *domain.Article, _ string) (*domain.SummarizedContent, error) {
	return nil, m.err
}

func TestArticleSummarizerService_SavePlaceholder_SkipsVersioning(t *testing.T) {
	cases := []struct {
		name            string
		apiErr          error
		wantPlaceholder string
	}{
		{
			name:            "content too short",
			apiErr:          domain.ErrContentTooShort,
			wantPlaceholder: domain.PlaceholderTooShort,
		},
		{
			name:            "content too long",
			apiErr:          domain.ErrContentTooLong,
			wantPlaceholder: domain.PlaceholderTooLong,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			summaryRepo := &capturingSummaryRepo{}
			svc := NewArticleSummarizerService(
				&stubArticleRepo{articles: []*domain.Article{
					{ID: "art-1", Content: "x", UserID: "user-1", Title: "Title"},
				}},
				summaryRepo,
				&fixedErrorAPIRepo{err: tc.apiErr},
				testLoggerSummarizer(),
			)

			res, err := svc.SummarizeArticles(context.Background(), 10)
			require.NoError(t, err)
			assert.Equal(t, 1, res.SuccessCount)
			require.Len(t, summaryRepo.created, 1)
			assert.Equal(t, tc.wantPlaceholder, summaryRepo.created[0].SummaryJapanese)
			assert.True(t, summaryRepo.created[0].SkipVersioning,
				"placeholder summary must skip SummaryVersionCreated emission")
		})
	}
}

func TestArticleSummarizerService_SummarizeArticles_SkipsReadingOnly(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	apiRepo := &trackingAPIRepo{}
	summaryRepo := &capturingSummaryRepo{}
	svc := NewArticleSummarizerService(
		&stubArticleRepo{articles: []*domain.Article{
			{ID: "art-ro-batch", Content: "Body content.", UserID: "user-1", Title: "Reading Only", ReadingOnly: true},
			{ID: "art-normal-batch", Content: "Body content.", UserID: "user-1", Title: "Normal"},
		}},
		summaryRepo,
		apiRepo,
		logger,
	)

	res, err := svc.SummarizeArticles(context.Background(), 10)
	require.NoError(t, err)
	assert.Equal(t, 2, res.ProcessedCount)
	assert.Equal(t, 1, res.SuccessCount)
	assert.Equal(t, 0, res.ErrorCount)
	assert.Equal(t, 1, apiRepo.callCount)
	require.Len(t, summaryRepo.created, 1)
	assert.Equal(t, "art-normal-batch", summaryRepo.created[0].ArticleID)

	logs := logBuf.String()
	assert.Contains(t, logs, "level=INFO")
	assert.Contains(t, logs, "article_id=art-ro-batch")
	assert.Contains(t, logs, "reason=reading_only")
}
