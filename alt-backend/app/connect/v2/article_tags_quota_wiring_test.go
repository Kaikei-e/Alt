package v2

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/config"
	"alt/connect/v2/middleware"
	"alt/domain"
	"alt/gen/proto/alt/articles/v2/articlesv2connect"
	"alt/orchestrator/gateway/fetch_article_tags_gateway"
	"alt/orchestrator/usecase/fetch_article_tags_usecase"
	"alt/orchestrator/usecase/fetch_latest_article_usecase"
	"alt/orchestrator/usecase/fetch_random_subscription_usecase"
	"alt/orchestrator/usecase/stream_article_tags_usecase"
	"alt/shared/driver/mqhub_connect"
)

type tagFixture struct {
	stored      map[string]bool
	generations atomic.Int32
	failTagger  bool
	noTags      bool
	noArticle   bool
}

func (f *tagFixture) FetchArticleTags(_ context.Context, id string) ([]*domain.FeedTag, error) {
	if f.stored[id] {
		return []*domain.FeedTag{{ID: "t-" + id, TagName: "stored"}}, nil
	}
	return []*domain.FeedTag{}, nil
}

func (f *tagFixture) FetchCachedArticleTags(ctx context.Context, id string) ([]*domain.FeedTag, error) {
	return f.FetchArticleTags(ctx, id)
}

func (f *tagFixture) UpsertArticleTags(context.Context, string, string, []domain.TagUpsert) (int32, error) {
	return 1, nil
}

func (f *tagFixture) FetchArticleByID(_ context.Context, id string) (*domain.ArticleContent, error) {
	if f.noArticle {
		return nil, nil
	}
	return &domain.ArticleContent{ID: id, Title: "t", Content: "c", URL: "https://example.com/" + id, FeedID: uuid.NewString()}, nil
}

func (f *tagFixture) GetByDomain(context.Context, string) (*domain.ScrapingDomain, error) {
	status := 200
	now := time.Now()
	robots := "User-agent: *\nAllow: /\n"
	return &domain.ScrapingDomain{
		Domain:              "example.com",
		AIUse:               domain.AIUseFollowSite,
		RobotsTxtLastStatus: &status,
		RobotsTxtFetchedAt:  &now,
		RobotsTxtContent:    &robots,
	}, nil
}

func (f *tagFixture) IsEnabled() bool { return true }

func (f *tagFixture) GenerateTagsForArticle(context.Context, mqhub_connect.GenerateTagsRequest) (*mqhub_connect.GenerateTagsResponse, error) {
	f.generations.Add(1)
	if f.failTagger {
		return nil, fmt.Errorf("mq-hub unavailable")
	}
	if f.noTags {
		return &mqhub_connect.GenerateTagsResponse{Success: true}, nil
	}
	return &mqhub_connect.GenerateTagsResponse{
		Success: true,
		Tags:    []mqhub_connect.GeneratedTag{{ID: "g", Name: "generated", Confidence: 0.9}},
	}, nil
}

type randomFeedFixture struct{}

func (r *randomFeedFixture) FetchRandomSubscription(context.Context) (*domain.Feed, error) {
	return &domain.Feed{ID: uuid.New(), Title: "feed", WebsiteURL: "https://example.com"}, nil
}

func (r *randomFeedFixture) FetchLatestArticleByFeedID(context.Context, uuid.UUID) (*domain.ArticleContent, error) {
	return &domain.ArticleContent{ID: uuid.NewString(), Title: "latest"}, nil
}

