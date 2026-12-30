package rest

import (
	"alt/config"
	"alt/di"
	"alt/domain"
	"alt/orchestrator/port/preprocessor_summarize_port"
	"alt/orchestrator/port/scraping_policy_port"
	"alt/orchestrator/port/source_use_port"
	summarization "alt/orchestrator/rest/rest_feeds/summarization"
	"alt/orchestrator/usecase/summarize_article_usecase"
	"alt/utils/logger"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubRESTFetchPolicy struct {
	allowed bool
	err     error
}

func (s stubRESTFetchPolicy) CanFetchArticle(_ context.Context, _ string) (bool, error) {
	return s.allowed, s.err
}

type stubRESTSourceUse struct {
	err error
}

func (s stubRESTSourceUse) CheckRequestedSummary(_ context.Context, _ string) error { return s.err }
func (s stubRESTSourceUse) IsSummaryUnavailable(_ context.Context, _ string) (bool, error) {
	return false, nil
}

func allowRESTFetch() stubRESTFetchPolicy { return stubRESTFetchPolicy{allowed: true} }
func allowRESTSummary() stubRESTSourceUse { return stubRESTSourceUse{} }

func TestHandleSummarizeFeed(t *testing.T) {
	// Initialize logger for testing
	logger.InitLogger()

	tests := []struct {
		name           string
		requestBody    map[string]interface{}
		expectedStatus int
		wantErr        bool
		errorContains  string
	}{
		{
			name: "should return error for empty feed_url",
			requestBody: map[string]interface{}{
				"feed_url": "",
			},
			expectedStatus: http.StatusBadRequest,
			wantErr:        true,
			errorContains:  "feed_url is required",
		},
		{
			name:           "should return error for missing feed_url",
			requestBody:    map[string]interface{}{},
			expectedStatus: http.StatusBadRequest,
			wantErr:        true,
			errorContains:  "feed_url is required",
		},
		{
			name: "should return error for invalid URL format",
			requestBody: map[string]interface{}{
				"feed_url": "invalid-url",
			},
			expectedStatus: http.StatusInternalServerError,
			wantErr:        true,
			errorContains:  "Failed to check article existence",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Setup Echo instance
			e := echo.New()

			// Create config
			cfg := &config.Config{
				PreProcessor: config.PreProcessorConfig{
					Enabled: true,
					URL:     "",
				},
			}

			// Create container with a usecase wired against nil ports, which
			// is what makes the summarise attempt fail. The container has no
			// repository field to nil out any more — cmd/backend carries no
			// database handle since ADR-000954 Wave 3 batch 6.
			container := &di.ApplicationComponents{
				SummarizeArticleUsecase: summarize_article_usecase.NewUsecase(nil, nil, nil, allowRESTFetch(), allowRESTSummary()),
			}

			// Create request
			jsonBody, err := json.Marshal(tc.requestBody)
			require.NoError(t, err)

			// Create authenticated context
			userCtx := &domain.UserContext{
				UserID:    uuid.New(),
				Email:     "test@example.com",
				Role:      domain.UserRoleUser,
				TenantID:  uuid.New(),
				SessionID: "test-session",
				LoginAt:   time.Now(),
				ExpiresAt: time.Now().Add(time.Hour),
			}
			ctx := domain.SetUserContext(context.Background(), userCtx)

			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/feeds/summarize", bytes.NewReader(jsonBody))
			req = req.WithContext(ctx)
			req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
			rec := httptest.NewRecorder()
			c := e.NewContext(req, rec)

			// Execute handler
			handler := summarization.RestHandleSummarizeFeed(container, cfg)
			err = handler(c)

			if tc.wantErr {
				// For error cases, Echo returns HTTPError
				require.Error(t, err)
				if tc.errorContains != "" {
					assert.Contains(t, err.Error(), tc.errorContains)
				}
			} else {
				require.NoError(t, err)
				assert.Equal(t, tc.expectedStatus, rec.Code)
			}
		})
	}
}

type stubStreamArticleRepo struct {
	byID            *domain.ArticleContent
	savedID         string
	savedURLs       []string
	savedSummaryIDs []string
}

