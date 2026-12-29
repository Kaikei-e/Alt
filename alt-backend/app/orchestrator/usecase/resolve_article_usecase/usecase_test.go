package resolve_article_usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/domain"
	"alt/orchestrator/port/scraping_policy_port"
	"alt/orchestrator/port/source_use_port"
	"alt/utils/logger"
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

type stubArticleRepo struct {
	byID    *domain.ArticleContent
	byURL   *domain.ArticleContent
	savedID string
	err     error

	askedID  string
	askedURL string
	savedURL string
}

func (s *stubArticleRepo) FetchArticleByID(_ context.Context, articleID string) (*domain.ArticleContent, error) {
	s.askedID = articleID
	return s.byID, s.err
}

func (s *stubArticleRepo) FetchArticleByURL(_ context.Context, articleURL string) (*domain.ArticleContent, error) {
	s.askedURL = articleURL
	return s.byURL, s.err
}

func (s *stubArticleRepo) SaveArticle(_ context.Context, url, _, _ string) (string, error) {
	s.savedURL = url
	return s.savedID, s.err
}

type stubExtractor struct {
	content string
	title   string
	err     error
	url     string
}

func (s *stubExtractor) ExtractArticleContent(_ context.Context, urlStr string) (string, string, error) {
	s.url = urlStr
	return s.content, s.title, s.err
}

func TestResolveArticle_DBContentPrioritizedOverRequestContent(t *testing.T) {
	articleID := "test-article-id-123"
	repo := &stubArticleRepo{
		byID: &domain.ArticleContent{
			ID:      articleID,
			Title:   "DB Title",
			Content: "This is clean content from database",
			URL:     "https://example.com/article",
		},
	}
	uc := NewWithPolicies(repo, &stubExtractor{}, allowFetch(), allowSummary())

	requestContent := "<html><body>This is raw HTML content from request that should be IGNORED</body></html>"
	resolvedArticleID, resolvedTitle, resolvedContent, err := uc.ResolveArticle(context.Background(), "", articleID, requestContent, "")

	require.NoError(t, err)
	assert.Equal(t, articleID, resolvedArticleID)
	assert.Equal(t, "DB Title", resolvedTitle, "Title should come from the stored article")
	assert.Equal(t, "This is clean content from database", resolvedContent, "Stored content wins over request content")
	assert.Equal(t, articleID, repo.askedID)
}

func TestResolveArticle_FallbackToRequestContentWhenDBEmpty(t *testing.T) {
	articleID := "test-article-id-456"
	repo := &stubArticleRepo{
		byID: &domain.ArticleContent{
			ID:      articleID,
			Title:   "DB Title",
			Content: "",
			URL:     "https://example.com/article",
		},
	}
	uc := NewWithPolicies(repo, &stubExtractor{}, allowFetch(), allowSummary())

	requestContent := "Request content as fallback"
	resolvedArticleID, resolvedTitle, resolvedContent, err := uc.ResolveArticle(context.Background(), "", articleID, requestContent, "Request Title")

	require.NoError(t, err)
	assert.Equal(t, articleID, resolvedArticleID)
	assert.Equal(t, "Request Title", resolvedTitle, "Should use provided title when DB title would be overwritten by empty string")
	assert.Equal(t, requestContent, resolvedContent, "Should fallback to request content when stored content is empty")
}

func TestResolveArticle_ErrorWhenDBEmptyAndNoRequestContent(t *testing.T) {
	articleID := "test-article-id-789"
	repo := &stubArticleRepo{
		byID: &domain.ArticleContent{
			ID:      articleID,
			Title:   "DB Title",
			Content: "",
			URL:     "https://example.com/article",
		},
	}
	uc := NewWithPolicies(repo, &stubExtractor{}, allowFetch(), allowSummary())

	resolvedArticleID, resolvedTitle, resolvedContent, err := uc.ResolveArticle(context.Background(), "", articleID, "", "")

	require.Error(t, err, "Should return error when both the stored article and the request are empty")
	assert.Contains(t, err.Error(), "content is empty")
	assert.Empty(t, resolvedArticleID)
	assert.Empty(t, resolvedTitle)
	assert.Empty(t, resolvedContent)
}

