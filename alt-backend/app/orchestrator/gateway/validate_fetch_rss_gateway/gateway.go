package validate_fetch_rss_gateway

import (
	"alt/domain"
	"alt/utils"
	"alt/utils/logger"
	"alt/utils/metrics"
	"alt/utils/rate_limiter"
	"alt/utils/resilience"
	"alt/utils/security"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"alt/orchestrator/gateway/register_feed_gateway"

	"github.com/mmcdole/gofeed"
	"golang.org/x/sync/singleflight"
)

// ValidateAndFetchRSSGateway validates an RSS URL and fetches the feed in a single
// operation. This is the external HTTP boundary for feed registration.
type ValidateAndFetchRSSGateway struct {
	feedFetcher      register_feed_gateway.RSSFeedFetcher
	urlValidator     *security.URLSecurityValidator
	circuitBreaker   *resilience.SimpleCircuitBreaker
	metricsCollector *metrics.BasicMetricsCollector
	fetchSem         chan struct{}
	sfGroup          singleflight.Group // deduplicates concurrent fetches for the same URL
	// rateLimiter throttles the external feed fetch per host (CLAUDE.md rule 2).
	// Injected in production; nil only in the WithFetcher test constructor, whose
	// fetcher is a mock that performs no real external call.
	rateLimiter *rate_limiter.HostRateLimiter
}

// NewValidateAndFetchRSSGateway builds the production gateway. rateLimiter is the
// process-wide host limiter (shared with the harvester's feed collector) so
// feed-registration fetches obey the same per-host 5s floor as scheduled polls.
func NewValidateAndFetchRSSGateway(rateLimiter *rate_limiter.HostRateLimiter) *ValidateAndFetchRSSGateway {
	if rateLimiter == nil {
		panic("validate_fetch_rss_gateway: HostRateLimiter is required (CLAUDE.md rule 2) — wire infra.RateLimiter at composition root")
	}
	semSize := 50
	if v := os.Getenv("FEED_FETCH_CONCURRENCY"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			semSize = n
		}
	}
	return &ValidateAndFetchRSSGateway{
		feedFetcher:      register_feed_gateway.NewDefaultRSSFeedFetcher(),
		urlValidator:     security.NewURLSecurityValidator(),
		circuitBreaker:   resilience.NewSimpleCircuitBreaker(resilience.DefaultCircuitBreakerConfig()),
		metricsCollector: metrics.NewBasicMetricsCollector(),
		fetchSem:         make(chan struct{}, semSize),
		rateLimiter:      rateLimiter,
	}
}

// NewValidateAndFetchRSSGatewayWithFetcher creates a gateway with a custom fetcher (for testing).
// The rate limiter is left nil: the injected fetcher is a mock, so there is no
// real external call to throttle.
func NewValidateAndFetchRSSGatewayWithFetcher(fetcher register_feed_gateway.RSSFeedFetcher) *ValidateAndFetchRSSGateway {
	return &ValidateAndFetchRSSGateway{
		feedFetcher:      fetcher,
		urlValidator:     security.NewURLSecurityValidator(),
		circuitBreaker:   resilience.NewSimpleCircuitBreaker(resilience.DefaultCircuitBreakerConfig()),
		metricsCollector: metrics.NewBasicMetricsCollector(),
		fetchSem:         make(chan struct{}, 50),
	}
}

func (g *ValidateAndFetchRSSGateway) ValidateAndFetch(ctx context.Context, link string) (*domain.ParsedFeed, error) {
	start := time.Now()

	// URL security validation (SSRF check)
	if g.urlValidator != nil {
		if err := g.urlValidator.ValidateRSSURL(link); err != nil {
			g.metricsCollector.RecordFailure()
			g.metricsCollector.RecordResponseTime(time.Since(start))
			logger.SafeWarnContext(ctx, "URL security validation failed", "url", link, "error", err.Error())
			return nil, &domain.FeedRegistrationError{Reason: domain.FeedURLRefused, Message: "This URL cannot be used for a feed.", Cause: err}
		}
	}

	// singleflight: deduplicate concurrent fetches for the same URL
	val, err, shared := g.sfGroup.Do(link, func() (interface{}, error) {
		// Semaphore: limit concurrent external fetches
		select {
		case g.fetchSem <- struct{}{}:
			defer func() { <-g.fetchSem }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}

		// The breaker is shared by every site, so it only counts sites that did not
		// answer: a 404 or a page that is not a feed says nothing about the next one.
		var result *domain.ParsedFeed
		var fetchErr error
		breakerErr := g.circuitBreaker.Execute(ctx, func() error {
			result, fetchErr = g.fetch(ctx, link)
			if isUnreachable(fetchErr) {
				return fetchErr
			}
			return nil
		})
		if fetchErr != nil {
			return nil, fetchErr
		}
		if breakerErr != nil {
			return nil, &domain.RateLimitedError{
				Message:    "Alt cannot check new feeds right now. Please try again in a minute.",
				RetryAfter: time.Minute,
			}
		}
		return result, nil
	})

	responseTime := time.Since(start)
	g.metricsCollector.RecordResponseTime(responseTime)

	if err != nil {
		g.metricsCollector.RecordFailure()
		logger.SafeErrorContext(ctx, "RSS feed validation+fetch failed", "url", link, "error", err.Error(), "response_time", responseTime)
		return nil, err
	}

	result := val.(*domain.ParsedFeed)
	if shared {
		logger.SafeInfoContext(ctx, "RSS feed fetch deduplicated via singleflight", "url", link, "response_time", responseTime)
	}
	g.metricsCollector.RecordSuccess()
	logger.SafeInfoContext(ctx, "RSS feed validation+fetch successful", "url", link, "items", len(result.Items), "response_time", responseTime)
	return result, nil
}