func (s *stubStreamArticleRepo) FetchArticleByURL(_ context.Context, _ string) (*domain.ArticleContent, error) {
	return nil, nil
}

func (s *stubStreamArticleRepo) FetchArticleByID(_ context.Context, _ string) (*domain.ArticleContent, error) {
	return s.byID, nil
}

func (s *stubStreamArticleRepo) SaveArticle(_ context.Context, url, _, _ string) (string, error) {
	s.savedURLs = append(s.savedURLs, url)
	return s.savedID, nil
}

func (s *stubStreamArticleRepo) SaveArticleSummary(_ context.Context, articleID, _, _, _ string) error {
	s.savedSummaryIDs = append(s.savedSummaryIDs, articleID)
	return nil
}

func (s *stubStreamArticleRepo) FetchArticleSummaryByArticleID(_ context.Context, _ string) (*domain.FeedSummary, error) {
	return nil, nil
}

type stubStreamPreProcessor struct{}

func (s *stubStreamPreProcessor) Summarize(_ context.Context, _, _, _ string) (string, error) {
	return "", nil
}

func (s *stubStreamPreProcessor) StreamSummarize(_ context.Context, _, _, _ string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("data: streamed summary\n\n")), nil
}

func (s *stubStreamPreProcessor) QueueSummarize(_ context.Context, _, _ string, _ domain.SummarizeOrigin) (string, error) {
	return "", nil
}

func (s *stubStreamPreProcessor) GetSummarizeStatus(_ context.Context, _ string) (*preprocessor_summarize_port.SummarizeStatus, error) {
	return nil, nil
}

func TestHandleSummarizeFeedStream_ArticleIDScope(t *testing.T) {
	logger.InitLogger()

	cfg := &config.Config{
		PreProcessor: config.PreProcessorConfig{
			Enabled: true,
			URL:     "http://preprocessor:9200",
		},
	}

	userCtx := &domain.UserContext{
		UserID:    uuid.New(),
		Email:     "test@example.com",
		Role:      domain.UserRoleUser,
		TenantID:  uuid.New(),
		SessionID: "test-session",
		LoginAt:   time.Now(),
		ExpiresAt: time.Now().Add(time.Hour),
	}

	runStreamRequest := func(t *testing.T, repo *stubStreamArticleRepo, body map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		e := echo.New()
		container := &di.ApplicationComponents{
			SummarizeArticleUsecase: summarize_article_usecase.NewUsecase(repo, &stubStreamPreProcessor{}, nil, allowRESTFetch(), allowRESTSummary()),
		}
		jsonBody, err := json.Marshal(body)
		require.NoError(t, err)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/feeds/summarize/stream", bytes.NewReader(jsonBody))
		req = req.WithContext(domain.SetUserContext(context.Background(), userCtx))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		handler := summarization.RestHandleSummarizeFeedStream(container, cfg)
		require.NoError(t, handler(c))
		return rec
	}

	t.Run("unowned article_id with supplied content returns 404 matching nonexistent article_id", func(t *testing.T) {
		repoWithContent := &stubStreamArticleRepo{byID: nil}
		recWithContent := runStreamRequest(t, repoWithContent, map[string]any{
			"feed_url":   "https://example.com/article",
			"article_id": "11111111-1111-4111-8111-111111111111",
			"content":    "injected content for another user's article",
			"title":      "Injected Title",
		})
		assert.Equal(t, http.StatusNotFound, recWithContent.Code)
		assert.Empty(t, repoWithContent.savedSummaryIDs)

		repoWithoutContent := &stubStreamArticleRepo{byID: nil}
		recWithoutContent := runStreamRequest(t, repoWithoutContent, map[string]any{
			"feed_url":   "https://example.com/article",
			"article_id": "11111111-1111-4111-8111-111111111111",
		})
		assert.Equal(t, http.StatusNotFound, recWithoutContent.Code)
		assert.Empty(t, repoWithoutContent.savedSummaryIDs)
	})

	t.Run("content-only request without article_id keeps existing behavior", func(t *testing.T) {
		repo := &stubStreamArticleRepo{savedID: "22222222-2222-4222-8222-222222222222"}
		rec := runStreamRequest(t, repo, map[string]any{
			"feed_url": "https://example.com/new-article",
			"content":  "caller supplied content without article_id",
			"title":    "Caller Title",
		})
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.True(t, rec.Flushed, "SSE response must be flushed to httptest.ResponseRecorder")
		assert.Contains(t, rec.Body.String(), "data: streamed summary")
		assert.Equal(t, []string{"22222222-2222-4222-8222-222222222222"}, repo.savedSummaryIDs)
	})

	t.Run("streaming through echo ServeHTTP flushes SSE events", func(t *testing.T) {
		repo := &stubStreamArticleRepo{savedID: "33333333-3333-4333-8333-333333333333"}
		e := echo.New()
		container := &di.ApplicationComponents{
			SummarizeArticleUsecase: summarize_article_usecase.NewUsecase(repo, &stubStreamPreProcessor{}, nil, allowRESTFetch(), allowRESTSummary()),
		}
		e.POST("/v1/feeds/summarize/stream", summarization.RestHandleSummarizeFeedStream(container, cfg))

		jsonBody, err := json.Marshal(map[string]any{
			"feed_url": "https://example.com/stream-echo",
			"content":  "content to stream",
			"title":    "Echo Stream",
		})
		require.NoError(t, err)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/feeds/summarize/stream", bytes.NewReader(jsonBody))
		req = req.WithContext(domain.SetUserContext(context.Background(), userCtx))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.True(t, rec.Flushed, "SSE stream through Echo ServeHTTP must flush ResponseRecorder")
		assert.Contains(t, rec.Body.String(), "data: streamed summary")
	})
}