func TestResolveArticle_ReturnsNotFoundWhenArticleNotInDB(t *testing.T) {
	repo := &stubArticleRepo{byID: nil}
	uc := NewWithPolicies(repo, &stubExtractor{}, allowFetch(), allowSummary())

	articleID := "non-existent-article-id"
	resolvedArticleID, resolvedTitle, resolvedContent, err := uc.ResolveArticle(context.Background(), "", articleID, "Fallback content when article not in DB", "Request Title")

	require.ErrorIs(t, err, domain.ErrArticleNotFound)
	assert.Empty(t, resolvedArticleID)
	assert.Empty(t, resolvedTitle)
	assert.Empty(t, resolvedContent)

	resolvedArticleID, resolvedTitle, resolvedContent, errWithoutContent := uc.ResolveArticle(context.Background(), "", articleID, "", "")
	require.ErrorIs(t, errWithoutContent, domain.ErrArticleNotFound)
	assert.Equal(t, err.Error(), errWithoutContent.Error())
	assert.Empty(t, resolvedArticleID)
	assert.Empty(t, resolvedTitle)
	assert.Empty(t, resolvedContent)
}

func TestResolveArticle_RequiresFeedURLOrArticleID(t *testing.T) {
	uc := NewWithPolicies(&stubArticleRepo{}, &stubExtractor{}, allowFetch(), allowSummary())
	_, _, _, err := uc.ResolveArticle(context.Background(), "", "", "", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "feed_url or article_id is required")
}

func TestResolveArticle_ExistingArticleByURL(t *testing.T) {
	repo := &stubArticleRepo{
		byURL: &domain.ArticleContent{
			ID:      "url-article-id",
			Title:   "URL Title",
			Content: "URL Content",
		},
	}
	uc := NewWithPolicies(repo, &stubExtractor{}, allowFetch(), allowSummary())
	id, title, content, err := uc.ResolveArticle(context.Background(), "https://example.com/feed", "", "", "")
	require.NoError(t, err)
	assert.Equal(t, "url-article-id", id)
	assert.Equal(t, "URL Title", title)
	assert.Equal(t, "URL Content", content)
}

func TestResolveArticle_SavesContentWhenProvided(t *testing.T) {
	repo := &stubArticleRepo{
		savedID: "new-article-id",
	}
	uc := NewWithPolicies(repo, &stubExtractor{}, allowFetch(), allowSummary())
	id, title, content, err := uc.ResolveArticle(context.Background(), "https://example.com/feed", "", "Custom Content", "Custom Title")
	require.NoError(t, err)
	assert.Equal(t, "new-article-id", id)
	assert.Equal(t, "Custom Title", title)
	assert.Equal(t, "Custom Content", content)
	assert.Equal(t, "https://example.com/feed", repo.savedURL)
}

func TestResolveArticle_FetchesViaExtractorWhenContentEmpty(t *testing.T) {
	repo := &stubArticleRepo{
		savedID: "extracted-article-id",
	}
	extractor := &stubExtractor{
		content: "Extracted Body",
		title:   "Extracted Title",
	}
	uc := NewWithPolicies(repo, extractor, allowFetch(), allowSummary())
	id, title, content, err := uc.ResolveArticle(context.Background(), "https://example.com/feed", "", "", "")
	require.NoError(t, err)
	assert.Equal(t, "extracted-article-id", id)
	assert.Equal(t, "Extracted Title", title)
	assert.Equal(t, "Extracted Body", content)
	assert.Equal(t, "https://example.com/feed", extractor.url)
	assert.Equal(t, "https://example.com/feed", repo.savedURL)
}

func TestResolveArticle_SavesNothingWhenThePageHasNoArticle(t *testing.T) {
	repo := &stubArticleRepo{savedID: "must-not-be-used"}
	uc := NewWithPolicies(repo, &stubExtractor{title: "Gone"}, allowFetch(), allowSummary())

	id, title, content, err := uc.ResolveArticle(context.Background(), "https://example.com/gone", "", "", "")

	require.NoError(t, err)
	assert.Empty(t, content)
	assert.Empty(t, id)
	assert.Equal(t, "Gone", title)
	assert.Empty(t, repo.savedURL, "a page without an article must not be saved as one")
}

