package validate_fetch_rss_gateway

import (
	"alt/utils/logger"
	"alt/utils/metrics"
	"alt/utils/rate_limiter"
	"alt/utils/resilience"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmcdole/gofeed"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestValidateAndFetchRSSGateway_AllowlistedHost_SkipsHostRateLimit is the
// regression guard for the E2E-breaking GO-3 change: FEED_ALLOWED_HOSTS hosts
// (operator-trusted internal/test sources — e.g. the E2E deps stub) must not be
// throttled by the per-host rate limiter, while every other host still is. The
// gateway is built directly with a real limiter and a nil urlValidator so the
// test stays hermetic (no DNS).
func TestValidateAndFetchRSSGateway_AllowlistedHost_SkipsHostRateLimit(t *testing.T) {
	newGateway := func() *ValidateAndFetchRSSGateway {
		return &ValidateAndFetchRSSGateway{
			feedFetcher:      newMockFetcher(),
			rateLimiter:      rate_limiter.NewHostRateLimiter(2*time.Second, 1),
			circuitBreaker:   resilience.NewSimpleCircuitBreaker(resilience.DefaultCircuitBreakerConfig()),
			metricsCollector: metrics.NewBasicMetricsCollector(),
			fetchSem:         make(chan struct{}, 50),
			// urlValidator left nil: skip DNS-based SSRF validation so the test is hermetic.
		}
	}

	t.Run("allow-listed host is not throttled", func(t *testing.T) {
		t.Setenv("FEED_ALLOWED_HOSTS", "stub.invalid")
		gw := newGateway()
		start := time.Now()
		for _, u := range []string{
			"http://stub.invalid/a.xml",
			"http://stub.invalid/b.xml",
			"http://stub.invalid/c.xml",
		} {
			_, err := gw.ValidateAndFetch(context.Background(), u)
			require.NoError(t, err)
		}
		// Three fetches to the same allow-listed host would take >=4s (2s interval)
		// if throttled. Operator trust skips WaitForHost entirely.
		require.Less(t, time.Since(start), time.Second, "allow-listed host must not be rate limited")
	})

	t.Run("non-allow-listed host is still throttled", func(t *testing.T) {
		t.Setenv("FEED_ALLOWED_HOSTS", "")
		gw := newGateway()
		// First call to the host primes the limiter (immediate); the second must wait.
		_, err := gw.ValidateAndFetch(context.Background(), "http://throttled.example/a.xml")
		require.NoError(t, err)
		start := time.Now()
		_, err = gw.ValidateAndFetch(context.Background(), "http://throttled.example/b.xml")
		require.NoError(t, err)
		require.GreaterOrEqual(t, time.Since(start), time.Second, "non-allow-listed host must remain rate limited")
	})
}

// mockFetcher for testing
type mockFetcher struct {
	feeds  map[string]*gofeed.Feed
	errors map[string]error
}

func newMockFetcher() *mockFetcher {
	return &mockFetcher{
		feeds:  make(map[string]*gofeed.Feed),
		errors: make(map[string]error),
	}
}

func (m *mockFetcher) FetchRSSFeed(ctx context.Context, link string) (*gofeed.Feed, error) {
	if err, exists := m.errors[link]; exists {
		return nil, err
	}
	if feed, exists := m.feeds[link]; exists {
		return feed, nil
	}
	return &gofeed.Feed{
		Title:    "Test Feed",
		Link:     link,
		FeedLink: link,
	}, nil
}

func (m *mockFetcher) setFeed(url string, feed *gofeed.Feed) {
	m.feeds[url] = feed
}

func (m *mockFetcher) setError(url string, err error) {
	m.errors[url] = err
}

func TestValidateAndFetchRSSGateway_ValidateAndFetch_Success(t *testing.T) {
	t.Setenv("FEED_ALLOWED_HOSTS", "example.com")
	fetcher := newMockFetcher()
	now := time.Now()

	fetcher.setFeed("https://example.com/feed.xml", &gofeed.Feed{
		Title:    "Example Feed",
		Link:     "https://example.com",
		FeedLink: "https://example.com/feed.xml",
		Items: []*gofeed.Item{
			{
				Title:           "Article 1",
				Description:     "Description 1",
				Link:            "https://example.com/article1",
				Published:       "2025-01-01T00:00:00Z",
				PublishedParsed: &now,
				Author:          &gofeed.Person{Name: "Author 1"},
				Links:           []string{"https://example.com/article1"},
			},
			{
				Title:       "Article 2",
				Description: "Description 2",
				Link:        "https://example.com/article2",
			},
		},
	})

	gw := NewValidateAndFetchRSSGatewayWithFetcher(fetcher)

	result, err := gw.ValidateAndFetch(context.Background(), "https://example.com/feed.xml")

	require.NoError(t, err)
	assert.Equal(t, "https://example.com/feed.xml", result.FeedLink)
	assert.Len(t, result.Items, 2)
	assert.Equal(t, "Article 1", result.Items[0].Title)
	assert.Equal(t, "Author 1", result.Items[0].Author.Name)
	assert.Equal(t, "Article 2", result.Items[1].Title)
}

func TestValidateAndFetchRSSGateway_EmptyFeedLink_UsesInputURL(t *testing.T) {
	t.Setenv("FEED_ALLOWED_HOSTS", "example.com")
	fetcher := newMockFetcher()
	fetcher.setFeed("https://example.com/rss", &gofeed.Feed{
		Title:    "Test",
		Link:     "https://example.com",
		FeedLink: "", // Empty feed link
		Items:    []*gofeed.Item{},
	})

	gw := NewValidateAndFetchRSSGatewayWithFetcher(fetcher)

	result, err := gw.ValidateAndFetch(context.Background(), "https://example.com/rss")

	require.NoError(t, err)
	assert.Equal(t, "https://example.com/rss", result.FeedLink)
}

func TestValidateAndFetchRSSGateway_PermalinkOnlyInGUID(t *testing.T) {
	logger.InitLogger()
	const feedURL = "https://example.com/rss.xml"
	fetcher := newMockFetcher()
	fetcher.feeds[feedURL] = &gofeed.Feed{Items: []*gofeed.Item{
		{Title: "guid only", GUID: "https://example.com/posts/1"},
		{Title: "both", GUID: "https://example.com/?p=2", Link: "https://example.com/posts/2"},
		{Title: "opaque guid", GUID: "0f8b"},
	}}

	parsed, err := NewValidateAndFetchRSSGatewayWithFetcher(fetcher).ValidateAndFetch(t.Context(), feedURL)

	require.NoError(t, err)
	require.Len(t, parsed.Items, 3)
	assert.Equal(t, "https://example.com/posts/1", parsed.Items[0].Link)
	assert.Equal(t, "https://example.com/posts/2", parsed.Items[1].Link)
	assert.Empty(t, parsed.Items[2].Link)
}

func TestValidateAndFetchRSSGateway_SecurityValidation(t *testing.T) {
	fetcher := newMockFetcher()
	gw := NewValidateAndFetchRSSGatewayWithFetcher(fetcher)

	maliciousURLs := []struct {
		url           string
		expectedError string
	}{
		{"http://192.168.1.1/feed.xml", "private network access denied"},
		{"http://10.0.0.1/feed.xml", "private network access denied"},
		{"http://localhost/feed.xml", "private network access denied"},
		{"http://127.0.0.1/feed.xml", "private network access denied"},
		{"ftp://example.com/feed.xml", "only HTTP and HTTPS schemes allowed"},
		{"javascript:alert('xss')", "only HTTP and HTTPS schemes allowed"},
		{"file:///etc/passwd", "only HTTP and HTTPS schemes allowed"},
	}

	for _, tt := range maliciousURLs {
		t.Run("should block "+tt.url, func(t *testing.T) {
			_, err := gw.ValidateAndFetch(context.Background(), tt.url)

			require.Error(t, err)
			assert.Contains(t,
				err.Error(), tt.expectedError,
				"Error for %s should contain %q, got: %s", tt.url, tt.expectedError, err.Error())
		})
	}
}

func TestValidateAndFetchRSSGateway_FetchErrors(t *testing.T) {
	t.Setenv("FEED_ALLOWED_HOSTS", "example.com")
	tests := []struct {
		name          string
		fetchErr      error
		expectedError string
	}{
		{"connection error", errors.New("no such host"), "could not reach the RSS feed URL"},
		{"timeout error", errors.New("context deadline exceeded"), "RSS feed fetch timeout"},
		{"404 error", errors.New("http error: 404 Not Found"), "RSS feed not found (404)"},
		{"403 error", errors.New("http error: 403 Forbidden"), "RSS feed access forbidden (403)"},
		{"format error", errors.New("failed to detect feed type"), "invalid RSS feed format"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fetcher := newMockFetcher()
			fetcher.setError("https://example.com/feed.xml", tt.fetchErr)

			gw := NewValidateAndFetchRSSGatewayWithFetcher(fetcher)

			_, err := gw.ValidateAndFetch(context.Background(), "https://example.com/feed.xml")

			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.expectedError)
		})
	}
}

