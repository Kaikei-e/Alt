package job

import (
	"context"
	"fmt"
	"net/url"

	"alt/domain"
	"alt/utils/logger"
	"alt/utils/rate_limiter"
)

// retryDisabledFeeds only re-activates a feed that answers. The next poll collects its items.
func retryDisabledFeeds(ctx context.Context, store FeedCollectorStore, rateLimiter *rate_limiter.HostRateLimiter) error {
	links, err := store.ClaimDisabledFeedLinksForRetry(ctx, domain.DisabledFeedLinkRetryInterval)
	if err != nil {
		return fmt.Errorf("claim disabled feeds for retry: %w", err)
	}

	reactivated := 0
	for _, link := range links {
		if retryDisabledFeed(ctx, link.URL, store, rateLimiter) {
			reactivated++
		}
	}

	logger.Logger.InfoContext(ctx, "Auto-disabled feed retry summary",
		"due", len(links),
		"reactivated", reactivated,
		"still_disabled", len(links)-reactivated)
	return nil
}

func retryDisabledFeed(ctx context.Context, feedLink string, store FeedCollectorStore, rateLimiter *rate_limiter.HostRateLimiter) (reactivated bool) {
	feedURL, err := url.Parse(feedLink)
	if err != nil {
		logger.Logger.WarnContext(ctx, "Auto-disabled feed is still failing", "url", feedLink, "error", err)
		return false
	}

	if _, err := CollectSingleFeed(ctx, *feedURL, rateLimiter); err != nil {
		logger.Logger.WarnContext(ctx, "Auto-disabled feed is still failing", "url", feedLink, "error", err)
		handleFeedError(ctx, *feedURL, err, rateLimiter, store)
		return false
	}

	if err := store.ResetFeedLinkFailures(ctx, feedLink); err != nil {
		logger.Logger.ErrorContext(ctx, "Auto-disabled feed answered but could not be re-activated", "url", feedLink, "error", err)
		return false
	}
	logger.Logger.InfoContext(ctx, "Auto-disabled feed answered and is active again", "url", feedLink)
	return true
}
