package rest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"alt/di"
	"alt/domain"
	"alt/orchestrator/port/archive_article_port"
	"alt/orchestrator/port/scraping_policy_port"
	"alt/orchestrator/usecase/archive_article_usecase"
	"alt/orchestrator/usecase/fetch_article_usecase"
	"alt/utils/logger"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubRESTPolicy struct {
	allowed bool
	err     error
}

func (s stubRESTPolicy) CanFetchArticle(_ context.Context, _ string) (bool, error) {
	return s.allowed, s.err
}

type stubRESTArticleFetcher struct {
	called bool
}

func (s *stubRESTArticleFetcher) FetchArticleContents(_ context.Context, _ string) (*string, error) {
	s.called = true
	html := "<html><body><p>" + strings.Repeat("word ", 40) + "</p></body></html>"
	return &html, nil
}

type stubRESTArchiveSaver struct{}

func (stubRESTArchiveSaver) SaveArticle(_ context.Context, _ archive_article_port.ArticleRecord) error {
	return nil
}

func TestHandleFetchArticle_RateLimitedReturns429WithRetryAfter(t *testing.T) {
	logger.InitLogger()
	t.Setenv("FEED_ALLOWED_HOSTS", "example.com")

	uc := fetch_article_usecase.NewArticleUsecaseWithScrapingPolicy(
		&stubRESTArticleFetcher{},
		nil,
		&stubArticleRepository{},
		stubRESTPolicy{err: &scraping_policy_port.CrawlDelayError{Domain: "example.com", RetryAfter: 7 * time.Second}},
		stubAlwaysAvailableSourceUse{},
	)
	container := &di.ApplicationComponents{ArticleUsecase: uc}

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/articles/fetch/content?url=https://example.com/a", nil)
	ctx := domain.SetUserContext(req.Context(), &domain.UserContext{
		UserID:    uuid.New(),
		Email:     "test@example.com",
		Role:      domain.UserRoleUser,
		TenantID:  uuid.New(),
		SessionID: "test-session",
		LoginAt:   time.Now(),
		ExpiresAt: time.Now().Add(time.Hour),
	})
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()

	require.NoError(t, handleFetchArticle(container)(e.NewContext(req, rec)))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, "7", rec.Header().Get("Retry-After"))
}

func TestHandleArchiveArticle_MapsPolicyErrors(t *testing.T) {
	logger.InitLogger()
	t.Setenv("FEED_ALLOWED_HOSTS", "example.com")

	tests := []struct {
		name       string
		policy     stubRESTPolicy
		wantStatus int
		wantRetry  string
	}{
		{
			name:       "compliance refusal returns 403",
			policy:     stubRESTPolicy{allowed: false},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "crawl delay returns 429 with Retry-After",
			policy:     stubRESTPolicy{err: &scraping_policy_port.CrawlDelayError{Domain: "example.com", RetryAfter: 6 * time.Second}},
			wantStatus: http.StatusTooManyRequests,
			wantRetry:  "6",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fetcher := &stubRESTArticleFetcher{}
			container := &di.ApplicationComponents{
				ArchiveArticleUsecase: archive_article_usecase.NewArchiveArticleUsecase(fetcher, stubRESTArchiveSaver{}, tc.policy),
			}

			e := echo.New()
			req := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/articles/archive",
				strings.NewReader(`{"feed_url":"https://example.com/a","title":"Test"}`),
			)
			req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
			rec := httptest.NewRecorder()

			require.NoError(t, handleArchiveArticle(container)(e.NewContext(req, rec)))
			assert.Equal(t, tc.wantStatus, rec.Code)
			assert.False(t, fetcher.called, "fetcher must not be called when policy refuses")
			if tc.wantRetry != "" {
				assert.Equal(t, tc.wantRetry, rec.Header().Get("Retry-After"))
			}
		})
	}
}

type stubAlwaysAvailableSourceUse struct{}

func (stubAlwaysAvailableSourceUse) CheckRequestedSummary(_ context.Context, _ string) error {
	return nil
}

func (stubAlwaysAvailableSourceUse) IsSummaryUnavailable(_ context.Context, _ string) (bool, error) {
	return false, nil
}
