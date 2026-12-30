package fetch_article_usecase

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"alt/domain"
	"alt/orchestrator/port/scraping_policy_port"
	"alt/utils/logger"
)

func CheckCanFetch(ctx context.Context, policy scraping_policy_port.ScrapingPolicyPort, targetURL *url.URL) error {
	if policy == nil {
		panic("fetch_article_usecase: scraping policy port is required")
	}
	urlStr := targetURL.String()
	allowed, policyErr := policy.CanFetchArticle(ctx, urlStr)
	switch {
	case errors.Is(policyErr, scraping_policy_port.ErrCrawlDelayNotElapsed):
		retryAfter := defaultCrawlDelayRetryAfter
		var crawlErr *scraping_policy_port.CrawlDelayError
		if errors.As(policyErr, &crawlErr) && crawlErr.RetryAfter > 0 {
			retryAfter = crawlErr.RetryAfter
		}
		logger.Logger.InfoContext(ctx, "Crawl delay not elapsed, asking the client to retry",
			"url", urlStr, "domain", targetURL.Hostname(), "retry_after", retryAfter)
		return &domain.RateLimitedError{
			Message:    "This site asks us to wait between requests. Please try again shortly.",
			RetryAfter: retryAfter,
		}
	case policyErr != nil:
		logger.Logger.WarnContext(ctx, "ScrapingPolicy check failed, defaulting to ALLOWED", "error", policyErr, "url", urlStr)
		return nil
	case !allowed:
		logger.Logger.InfoContext(ctx, "Access denied by scraping policy", "url", urlStr)
		return &domain.ComplianceError{Code: http.StatusForbidden, Message: "The request was declined. Please visit the site."}
	default:
		return nil
	}
}
