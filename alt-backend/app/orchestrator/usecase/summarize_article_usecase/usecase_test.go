package summarize_article_usecase

import (
	"alt/domain"
	"alt/orchestrator/port/preprocessor_summarize_port"
	"alt/orchestrator/port/scraping_policy_port"
	"alt/orchestrator/port/source_use_port"
	"alt/utils/logger"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubScrapingPolicy struct {
	allowed bool
	err     error
	called  bool
}

func (s *stubScrapingPolicy) CanFetchArticle(_ context.Context, _ string) (bool, error) {
	s.called = true
	return s.allowed, s.err
}

type stubSourceUse struct {
	checkFn func(rawURL string) error
	called  string
}

func (s *stubSourceUse) CheckRequestedSummary(_ context.Context, rawURL string) error {
	s.called = rawURL
	if s.checkFn != nil {
		return s.checkFn(rawURL)
	}
	return nil
}

func (s *stubSourceUse) IsSummaryUnavailable(_ context.Context, _ string) (bool, error) {
	return false, nil
}

func allowFetch() *stubScrapingPolicy { return &stubScrapingPolicy{allowed: true} }
func allowSummary() *stubSourceUse    { return &stubSourceUse{} }

type fakeArticleRepository struct {
	byURL        *domain.ArticleContent
	byURLErr     error
	byID         *domain.ArticleContent
	byIDErr      error
	savedID      string
	saveErr      error
	summary      *domain.FeedSummary
	summaryErr   error
	saveSumErr   error
	savedArgs    []string // articleID, userID, title, summary
	savedArticle []string // url, title, content
}

func (f *fakeArticleRepository) FetchArticleByURL(_ context.Context, _ string) (*domain.ArticleContent, error) {
	return f.byURL, f.byURLErr
}

func (f *fakeArticleRepository) FetchArticleByID(_ context.Context, _ string) (*domain.ArticleContent, error) {
	return f.byID, f.byIDErr
}

func (f *fakeArticleRepository) SaveArticle(_ context.Context, url, title, content string) (string, error) {
	f.savedArticle = []string{url, title, content}
	return f.savedID, f.saveErr
}

func (f *fakeArticleRepository) FetchArticleSummaryByArticleID(_ context.Context, _ string) (*domain.FeedSummary, error) {
	return f.summary, f.summaryErr
}

func (f *fakeArticleRepository) SaveArticleSummary(_ context.Context, articleID, userID, title, summary string) error {
	f.savedArgs = []string{articleID, userID, title, summary}
	return f.saveSumErr
}

type fakePreProcessor struct {
	summary      string
	summarizeErr error
	stream       io.ReadCloser
	streamErr    error
	jobID        string
	queueErr     error
	queuedOrigin domain.SummarizeOrigin
	status       *preprocessor_summarize_port.SummarizeStatus
	statusErr    error
}

func (f *fakePreProcessor) Summarize(_ context.Context, _, _, _ string) (string, error) {
	return f.summary, f.summarizeErr
}

func (f *fakePreProcessor) StreamSummarize(_ context.Context, _, _, _ string) (io.ReadCloser, error) {
	return f.stream, f.streamErr
}

func (f *fakePreProcessor) QueueSummarize(_ context.Context, _, _ string, origin domain.SummarizeOrigin) (string, error) {
	f.queuedOrigin = origin
	return f.jobID, f.queueErr
}

func (f *fakePreProcessor) GetSummarizeStatus(_ context.Context, _ string) (*preprocessor_summarize_port.SummarizeStatus, error) {
	return f.status, f.statusErr
}

type fakeFetcher struct {
	content *string
	err     error
	called  bool
}

func (f *fakeFetcher) FetchArticleContents(_ context.Context, _ string) (*string, error) {
	f.called = true
	return f.content, f.err
}

func TestEnsureArticle_ReturnsExisting(t *testing.T) {
	repo := &fakeArticleRepository{byURL: &domain.ArticleContent{ID: "id-1", Title: "Existing"}}
	uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), allowSummary())

	id, title, existed, err := uc.EnsureArticle(context.Background(), "https://example.com/a")

	require.NoError(t, err)
	assert.Equal(t, "id-1", id)
	assert.Equal(t, "Existing", title)
	assert.True(t, existed)
}