func TestValidateAndFetchRSSGateway_Semaphore_ContextCancellation(t *testing.T) {
	fetcher := newMockFetcher()
	// Create gateway with semaphore of 1
	gw := &ValidateAndFetchRSSGateway{
		feedFetcher:      fetcher,
		urlValidator:     nil, // Skip validation for this test
		circuitBreaker:   nil,
		metricsCollector: metrics.NewBasicMetricsCollector(),
		fetchSem:         make(chan struct{}, 1),
	}

	// Fill the semaphore
	gw.fetchSem <- struct{}{}

	// Try with already-cancelled context
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := gw.ValidateAndFetch(ctx, "https://example.com/feed.xml")
	assert.Error(t, err)

	// Release semaphore
	<-gw.fetchSem
}

func TestValidateAndFetchRSSGateway_Metrics(t *testing.T) {
	t.Setenv("FEED_ALLOWED_HOSTS", "example.com,fail.com")
	fetcher := newMockFetcher()
	gw := NewValidateAndFetchRSSGatewayWithFetcher(fetcher)

	// Successful fetch
	fetcher.setFeed("https://example.com/feed.xml", &gofeed.Feed{
		Title:    "Test",
		FeedLink: "https://example.com/feed.xml",
		Items:    []*gofeed.Item{},
	})

	_, err := gw.ValidateAndFetch(context.Background(), "https://example.com/feed.xml")
	require.NoError(t, err)

	metrics := gw.GetMetrics()
	assert.Equal(t, int64(1), metrics.GetSuccessfulRequests())
	assert.Equal(t, int64(0), metrics.GetFailedRequests())

	// Failed fetch
	fetcher.setError("https://fail.com/feed.xml", errors.New("no such host"))
	_, err = gw.ValidateAndFetch(context.Background(), "https://fail.com/feed.xml")
	require.Error(t, err)

	assert.Equal(t, int64(1), metrics.GetSuccessfulRequests())
	assert.Equal(t, int64(1), metrics.GetFailedRequests())
}