func (g *ValidateAndFetchRSSGateway) fetch(ctx context.Context, link string) (*domain.ParsedFeed, error) {
	parsedURL, err := url.Parse(link)
	if err != nil {
		return nil, errors.New("invalid URL format")
	}
	if parsedURL.Scheme == "" {
		return nil, errors.New("URL must include a scheme (http or https)")
	}

	// Rule 2: throttle the external fetch per host, shared with the
	// harvester's feed collector. Skipped for FEED_ALLOWED_HOSTS hosts —
	// operator-trusted internal/test sources are not third-party publishers
	// the politeness interval protects, the same escape hatch the SSRF guard
	// and CheckRedirect already honor. Also nil under the WithFetcher test
	// constructor (mock fetcher, no real external call).
	if g.rateLimiter != nil && !security.IsFeedHostAllowed(parsedURL.Hostname()) {
		if waitErr := g.rateLimiter.WaitForHost(ctx, link); waitErr != nil {
			return nil, g.hostTurnError(link, waitErr)
		}
	}

	feed, err := g.feedFetcher.FetchRSSFeed(ctx, link)
	if err != nil {
		return nil, classifyFetchError(err)
	}

	feedLink := feed.FeedLink
	if feedLink == "" {
		feedLink = link
	}

	// Convert gofeed items to domain FeedItems
	items := make([]*domain.FeedItem, 0, len(feed.Items))
	for _, item := range feed.Items {
		fi := &domain.FeedItem{
			Title:       item.Title,
			Description: item.Description,
			Link:        utils.FeedItemURL(item.Link, item.GUID),
			Published:   item.Published,
			Links:       item.Links,
		}
		if item.PublishedParsed != nil {
			fi.PublishedParsed = *item.PublishedParsed
		}
		if item.Author != nil {
			fi.Author = domain.Author{Name: item.Author.Name}
			fi.Authors = []domain.Author{{Name: item.Author.Name}}
		}
		items = append(items, fi)
	}

	return &domain.ParsedFeed{FeedLink: feedLink, Items: items}, nil
}

// hostTurnError keeps our own politeness gate apart from the site's answers.
func (g *ValidateAndFetchRSSGateway) hostTurnError(link string, err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	return &domain.RateLimitedError{
		Message:    "Alt visited this site moments ago. Please try again shortly.",
		RetryAfter: g.rateLimiter.RetryAfterOf(err, link),
	}
}

func isUnreachable(err error) bool {
	var rejected *domain.FeedRegistrationError
	return errors.As(err, &rejected) && rejected.Reason == domain.FeedSiteUnreachable
}

// classifyFetchError turns a failed fetch into the reason the reader is shown.
func classifyFetchError(err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	rejected := func(reason domain.FeedRejection, message string) error {
		return &domain.FeedRegistrationError{Reason: reason, Message: message, Cause: err}
	}

	var httpErr gofeed.HTTPError
	if errors.As(err, &httpErr) {
		status := httpErr.StatusCode
		switch status {
		case http.StatusNotFound, http.StatusGone:
			return rejected(domain.FeedNotFound, fmt.Sprintf("No feed was found at this URL (%d).", status))
		case http.StatusUnauthorized, http.StatusForbidden:
			return rejected(domain.FeedAccessRefused, fmt.Sprintf("The site refused access to this feed (%d).", status))
		case http.StatusTooManyRequests:
			return rejected(domain.FeedSiteRateLimited, fmt.Sprintf("The site is limiting requests (%d). Please try again later.", status))
		default:
			return rejected(domain.FeedSiteFailed, fmt.Sprintf("The site answered with an error (%d). Please try again later.", status))
		}
	}

	var blocked *security.ValidationError
	if errors.As(err, &blocked) {
		return rejected(domain.FeedURLRefused, "This URL leads to an address Alt does not visit.")
	}
	var certErr *tls.CertificateVerificationError
	if errors.As(err, &certErr) {
		return rejected(domain.FeedSiteMisconfigured, "The site's certificate is not valid.")
	}
	if errors.Is(err, register_feed_gateway.ErrTooManyRedirects) {
		return rejected(domain.FeedSiteMisconfigured, "This URL redirects too many times.")
	}
	if errors.Is(err, gofeed.ErrResponseTooLarge) {
		return rejected(domain.FeedNotRecognized, "This feed is too large to read.")
	}

	var urlErr *url.Error
	var netErr net.Error
	if errors.As(err, &urlErr) || errors.As(err, &netErr) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) {
		return rejected(domain.FeedSiteUnreachable, "The site could not be reached. Check the URL, or try again later.")
	}
	return rejected(domain.FeedNotRecognized, "No RSS or Atom feed was found at this URL.")
}

// GetMetrics returns the current metrics collector for monitoring and testing.
func (g *ValidateAndFetchRSSGateway) GetMetrics() *metrics.BasicMetricsCollector {
	return g.metricsCollector
}