func TestEnsureArticle_FetchesAndSavesWhenMissing(t *testing.T) {
	html := "<html><head><title>New</title></head><body><p>The town library closes next week while the old building is repaired, and a smaller branch lends books until it opens again.</p></body></html>"
	repo := &fakeArticleRepository{savedID: "new-id"}
	fetcher := &fakeFetcher{content: &html}
	uc := NewUsecase(repo, &fakePreProcessor{}, fetcher, allowFetch(), allowSummary())

	id, _, existed, err := uc.EnsureArticle(context.Background(), "https://example.com/new")

	require.NoError(t, err)
	assert.Equal(t, "new-id", id)
	assert.False(t, existed)
}

func TestEnsureArticle_NilRepository(t *testing.T) {
	uc := NewUsecase(nil, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), allowSummary())

	_, _, _, err := uc.EnsureArticle(context.Background(), "https://example.com/a")

	require.Error(t, err)
}

func TestEnsureArticle_PropagatesFetchByURLError(t *testing.T) {
	repo := &fakeArticleRepository{byURLErr: errors.New("db down")}
	uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), allowSummary())

	_, _, _, err := uc.EnsureArticle(context.Background(), "https://example.com/a")

	require.Error(t, err)
}

func TestEnsureSummary_ReturnsCached(t *testing.T) {
	repo := &fakeArticleRepository{summary: &domain.FeedSummary{Summary: "cached summary"}}
	uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), allowSummary())

	summary, fromCache, err := uc.EnsureSummary(context.Background(), "id-1", "user-1", "Title")

	require.NoError(t, err)
	assert.True(t, fromCache)
	assert.Equal(t, "cached summary", summary)
}

func TestGetCachedSummary_And_EnsureSummary_RejectsErrorPayload(t *testing.T) {
	payloads := []struct {
		name    string
		summary string
	}{
		{
			name:    "json error payload",
			summary: `{"error": "summary generation failed"}`,
		},
		{
			name:    "sse error event payload",
			summary: "event: error\ndata: {\"error\": \"summary generation failed\"}\n\n",
		},
	}

	for _, tc := range payloads {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeArticleRepository{summary: &domain.FeedSummary{Summary: tc.summary}}
			pre := &fakePreProcessor{summary: "regenerated summary"}
			uc := NewUsecase(repo, pre, &fakeFetcher{}, allowFetch(), allowSummary())

			cached, ok := uc.GetCachedSummary(context.Background(), "id-1")
			assert.False(t, ok)
			assert.Empty(t, cached)

			summary, fromCache, err := uc.EnsureSummary(context.Background(), "id-1", "user-1", "Title")
			require.NoError(t, err)
			assert.False(t, fromCache)
			assert.Equal(t, "regenerated summary", summary)
		})
	}
}

func TestIsErrorPayloadSummary(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{
			name: "JSON error object",
			raw:  `{"error": "summary generation failed"}`,
			want: true,
		},
		{
			name: "SSE event error and data line",
			raw:  "event: error\ndata: {\"error\": \"summary generation failed\"}\n\n",
			want: true,
		},
		{
			name: "normal summary mentioning error",
			raw:  "This article discusses error handling in Go.",
			want: false,
		},
		{
			name: "empty string",
			raw:  "",
			want: false,
		},
		{
			name: "whitespace only",
			raw:  "   \n\t  ",
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsErrorPayloadSummary(tt.raw))
		})
	}
}

func TestEnsureSummary_GeneratesAndSavesWhenNotCached(t *testing.T) {
	repo := &fakeArticleRepository{}
	pre := &fakePreProcessor{summary: "fresh summary"}
	uc := NewUsecase(repo, pre, &fakeFetcher{}, allowFetch(), allowSummary())

	summary, fromCache, err := uc.EnsureSummary(context.Background(), "id-1", "user-1", "Title")

	require.NoError(t, err)
	assert.False(t, fromCache)
	assert.Equal(t, "fresh summary", summary)
	require.Len(t, repo.savedArgs, 4)
	assert.Equal(t, "id-1", repo.savedArgs[0])
	assert.Equal(t, "fresh summary", repo.savedArgs[3])
}

func TestEnsureSummary_SaveFailureDoesNotFailCall(t *testing.T) {
	repo := &fakeArticleRepository{saveSumErr: errors.New("save failed")}
	pre := &fakePreProcessor{summary: "fresh summary"}
	uc := NewUsecase(repo, pre, &fakeFetcher{}, allowFetch(), allowSummary())

	summary, fromCache, err := uc.EnsureSummary(context.Background(), "id-1", "user-1", "Title")

	require.NoError(t, err)
	assert.False(t, fromCache)
	assert.Equal(t, "fresh summary", summary)
}