type stubPageFetcher string

func (s stubPageFetcher) FetchArticleContents(_ context.Context, _ string) (*string, error) {
	page := string(s)
	return &page, nil
}

func TestSummarizeRoutes_FetchedPage(t *testing.T) {
	logger.InitLogger()
	cfg := &config.Config{}
	const (
		feedURL = "https://example.com/fetched"
		savedID = "44444444-4444-4444-8444-444444444444"
		gone    = stubPageFetcher(`<html><head><title>Gone</title><script>var consent = 1;</script></head><body><nav><a href="/">Home</a></nav><p>Not found.</p></body></html>`)
		article = stubPageFetcher(`<html><head><title>Library</title></head><body><p>The town library closes next week while the old building is repaired, and a smaller branch lends books until it opens again.</p></body></html>`)
	)

	routes := map[string]struct {
		handler        func(*di.ApplicationComponents, *config.Config) echo.HandlerFunc
		refused        int
		accepted       int
		savedSummaries []string
	}{
		"stream": {summarization.RestHandleSummarizeFeedStream, http.StatusBadRequest, http.StatusOK, []string{savedID}},
		"sync":   {summarization.RestHandleSummarizeFeed, http.StatusInternalServerError, http.StatusOK, []string{savedID}},
		"queue":  {summarization.RestHandleSummarizeFeedQueue, http.StatusInternalServerError, http.StatusAccepted, nil},
	}

	for name, route := range routes {
		run := func(t *testing.T, page stubPageFetcher) (*httptest.ResponseRecorder, *stubStreamArticleRepo, int) {
			t.Helper()
			repo := &stubStreamArticleRepo{savedID: savedID}
			model := &stubQuotaPreProcessor{}
			e := echo.New()
			e.POST("/summarize", route.handler(&di.ApplicationComponents{
				SummarizeArticleUsecase: summarize_article_usecase.NewUsecase(repo, model, page, allowRESTFetch(), allowRESTSummary()),
			}, cfg))
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/summarize", strings.NewReader(`{"feed_url":"`+feedURL+`"}`))
			req = req.WithContext(domain.SetUserContext(t.Context(), &domain.UserContext{
				UserID: uuid.New(), Email: "test@example.com", Role: domain.UserRoleUser, TenantID: uuid.New(),
				SessionID: "test-session", LoginAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour),
			}))
			req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)
			return rec, repo, model.summarizeCalls + model.streamCalls + model.queueCalls
		}

		t.Run(name+" refuses a page without an article", func(t *testing.T) {
			rec, repo, modelCalls := run(t, gone)

			assert.Equal(t, route.refused, rec.Code, rec.Body.String())
			assert.Zero(t, modelCalls, "nothing may be summarized or queued without an article")
			assert.Empty(t, repo.savedURLs)
			assert.Empty(t, repo.savedSummaryIDs)
		})
		t.Run(name+" reads a page with an article", func(t *testing.T) {
			rec, repo, modelCalls := run(t, article)

			assert.Equal(t, route.accepted, rec.Code, rec.Body.String())
			assert.Equal(t, 1, modelCalls)
			assert.Equal(t, []string{feedURL}, repo.savedURLs)
			assert.Equal(t, route.savedSummaries, repo.savedSummaryIDs)
		})
	}
}