// countingFetcher tracks how many times FetchRSSFeed is actually called.
type countingFetcher struct {
	callCount atomic.Int32
	delay     time.Duration
}

func (m *countingFetcher) FetchRSSFeed(ctx context.Context, link string) (*gofeed.Feed, error) {
	m.callCount.Add(1)
	if m.delay > 0 {
		time.Sleep(m.delay)
	}
	return &gofeed.Feed{
		Title:    "Test Feed",
		Link:     link,
		FeedLink: link,
		Items: []*gofeed.Item{
			{Title: "Item 1", Link: link + "/1"},
		},
	}, nil
}

func TestValidateAndFetchRSSGateway_Singleflight_DeduplicatesConcurrentFetches(t *testing.T) {
	t.Setenv("FEED_ALLOWED_HOSTS", "example.com")
	fetcher := &countingFetcher{delay: 50 * time.Millisecond}
	gw := NewValidateAndFetchRSSGatewayWithFetcher(fetcher)

	const concurrency = 5
	var wg sync.WaitGroup
	errs := make([]error, concurrency)
	results := make([]*struct{ feedLink string }, concurrency)

	// Launch 5 concurrent requests for the same URL
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			result, err := gw.ValidateAndFetch(context.Background(), "https://example.com/feed.xml")
			errs[idx] = err
			if result != nil {
				results[idx] = &struct{ feedLink string }{feedLink: result.FeedLink}
			}
		}(i)
	}

	wg.Wait()

	// All requests should succeed
	for i, err := range errs {
		require.NoError(t, err, "request %d failed", i)
	}

	// All should get the same result
	for i, r := range results {
		require.NotNil(t, r, "result %d is nil", i)
		assert.Equal(t, "https://example.com/feed.xml", r.feedLink, "result %d has wrong feed link", i)
	}

	// singleflight should deduplicate: only 1 actual fetch call
	assert.Equal(t, int32(1), fetcher.callCount.Load(),
		"expected exactly 1 fetch call due to singleflight dedup, got %d", fetcher.callCount.Load())
}