func TestEnsureSummary_PropagatesSummarizeError(t *testing.T) {
	repo := &fakeArticleRepository{}
	pre := &fakePreProcessor{summarizeErr: errors.New("llm down")}
	uc := NewUsecase(repo, pre, &fakeFetcher{}, allowFetch(), allowSummary())

	_, _, err := uc.EnsureSummary(context.Background(), "id-1", "user-1", "Title")

	require.Error(t, err)
}

func TestQueueSummary_ReturnsJobID(t *testing.T) {
	pre := &fakePreProcessor{jobID: "job-1"}
	uc := NewUsecase(&fakeArticleRepository{}, pre, &fakeFetcher{}, allowFetch(), allowSummary())

	jobID, err := uc.QueueSummary(context.Background(), "id-1", "Title")

	require.NoError(t, err)
	assert.Equal(t, "job-1", jobID)
	assert.Equal(t, domain.SummarizeOriginUser, pre.queuedOrigin)
}

func TestResolveStreamArticle_FillsContentByID(t *testing.T) {
	repo := &fakeArticleRepository{byID: &domain.ArticleContent{ID: "id-1", Title: "DB Title", Content: "db content"}}
	uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), allowSummary())

	id, title, content, err := uc.ResolveStreamArticle(context.Background(), "id-1", "", "", "")

	require.NoError(t, err)
	assert.Equal(t, "id-1", id)
	assert.Equal(t, "DB Title", title)
	assert.Equal(t, "db content", content)
}

func TestResolveStreamArticle_KeepsProvidedTitleAndContent(t *testing.T) {
	repo := &fakeArticleRepository{byID: &domain.ArticleContent{ID: "id-1", Title: "DB Title", Content: "db content"}}
	uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), allowSummary())

	id, title, content, err := uc.ResolveStreamArticle(context.Background(), "id-1", "", "Given Title", "given content")

	require.NoError(t, err)
	assert.Equal(t, "id-1", id)
	assert.Equal(t, "Given Title", title)
	assert.Equal(t, "given content", content)
}

func TestResolveStreamArticle_ArticleIDNotFoundReturnsError(t *testing.T) {
	repo := &fakeArticleRepository{}
	uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), allowSummary())

	id, title, content, err := uc.ResolveStreamArticle(context.Background(), "id-1", "", "", "")

	require.ErrorIs(t, err, domain.ErrArticleNotFound)
	assert.Empty(t, id)
	assert.Empty(t, title)
	assert.Empty(t, content)

	id, title, content, errWithContent := uc.ResolveStreamArticle(context.Background(), "id-1", "", "Given Title", "injected content")

	require.ErrorIs(t, errWithContent, domain.ErrArticleNotFound)
	assert.Equal(t, err.Error(), errWithContent.Error())
	assert.Empty(t, id)
	assert.Empty(t, title)
	assert.Empty(t, content)
}

func TestResolveStreamArticle_PropagatesFetchByIDError(t *testing.T) {
	repo := &fakeArticleRepository{byIDErr: errors.New("db down")}
	uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), allowSummary())

	_, _, _, err := uc.ResolveStreamArticle(context.Background(), "id-1", "", "", "")

	require.Error(t, err)
}

func TestResolveStreamArticle_ResolvesExistingByURL(t *testing.T) {
	repo := &fakeArticleRepository{byURL: &domain.ArticleContent{ID: "id-2", Title: "Existing", Content: "existing content"}}
	uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), allowSummary())

	id, title, content, err := uc.ResolveStreamArticle(context.Background(), "", "https://example.com/a", "", "")

	require.NoError(t, err)
	assert.Equal(t, "id-2", id)
	assert.Equal(t, "Existing", title)
	assert.Equal(t, "existing content", content)
}

func TestResolveStreamArticle_SavesProvidedContentWithDefaultTitle(t *testing.T) {
	repo := &fakeArticleRepository{savedID: "new-id"}
	uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), allowSummary())

	id, title, content, err := uc.ResolveStreamArticle(context.Background(), "", "https://example.com/new", "", "provided content")

	require.NoError(t, err)
	assert.Equal(t, "new-id", id)
	assert.Equal(t, "No Title", title)
	assert.Equal(t, "provided content", content)
	require.Len(t, repo.savedArticle, 3)
	assert.Equal(t, "https://example.com/new", repo.savedArticle[0])
	assert.Equal(t, "No Title", repo.savedArticle[1])
	assert.Equal(t, "provided content", repo.savedArticle[2])
}