func newTagWiredMux(t *testing.T, fx *tagFixture, budget, inFlight int) *http.ServeMux {
	t.Helper()
	container, cfg, logger := testDeps()
	quota := config.DefaultUserQuotaConfig()
	quota.ArticleTags = config.OperationQuotaConfig{Rate: 1, Burst: budget, Window: time.Hour, MaxInFlight: inFlight}
	limiter, err := middleware.NewUserQuotaLimiter(quota, time.Now, slog.New(slog.DiscardHandler))
	require.NoError(t, err)

	gcfg := fetch_article_tags_gateway.DefaultConfig()
	gcfg.RetryBackoff = time.Millisecond
	gw := fetch_article_tags_gateway.NewFetchArticleTagsGateway(fx, fx, fx, gcfg, limiter, fx)
	rf := &randomFeedFixture{}

	container.UserQuotaLimiter = limiter
	container.FetchArticleTagsUsecase = fetch_article_tags_usecase.NewFetchArticleTagsUsecase(gw)
	container.StreamArticleTagsUsecase = stream_article_tags_usecase.NewStreamArticleTagsUsecase(fx, gw)
	container.FetchRandomSubscriptionUsecase = fetch_random_subscription_usecase.NewFetchRandomSubscriptionUsecase(rf)
	container.FetchLatestArticleUsecase = fetch_latest_article_usecase.NewFetchLatestArticleUsecase(rf)

	mux := http.NewServeMux()
	SetupConnectHandlers(mux, container, cfg, logger)
	return mux
}

func postUnary(t *testing.T, mux *http.ServeMux, token, procedure, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, procedure, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Alt-Backend-Token", token)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func postStream(t *testing.T, mux *http.ServeMux, token, procedure, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, procedure,
		strings.NewReader(fmt.Sprintf("\x00\x00\x00\x00%c%s", byte(len(body)&0xff), body)))
	req.Header.Set("Content-Type", "application/connect+json")
	req.Header.Set("X-Alt-Backend-Token", token)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func articleBody() string { return fmt.Sprintf(`{"articleId":%q}`, uuid.NewString()) }

func TestArticleTagGeneration_FetchArticleTagsConnectIsBoundedByBudget(t *testing.T) {
	fx := &tagFixture{stored: map[string]bool{}}
	mux := newTagWiredMux(t, fx, 3, 4)
	token := issueTestBackendToken(t)

	refused := 0
	for i := 0; i < 6; i++ {
		rec := postUnary(t, mux, token, articlesv2connect.ArticleServiceFetchArticleTagsProcedure, articleBody())
		if rec.Code == http.StatusTooManyRequests {
			refused++
			assert.NotEmpty(t, rec.Header().Get("Retry-After"))
		} else {
			assert.Equal(t, http.StatusOK, rec.Code)
		}
	}
	assert.Equal(t, int32(3), fx.generations.Load())
	assert.Equal(t, 3, refused)
}

func TestArticleTagGeneration_StreamArticleTagsIsBoundedByBudget(t *testing.T) {
	fx := &tagFixture{stored: map[string]bool{}}
	mux := newTagWiredMux(t, fx, 3, 4)
	token := issueTestBackendToken(t)

	refused := 0
	for i := 0; i < 6; i++ {
		rec := postStream(t, mux, token, articlesv2connect.ArticleServiceStreamArticleTagsProcedure, articleBody())
		if strings.Contains(rec.Body.String(), "resource_exhausted") {
			refused++
		}
	}
	assert.Equal(t, int32(3), fx.generations.Load())
	assert.Equal(t, 3, refused)
}

func TestArticleTagGeneration_FetchRandomFeedFallsBackToStoredTags(t *testing.T) {
	fx := &tagFixture{stored: map[string]bool{}}
	mux := newTagWiredMux(t, fx, 3, 4)
	token := issueTestBackendToken(t)

	withGenerated := 0
	for i := 0; i < 6; i++ {
		rec := postUnary(t, mux, token, articlesv2connect.ArticleServiceFetchRandomFeedProcedure, `{}`)
		require.Equal(t, http.StatusOK, rec.Code, "a refused generation must not fail the feed")
		if strings.Contains(rec.Body.String(), "generated") {
			withGenerated++
		}
	}
	assert.Equal(t, int32(3), fx.generations.Load())
	assert.Equal(t, 3, withGenerated)
}

