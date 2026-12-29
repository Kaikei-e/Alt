package fetch_article_usecase

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"alt/domain"
	"alt/orchestrator/port/scraping_policy_port"
	"alt/utils/logger"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckCanFetch(t *testing.T) {
	logger.InitLogger()
	target := mustURL(t, "https://example.com/news/1")

	t.Run("allows when policy returns true", func(t *testing.T) {
		policy := policyFunc(func(string) (bool, error) { return true, nil })
		require.NoError(t, CheckCanFetch(t.Context(), policy, target))
	})

	t.Run("returns ComplianceError when policy refuses", func(t *testing.T) {
		policy := policyFunc(func(string) (bool, error) { return false, nil })
		err := CheckCanFetch(t.Context(), policy, target)
		var complianceErr *domain.ComplianceError
		require.ErrorAs(t, err, &complianceErr)
		assert.Equal(t, http.StatusForbidden, complianceErr.Code)
	})

	t.Run("returns RateLimitedError with RetryAfter on crawl delay", func(t *testing.T) {
		policy := policyFunc(func(string) (bool, error) {
			return false, &scraping_policy_port.CrawlDelayError{Domain: "example.com", RetryAfter: 7 * time.Second}
		})
		err := CheckCanFetch(t.Context(), policy, target)
		var rateErr *domain.RateLimitedError
		require.ErrorAs(t, err, &rateErr)
		assert.Equal(t, 7*time.Second, rateErr.RetryAfter)
	})

	t.Run("uses default retry after when crawl delay error has zero duration", func(t *testing.T) {
		policy := policyFunc(func(string) (bool, error) {
			return false, scraping_policy_port.ErrCrawlDelayNotElapsed
		})
		err := CheckCanFetch(t.Context(), policy, target)
		var rateErr *domain.RateLimitedError
		require.ErrorAs(t, err, &rateErr)
		assert.Equal(t, defaultCrawlDelayRetryAfter, rateErr.RetryAfter)
	})

	t.Run("defaults to allow on transient policy lookup error", func(t *testing.T) {
		policy := policyFunc(func(string) (bool, error) {
			return false, errors.New("backend unavailable")
		})
		require.NoError(t, CheckCanFetch(t.Context(), policy, target))
	})

	t.Run("panics when policy port is nil", func(t *testing.T) {
		assert.Panics(t, func() {
			_ = CheckCanFetch(context.Background(), nil, target)
		})
	})
}

type stubSourceUse struct {
	unavailable bool
	err         error
}

func (s stubSourceUse) CheckRequestedSummary(_ context.Context, _ string) error { return s.err }

func (s stubSourceUse) IsSummaryUnavailable(_ context.Context, _ string) (bool, error) {
	return s.unavailable, s.err
}

func TestArticleUsecase_IsSummaryUnavailable(t *testing.T) {
	logger.InitLogger()
	target := mustURL(t, "https://example.com/article")
	policy := policyFunc(func(string) (bool, error) { return true, nil })

	t.Run("returns true when policy says unavailable", func(t *testing.T) {
		uc := NewArticleUsecaseWithScrapingPolicy(nil, nil, emptyRepo{}, policy, stubSourceUse{unavailable: true}).(*ArticleUsecaseImpl)
		assert.True(t, uc.IsSummaryUnavailable(t.Context(), target))
	})

	t.Run("returns false when lookup fails so reading continues", func(t *testing.T) {
		uc := NewArticleUsecaseWithScrapingPolicy(nil, nil, emptyRepo{}, policy, stubSourceUse{unavailable: true, err: errors.New("boom")}).(*ArticleUsecaseImpl)
		assert.False(t, uc.IsSummaryUnavailable(t.Context(), target))
	})
}
