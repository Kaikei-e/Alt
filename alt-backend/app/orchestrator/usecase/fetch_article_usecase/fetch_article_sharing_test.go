package fetch_article_usecase

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"alt/domain"
	"alt/orchestrator/port/scraping_policy_port"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var sharingReader = domain.UserContext{UserID: uuid.MustParse("00000000-0000-0000-0000-000000000001")}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(raw)
	require.NoError(t, err)
	return parsed
}

// rememberingRepo holds no article and remembers a declined domain, as the table does.
type rememberingRepo struct {
	ArticleRepository
	declined map[string]bool
}

func (r *rememberingRepo) FetchArticleByURL(context.Context, string) (*domain.ArticleContent, error) {
	return nil, nil
}

func (r *rememberingRepo) IsDomainDeclined(_ context.Context, _, domainName string) (bool, error) {
	return r.declined[domainName], nil
}

func (r *rememberingRepo) SaveDeclinedDomain(_ context.Context, _, domainName string) error {
	r.declined[domainName] = true
	return nil
}

func (r *rememberingRepo) SaveArticle(context.Context, string, string, string) (string, error) {
	return "article-1", nil
}

func (r *rememberingRepo) SaveArticleHead(context.Context, string, string, string) error { return nil }

type policyFunc func(articleURL string) (bool, error)

func (f policyFunc) CanFetchArticle(_ context.Context, articleURL string) (bool, error) {
	return f(articleURL)
}

type fetcherFunc func(ctx context.Context) (*string, error)

func (f fetcherFunc) FetchArticleContents(ctx context.Context, _ string) (*string, error) {
	return f(ctx)
}

func articlePage() *string {
	page := "<html><body><article><p>" + strings.Repeat("A sentence of the article. ", 20) + "</p></article></body></html>"
	return &page
}

func TestFetchCompliantArticle_ARefusedPathDoesNotCloseTheWholeSite(t *testing.T) {
	uc := NewArticleUsecaseWithScrapingPolicy(
		fetcherFunc(func(context.Context) (*string, error) { return articlePage(), nil }), nil,
		&rememberingRepo{declined: map[string]bool{"read-before.example.com": true}},
		policyFunc(func(articleURL string) (bool, error) { return !strings.Contains(articleURL, "/private/"), nil }))

	_, _, _, err := uc.FetchCompliantArticle(t.Context(), mustURL(t, "https://example.com/private/a"), sharingReader)
	var refused *domain.ComplianceError
	require.ErrorAs(t, err, &refused)

	content, _, _, err := uc.FetchCompliantArticle(t.Context(), mustURL(t, "https://example.com/news/b"), sharingReader)
	require.NoError(t, err, "robots.txt refuses /private/ only")
	assert.NotEmpty(t, content)

	_, _, _, err = uc.FetchCompliantArticle(t.Context(), mustURL(t, "https://read-before.example.com/news/c"), sharingReader)
	require.NoError(t, err, "a refusal recorded earlier must not outlive the rule it came from")

	_, _, _, err = uc.FetchCompliantArticle(t.Context(), mustURL(t, "https://example.com/private/a"), sharingReader)
	require.ErrorAs(t, err, &refused, "the refused path stays refused")
}

// The warm holds both the host's turn and the publisher's crawl-delay window.
func TestFetchCompliantArticle_OpeningAnArticleBeingWarmedJoinsTheWarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		granted := false
		policy := policyFunc(func(string) (bool, error) {
			if granted {
				return false, &scraping_policy_port.CrawlDelayError{Domain: "example.com", RetryAfter: 10 * time.Second}
			}
			granted = true
			return true, nil
		})
		reader := NewArticleUsecaseWithScrapingPolicy(
			fetcherFunc(func(context.Context) (*string, error) {
				return nil, &domain.RateLimitedError{Message: "busy", RetryAfter: 7 * time.Second}
			}), nil, &rememberingRepo{}, policy)
		warm := NewPrefetchArticleUsecase(reader, fetcherFunc(func(context.Context) (*string, error) {
			time.Sleep(time.Second)
			return articlePage(), nil
		}))
		article := mustURL(t, "https://example.com/news/a")

		warmed := make(chan error, 1)
		go func() {
			_, _, _, err := warm.FetchCompliantArticle(t.Context(), article, sharingReader)
			warmed <- err
		}()
		synctest.Wait()

		content, _, _, err := reader.FetchCompliantArticle(t.Context(), article, sharingReader)
		require.NoError(t, err)
		assert.NotEmpty(t, content)
		require.NoError(t, <-warmed)
	})
}