func TestResolveArticle_ExtractorError(t *testing.T) {
	repo := &stubArticleRepo{}
	extractor := &stubExtractor{
		err: errors.New("network failure"),
	}
	uc := NewWithPolicies(repo, extractor, allowFetch(), allowSummary())
	_, _, _, err := uc.ResolveArticle(context.Background(), "https://example.com/feed", "", "", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to fetch article content")
}

func TestResolveArticle_ChecksScrapingPolicyBeforeExtracting(t *testing.T) {
	logger.InitLogger()
	t.Run("compliance refusal prevents extract", func(t *testing.T) {
		extractor := &stubExtractor{content: "body", title: "title"}
		policy := &stubScrapingPolicy{allowed: false}
		uc := NewWithPolicies(&stubArticleRepo{}, extractor, policy, allowSummary())

		_, _, _, err := uc.ResolveArticle(t.Context(), "https://example.com/private", "", "", "")

		var complianceErr *domain.ComplianceError
		require.ErrorAs(t, err, &complianceErr)
		assert.Empty(t, extractor.url)
		assert.True(t, policy.called)
	})

	t.Run("crawl delay prevents extract", func(t *testing.T) {
		extractor := &stubExtractor{content: "body", title: "title"}
		policy := &stubScrapingPolicy{err: &scraping_policy_port.CrawlDelayError{Domain: "example.com", RetryAfter: 8 * time.Second}}
		uc := NewWithPolicies(&stubArticleRepo{}, extractor, policy, allowSummary())

		_, _, _, err := uc.ResolveArticle(t.Context(), "https://example.com/a", "", "", "")

		var rateErr *domain.RateLimitedError
		require.ErrorAs(t, err, &rateErr)
		assert.Equal(t, 8*time.Second, rateErr.RetryAfter)
		assert.Empty(t, extractor.url)
	})

	t.Run("stored article does not check fetch policy", func(t *testing.T) {
		policy := &stubScrapingPolicy{allowed: false}
		repo := &stubArticleRepo{byID: &domain.ArticleContent{ID: "a1", URL: "https://example.com/a", Content: "stored body"}}
		uc := NewWithPolicies(repo, &stubExtractor{}, policy, allowSummary())

		_, _, _, err := uc.ResolveArticle(t.Context(), "", "a1", "", "")
		require.NoError(t, err)
		assert.False(t, policy.called)
	})
}

func TestResolveArticle_SummaryRefusalUsesServerResolvedURL(t *testing.T) {
	logger.InitLogger()
	t.Run("refuses by stored article URL even if client sends allowed feed_url", func(t *testing.T) {
		sourceUse := &stubSourceUse{checkFn: func(rawURL string) error {
			if rawURL == "https://readonly.example.com/a" {
				return source_use_port.ErrReadingOnly
			}
			return nil
		}}
		repo := &stubArticleRepo{byID: &domain.ArticleContent{
			ID:      "a1",
			URL:     "https://readonly.example.com/a",
			Content: "stored body",
		}}
		extractor := &stubExtractor{}
		uc := NewWithPolicies(repo, extractor, allowFetch(), sourceUse)

		_, _, _, err := uc.ResolveArticleForSummary(t.Context(), "https://allowed.example.com/spoof", "a1", "", "")
		require.ErrorIs(t, err, source_use_port.ErrReadingOnly)
		assert.Equal(t, "https://readonly.example.com/a", sourceUse.called)
		assert.Empty(t, extractor.url)
	})

	t.Run("refuses before extracting missing article", func(t *testing.T) {
		sourceUse := &stubSourceUse{checkFn: func(string) error { return source_use_port.ErrReadingOnly }}
		policy := allowFetch()
		extractor := &stubExtractor{}
		uc := NewWithPolicies(&stubArticleRepo{}, extractor, policy, sourceUse)

		_, _, _, err := uc.ResolveArticleForSummary(t.Context(), "https://readonly.example.com/new", "", "", "")
		require.ErrorIs(t, err, source_use_port.ErrReadingOnly)
		assert.False(t, policy.called)
		assert.Empty(t, extractor.url)
	})

	t.Run("panics when policy deps nil", func(t *testing.T) {
		assert.Panics(t, func() { NewWithPolicies(&stubArticleRepo{}, &stubExtractor{}, nil, allowSummary()) })
		assert.Panics(t, func() { NewWithPolicies(&stubArticleRepo{}, &stubExtractor{}, allowFetch(), nil) })
	})
}