func TestArticleTagGeneration_StoredReadsConsumeNothing(t *testing.T) {
	fx := &tagFixture{stored: map[string]bool{}}
	mux := newTagWiredMux(t, fx, 1, 1)
	token := issueTestBackendToken(t)

	for i := 0; i < 30; i++ {
		id := uuid.NewString()
		fx.stored[id] = true
		body := fmt.Sprintf(`{"articleId":%q}`, id)
		stream := postStream(t, mux, token, articlesv2connect.ArticleServiceStreamArticleTagsProcedure, body)
		assert.NotContains(t, stream.Body.String(), "resource_exhausted")
		assert.Contains(t, stream.Body.String(), "stored")
		unary := postUnary(t, mux, token, articlesv2connect.ArticleServiceFetchArticleTagsProcedure, body)
		assert.Equal(t, http.StatusOK, unary.Code)
	}
	assert.Equal(t, int32(0), fx.generations.Load())

	// The single token is still there for a real miss.
	rec := postUnary(t, mux, token, articlesv2connect.ArticleServiceFetchArticleTagsProcedure, articleBody())
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, int32(1), fx.generations.Load())
}

func TestArticleTagGeneration_SlotIsReleasedAfterGeneratorFailure(t *testing.T) {
	fx := &tagFixture{stored: map[string]bool{}, failTagger: true}
	mux := newTagWiredMux(t, fx, 10, 1)
	token := issueTestBackendToken(t)

	for i := 0; i < 5; i++ {
		rec := postUnary(t, mux, token, articlesv2connect.ArticleServiceFetchArticleTagsProcedure, articleBody())
		assert.NotEqual(t, http.StatusTooManyRequests, rec.Code, "call %d: a failed generation must free the single slot", i)
	}
	assert.Equal(t, int32(10), fx.generations.Load(), "every call reaches the generator, twice")
}

func TestArticleTagGeneration_StreamTellsAFailureFromAnArticleWithoutTags(t *testing.T) {
	for name, tc := range map[string]struct {
		fx          *tagFixture
		wantEvent   string
		wantMessage string
	}{
		"the generator is down": {
			fx:          &tagFixture{failTagger: true},
			wantEvent:   "EVENT_TYPE_ERROR",
			wantMessage: "Tag generation failed. Please try again.",
		},
		"the article cannot be found": {
			fx:          &tagFixture{noArticle: true},
			wantEvent:   "EVENT_TYPE_ERROR",
			wantMessage: "Article not found",
		},
		"the generator found no tags": {
			fx:          &tagFixture{noTags: true},
			wantEvent:   "EVENT_TYPE_COMPLETED",
			wantMessage: "No tags generated",
		},
	} {
		t.Run(name, func(t *testing.T) {
			mux := newTagWiredMux(t, tc.fx, 10, 1)

			rec := postStream(t, mux, issueTestBackendToken(t), articlesv2connect.ArticleServiceStreamArticleTagsProcedure, articleBody())

			body := rec.Body.String()
			assert.Contains(t, body, tc.wantEvent)
			assert.Contains(t, body, tc.wantMessage)
			assert.NotContains(t, body, "mq-hub unavailable", "the cause stays in the log")
			assert.NotContains(t, body, `"error":{`, "the stream itself ends normally")
		})
	}
}

func TestArticleTagGeneration_FetchTellsAFailureFromAnArticleWithoutTags(t *testing.T) {
	for name, tc := range map[string]struct {
		fx       *tagFixture
		wantCode int
	}{
		"the generator is down":       {fx: &tagFixture{failTagger: true}, wantCode: http.StatusInternalServerError},
		"the article cannot be found": {fx: &tagFixture{noArticle: true}, wantCode: http.StatusNotFound},
		"the generator found no tags": {fx: &tagFixture{noTags: true}, wantCode: http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			mux := newTagWiredMux(t, tc.fx, 10, 1)

			rec := postUnary(t, mux, issueTestBackendToken(t), articlesv2connect.ArticleServiceFetchArticleTagsProcedure, articleBody())

			assert.Equal(t, tc.wantCode, rec.Code)
			assert.NotContains(t, rec.Body.String(), "mq-hub unavailable", "the cause stays in the log")
		})
	}
}

func TestArticleTagGeneration_AFailureDoesNotFailTheRandomFeed(t *testing.T) {
	mux := newTagWiredMux(t, &tagFixture{failTagger: true}, 10, 1)

	rec := postUnary(t, mux, issueTestBackendToken(t), articlesv2connect.ArticleServiceFetchRandomFeedProcedure, `{}`)

	assert.Equal(t, http.StatusOK, rec.Code)
}