func TestSummarizeRoutes_PolicyRefusals(t *testing.T) {
	logger.InitLogger()
	cfg := &config.Config{}
	const feedURL = "https://readonly.example.com/a"

	routes := map[string]func(*di.ApplicationComponents, *config.Config) echo.HandlerFunc{
		"stream": summarization.RestHandleSummarizeFeedStream,
		"sync":   summarization.RestHandleSummarizeFeed,
		"queue":  summarization.RestHandleSummarizeFeedQueue,
	}

	cases := []struct {
		name       string
		fetch      stubRESTFetchPolicy
		source     stubRESTSourceUse
		wantStatus int
		wantCode   string
		wantRetry  string
	}{
		{
			name:       "reading only returns 403",
			fetch:      allowRESTFetch(),
			source:     stubRESTSourceUse{err: source_use_port.ErrReadingOnly},
			wantStatus: http.StatusForbidden,
			wantCode:   "READING_ONLY",
		},
		{
			name:       "policy lookup error returns 503",
			fetch:      allowRESTFetch(),
			source:     stubRESTSourceUse{err: &source_use_port.PolicyUnavailableError{Host: "readonly.example.com"}},
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "POLICY_UNAVAILABLE",
		},
		{
			name:       "compliance refusal returns 403",
			fetch:      stubRESTFetchPolicy{allowed: false},
			source:     allowRESTSummary(),
			wantStatus: http.StatusForbidden,
			wantCode:   "COMPLIANCE_ERROR",
		},
		{
			name:       "crawl delay returns 429 with Retry-After",
			fetch:      stubRESTFetchPolicy{err: &scraping_policy_port.CrawlDelayError{Domain: "readonly.example.com", RetryAfter: 5 * time.Second}},
			source:     allowRESTSummary(),
			wantStatus: http.StatusTooManyRequests,
			wantCode:   "RATE_LIMIT_ERROR",
			wantRetry:  "5",
		},
	}

	for routeName, handlerFn := range routes {
		for _, tc := range cases {
			t.Run(routeName+"/"+tc.name, func(t *testing.T) {
				repo := &stubStreamArticleRepo{savedID: "saved-1"}
				model := &stubQuotaPreProcessor{}
				e := echo.New()
				e.POST("/summarize", handlerFn(&di.ApplicationComponents{
					SummarizeArticleUsecase: summarize_article_usecase.NewUsecase(repo, model, stubPageFetcher("<html><body><p>"+strings.Repeat("word ", 40)+"</p></body></html>"), tc.fetch, tc.source),
				}, cfg))
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/summarize", strings.NewReader(`{"feed_url":"`+feedURL+`"}`))
				req = req.WithContext(domain.SetUserContext(t.Context(), &domain.UserContext{
					UserID: uuid.New(), Email: "test@example.com", Role: domain.UserRoleUser, TenantID: uuid.New(),
					SessionID: "test-session", LoginAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour),
				}))
				req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
				rec := httptest.NewRecorder()
				e.ServeHTTP(rec, req)

				assert.Equal(t, tc.wantStatus, rec.Code, rec.Body.String())
				assert.Contains(t, rec.Body.String(), tc.wantCode)
				assert.Zero(t, model.summarizeCalls+model.streamCalls+model.queueCalls)
				if tc.wantRetry != "" {
					assert.Equal(t, tc.wantRetry, rec.Header().Get("Retry-After"))
				}
			})
		}
	}
}