func TestResolveStreamArticle_FetchesAndSavesWhenNoContent(t *testing.T) {
	html := "<html><head><title>Fetched</title></head><body><p>The town library closes next week while the old building is repaired, and a smaller branch lends books until it opens again.</p></body></html>"
	repo := &fakeArticleRepository{savedID: "new-id"}
	uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{content: &html}, allowFetch(), allowSummary())

	id, title, content, err := uc.ResolveStreamArticle(context.Background(), "", "https://example.com/new", "", "")

	require.NoError(t, err)
	assert.Equal(t, "new-id", id)
	assert.Equal(t, "Fetched", title)
	assert.Contains(t, content, "The town library closes next week")
	assert.Len(t, repo.savedArticle, 3)
}

const pageWithoutArticle = `<html><head><title>Gone</title><script>var consent = 1;</script></head><body><nav><a href="/">Home</a></nav><p>Not found.</p></body></html>`

func TestResolveStreamArticle_HasNoContentWhenThePageHasNoArticle(t *testing.T) {
	html := pageWithoutArticle
	repo := &fakeArticleRepository{savedID: "new-id"}
	uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{content: &html}, allowFetch(), allowSummary())

	id, title, content, err := uc.ResolveStreamArticle(context.Background(), "", "https://example.com/gone", "", "")

	require.NoError(t, err)
	assert.Empty(t, content)
	assert.Empty(t, id)
	assert.Equal(t, "Gone", title)
	assert.Nil(t, repo.savedArticle, "a page without an article must not be saved as one")
}

func TestEnsureArticle_FailsWhenThePageHasNoArticle(t *testing.T) {
	html := pageWithoutArticle
	repo := &fakeArticleRepository{savedID: "new-id"}
	uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{content: &html}, allowFetch(), allowSummary())

	id, _, _, err := uc.EnsureArticle(context.Background(), "https://example.com/gone")

	require.ErrorContains(t, err, "article content is empty")
	assert.Empty(t, id)
	assert.Nil(t, repo.savedArticle, "a page without an article must not be saved as one")
}

func TestResolveStreamArticle_NilRepository(t *testing.T) {
	uc := NewUsecase(nil, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), allowSummary())

	_, _, _, err := uc.ResolveStreamArticle(context.Background(), "", "https://example.com/a", "", "")

	require.Error(t, err)
}

func TestStreamSummary_ReturnsStream(t *testing.T) {
	stream := io.NopCloser(strings.NewReader("data: chunk\n\n"))
	pre := &fakePreProcessor{stream: stream}
	uc := NewUsecase(&fakeArticleRepository{}, pre, &fakeFetcher{}, allowFetch(), allowSummary())

	got, err := uc.StreamSummary(context.Background(), "content", "id-1", "Title")

	require.NoError(t, err)
	assert.Equal(t, stream, got)
}

func TestStreamSummary_PropagatesError(t *testing.T) {
	pre := &fakePreProcessor{streamErr: errors.New("pre-processor down")}
	uc := NewUsecase(&fakeArticleRepository{}, pre, &fakeFetcher{}, allowFetch(), allowSummary())

	_, err := uc.StreamSummary(context.Background(), "content", "id-1", "Title")

	require.Error(t, err)
}

func TestSaveStreamedSummary_SavesViaRepository(t *testing.T) {
	repo := &fakeArticleRepository{}
	uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), allowSummary())

	err := uc.SaveStreamedSummary(context.Background(), "id-1", "user-1", "Title", "streamed summary")

	require.NoError(t, err)
	require.Len(t, repo.savedArgs, 4)
	assert.Equal(t, "id-1", repo.savedArgs[0])
	assert.Equal(t, "user-1", repo.savedArgs[1])
	assert.Equal(t, "streamed summary", repo.savedArgs[3])
}

func TestSaveStreamedSummary_PropagatesError(t *testing.T) {
	repo := &fakeArticleRepository{saveSumErr: errors.New("save failed")}
	uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), allowSummary())

	err := uc.SaveStreamedSummary(context.Background(), "id-1", "user-1", "Title", "streamed summary")

	require.Error(t, err)
}

func TestSummaryStatus_ReturnsStatus(t *testing.T) {
	pre := &fakePreProcessor{status: &preprocessor_summarize_port.SummarizeStatus{JobID: "job-1", Status: "completed"}}
	uc := NewUsecase(&fakeArticleRepository{}, pre, &fakeFetcher{}, allowFetch(), allowSummary())

	status, err := uc.SummaryStatus(context.Background(), "job-1")

	require.NoError(t, err)
	require.NotNil(t, status)
	assert.Equal(t, "completed", status.Status)
}

func TestSummarizeArticle_ChecksPolicies(t *testing.T) {
	logger.InitLogger()

	t.Run("EnsureArticle refuses reading-only before fetch", func(t *testing.T) {
		fetcher := &fakeFetcher{}
		policy := allowFetch()
		sourceUse := &stubSourceUse{checkFn: func(string) error { return source_use_port.ErrReadingOnly }}
		uc := NewUsecase(&fakeArticleRepository{}, &fakePreProcessor{}, fetcher, policy, sourceUse)

		_, _, _, err := uc.EnsureArticle(t.Context(), "https://readonly.example.com/a")
		require.ErrorIs(t, err, source_use_port.ErrReadingOnly)
		assert.False(t, policy.called)
		assert.False(t, fetcher.called)
	})

	t.Run("EnsureArticle refuses fetch on compliance error", func(t *testing.T) {
		fetcher := &fakeFetcher{}
		uc := NewUsecase(&fakeArticleRepository{}, &fakePreProcessor{}, fetcher, &stubScrapingPolicy{allowed: false}, allowSummary())

		_, _, _, err := uc.EnsureArticle(t.Context(), "https://example.com/private")
		var complianceErr *domain.ComplianceError
		require.ErrorAs(t, err, &complianceErr)
		assert.False(t, fetcher.called)
	})

	t.Run("EnsureArticle returns RateLimitedError on crawl delay", func(t *testing.T) {
		fetcher := &fakeFetcher{}
		uc := NewUsecase(&fakeArticleRepository{}, &fakePreProcessor{}, fetcher, &stubScrapingPolicy{
			err: &scraping_policy_port.CrawlDelayError{Domain: "example.com", RetryAfter: 5 * time.Second},
		}, allowSummary())

		_, _, _, err := uc.EnsureArticle(t.Context(), "https://example.com/a")
		var rateErr *domain.RateLimitedError
		require.ErrorAs(t, err, &rateErr)
		assert.False(t, fetcher.called)
	})

	t.Run("EnsureArticle skips fetch check when article already stored", func(t *testing.T) {
		policy := &stubScrapingPolicy{allowed: false}
		repo := &fakeArticleRepository{byURL: &domain.ArticleContent{ID: "id-1", URL: "https://example.com/a", Title: "Stored"}}
		uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{}, policy, allowSummary())

		id, _, existed, err := uc.EnsureArticle(t.Context(), "https://example.com/a")
		require.NoError(t, err)
		assert.Equal(t, "id-1", id)
		assert.True(t, existed)
		assert.False(t, policy.called)
	})

	t.Run("ResolveStreamArticle refuses by server-resolved article URL", func(t *testing.T) {
		sourceUse := &stubSourceUse{checkFn: func(rawURL string) error {
			if rawURL == "https://readonly.example.com/a" {
				return source_use_port.ErrReadingOnly
			}
			return nil
		}}
		repo := &fakeArticleRepository{byID: &domain.ArticleContent{ID: "id-1", URL: "https://readonly.example.com/a", Content: "body"}}
		uc := NewUsecase(repo, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), sourceUse)

		_, _, _, err := uc.ResolveStreamArticle(t.Context(), "id-1", "https://allowed.example.com/spoof", "", "")
		require.ErrorIs(t, err, source_use_port.ErrReadingOnly)
		assert.Equal(t, "https://readonly.example.com/a", sourceUse.called)
	})

	t.Run("ResolveStreamArticle checks fetch policy before fetching missing URL", func(t *testing.T) {
		fetcher := &fakeFetcher{}
		uc := NewUsecase(&fakeArticleRepository{}, &fakePreProcessor{}, fetcher, &stubScrapingPolicy{allowed: false}, allowSummary())

		_, _, _, err := uc.ResolveStreamArticle(t.Context(), "", "https://example.com/new", "", "")
		var complianceErr *domain.ComplianceError
		require.ErrorAs(t, err, &complianceErr)
		assert.False(t, fetcher.called)
	})

	t.Run("NewUsecase panics when policies nil", func(t *testing.T) {
		assert.Panics(t, func() { NewUsecase(&fakeArticleRepository{}, &fakePreProcessor{}, &fakeFetcher{}, nil, allowSummary()) })
		assert.Panics(t, func() { NewUsecase(&fakeArticleRepository{}, &fakePreProcessor{}, &fakeFetcher{}, allowFetch(), nil) })
	})
}
