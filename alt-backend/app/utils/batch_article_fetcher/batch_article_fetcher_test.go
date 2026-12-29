package batch_article_fetcher

import (
	"alt/domain"
	"alt/orchestrator/gateway/fetch_article_gateway"
	"alt/orchestrator/port/scraping_policy_port"
	"alt/utils/logger"
	"alt/utils/rate_limiter"
	"alt/utils/security"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type stubBatchPolicy struct {
	fn func(articleURL string) (bool, error)
}

func (s stubBatchPolicy) CanFetchArticle(_ context.Context, articleURL string) (bool, error) {
	if s.fn != nil {
		return s.fn(articleURL)
	}
	return true, nil
}

func allowAllBatchPolicy() stubBatchPolicy {
	return stubBatchPolicy{}
}

func TestBatchArticleFetcher_GroupByDomain(t *testing.T) {
	fetcher := NewBatchArticleFetcher(nil, nil, allowAllBatchPolicy())

	urls := []string{
		"https://example.com/article1",
		"https://example.com/article2",
		"https://example.com/article3",
		"https://test.com/article1",
		"https://test.com/article2",
		"https://other.com/article1",
	}

	groups := fetcher.groupByDomain(urls)

	// Check that URLs are grouped correctly
	if len(groups["example.com"]) != 3 {
		t.Errorf("Expected 3 URLs for example.com, got %d", len(groups["example.com"]))
	}
	if len(groups["test.com"]) != 2 {
		t.Errorf("Expected 2 URLs for test.com, got %d", len(groups["test.com"]))
	}
	if len(groups["other.com"]) != 1 {
		t.Errorf("Expected 1 URL for other.com, got %d", len(groups["other.com"]))
	}
}

func TestBatchArticleFetcher_FetchMultiple_10Domains13URLs(t *testing.T) {
	// Use public IPs to avoid DNS dependency in tests
	domains := []string{
		"93.184.216.34",
		"93.184.216.35",
		"93.184.216.36",
		"93.184.216.37",
		"93.184.216.38",
		"93.184.216.39",
		"93.184.216.40",
		"93.184.216.41",
		"93.184.216.42",
		"93.184.216.43",
	}

	// Track request counts per domain
	requestCounts := make(map[string]int)
	var mu sync.Mutex

	// Create stub transport that counts requests per host and returns HTML content
	rt := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		host := req.URL.Hostname()
		mu.Lock()
		requestCounts[host]++
		mu.Unlock()
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("<html><body>Test content for " + host + ". This content must be long enough to satisfy the minimum length requirement of 100 characters for article extraction to succeed. We are padding this with extra text to ensure it passes the check.</body></html>")),
			Header:     make(http.Header),
		}
		resp.Header.Set("Content-Type", "text/html")
		return resp, nil
	})

	// Create 13 URLs with some duplicates across domains
	// Domain distribution:
	// example1.com: 2 URLs
	// example2.com: 2 URLs
	// example3.com: 1 URL
	// example4.com: 1 URL
	// example5.com: 1 URL
	// example6.com: 1 URL
	// example7.com: 1 URL
	// example8.com: 1 URL
	// example9.com: 1 URL
	// example10.com: 2 URLs
	urls := []string{
		"http://" + domains[0] + "/article1",
		"http://" + domains[0] + "/article2",
		"http://" + domains[1] + "/article1",
		"http://" + domains[1] + "/article2",
		"http://" + domains[2] + "/article1",
		"http://" + domains[3] + "/article1",
		"http://" + domains[4] + "/article1",
		"http://" + domains[5] + "/article1",
		"http://" + domains[6] + "/article1",
		"http://" + domains[7] + "/article1",
		"http://" + domains[8] + "/article1",
		"http://" + domains[9] + "/article1",
		"http://" + domains[9] + "/article2",
	}

	// Create rate limiter with 5 second interval
	rateLimiter := rate_limiter.NewHostRateLimiter(5 * time.Second)

	// Create HTTP client
	httpClient := &http.Client{
		Timeout:   30 * time.Second,
		Transport: rt,
	}

	// Create fetcher with test SSRF validator that allows localhost
	testSSRFValidator := security.NewSSRFValidator()
	testSSRFValidator.SetTestingMode(true)

	gatewayFactory := func() *fetch_article_gateway.FetchArticleGateway {
		return fetch_article_gateway.NewFetchArticleGatewayWithDeps(rateLimiter, httpClient, testSSRFValidator)
	}

	fetcher := NewBatchArticleFetcherWithFactory(rateLimiter, httpClient, allowAllBatchPolicy(), gatewayFactory)

	// Measure time
	start := time.Now()
	results := fetcher.FetchMultiple(context.Background(), urls)
	duration := time.Since(start)

	// Verify results
	if len(results) != 13 {
		t.Errorf("Expected 13 results, got %d", len(results))
	}

	// Verify all URLs have results
	for _, url := range urls {
		result, ok := results[url]
		if !ok {
			t.Errorf("Missing result for URL: %s", url)
			continue
		}
		if result.Error != nil {
			t.Errorf("Error fetching %s: %v", url, result.Error)
		}
		if result.Content == "" {
			t.Errorf("Empty content for URL: %s", url)
		}
	}

	// Verify that we only made 10 requests (one per domain)
	// Note: Due to rate limiting, requests to the same domain are sequential
	// So we should have exactly 10 unique domain requests
	totalRequests := 0
	for _, count := range requestCounts {
		totalRequests += count
	}

	// We expect 13 requests total (one per URL), but they should be grouped by domain
	if totalRequests != 13 {
		t.Errorf("Expected 13 total requests, got %d", totalRequests)
	}

	// Verify domain grouping: each domain should have the expected number of requests
	expectedCounts := map[string]int{
		domains[0]: 2,
		domains[1]: 2,
		domains[2]: 1,
		domains[3]: 1,
		domains[4]: 1,
		domains[5]: 1,
		domains[6]: 1,
		domains[7]: 1,
		domains[8]: 1,
		domains[9]: 2,
	}

	for domain, expected := range expectedCounts {
		actual := requestCounts[domain]
		if actual != expected {
			t.Errorf("Domain %s: expected %d requests, got %d", domain, expected, actual)
		}
	}

	// Verify that parallel processing occurred (should be faster than sequential)
	// With 10 domains processed in parallel, and 5 second rate limit per domain,
	// the slowest domain would take: 2 requests * 5 seconds = 10 seconds (first is immediate)
	// But since domains are parallel, total time should be around 10 seconds, not 65 seconds (13 * 5)
	// Actually, first request per domain is immediate, subsequent ones wait 5 seconds
	// So max time should be: max(2*5, 2*5, 1*0, ...) = 10 seconds for domains with 2 URLs
	// Sequential would be: 13 * 5 = 65 seconds
	if duration > 20*time.Second {
		t.Errorf("Fetch took too long (%v), suggesting sequential processing instead of parallel", duration)
	}

	t.Logf("Fetch completed in %v with %d domains processed in parallel", duration, len(domains))
}

func TestBatchArticleFetcher_FetchMultiple_EmptyURLs(t *testing.T) {
	rateLimiter := rate_limiter.NewHostRateLimiter(5 * time.Second)
	httpClient := &http.Client{Timeout: 30 * time.Second}
	fetcher := NewBatchArticleFetcher(rateLimiter, httpClient, allowAllBatchPolicy())

	results := fetcher.FetchMultiple(context.Background(), []string{})

	if len(results) != 0 {
		t.Errorf("Expected 0 results for empty URLs, got %d", len(results))
	}
}

func TestBatchArticleFetcher_FetchMultiple_InvalidURLs(t *testing.T) {
	rateLimiter := rate_limiter.NewHostRateLimiter(5 * time.Second)
	httpClient := &http.Client{Timeout: 30 * time.Second}
	fetcher := NewBatchArticleFetcher(rateLimiter, httpClient, allowAllBatchPolicy())

	urls := []string{
		"not-a-valid-url",
		"://invalid",
		"",
	}

	results := fetcher.FetchMultiple(context.Background(), urls)

	// Invalid URLs should be skipped in grouping, so results may be empty or partial
	// The exact behavior depends on URL parsing
	if len(results) > len(urls) {
		t.Errorf("Results count (%d) should not exceed input URLs count (%d)", len(results), len(urls))
	}
}

func TestBatchArticleFetcher_FetchResultHasNoPseudoID(t *testing.T) {
	// Pseudo article_* IDs are forbidden — canonical IDs come from DB SaveArticle.
	html := `<html><head><title>Hello</title></head><body><p>` + strings.Repeat("content ", 20) + `</p></body></html>`
	client := &http.Client{
		Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(html)),
				Header:     make(http.Header),
				Request:    r,
			}, nil
		}),
	}
	validator := security.NewSSRFValidator()
	validator.SetTestingMode(true)
	factory := func() *fetch_article_gateway.FetchArticleGateway {
		return fetch_article_gateway.NewFetchArticleGatewayWithDeps(nil, client, validator)
	}
	fetcher := NewBatchArticleFetcherWithFactory(nil, client, allowAllBatchPolicy(), factory)

	results := fetcher.FetchMultiple(context.Background(), []string{"https://example.com/article"})
	result := results["https://example.com/article"]
	if result == nil {
		t.Fatal("expected result for URL")
	}
	if result.ID != "" {
		t.Fatalf("FetchResult.ID = %q, want empty (DB assigns canonical UUID)", result.ID)
	}
}

// roundTripperFunc is a helper to stub http.RoundTripper in tests.
type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestBatchArticleFetcher_RefusedItemDoesNotFailBatch(t *testing.T) {
	logger.InitLogger()
	html := `<html><head><title>OK</title></head><body><p>` + strings.Repeat("content ", 20) + `</p></body></html>`
	var mu sync.Mutex
	var requested []string
	client := &http.Client{
		Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			requested = append(requested, r.URL.String())
			mu.Unlock()
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(html)),
				Header:     make(http.Header),
				Request:    r,
			}, nil
		}),
	}
	policy := stubBatchPolicy{fn: func(articleURL string) (bool, error) {
		switch articleURL {
		case "https://blocked.example.com/1":
			return false, nil
		case "https://slow.example.com/1":
			return false, &scraping_policy_port.CrawlDelayError{Domain: "slow.example.com", RetryAfter: 5 * time.Second}
		default:
			return true, nil
		}
	}}
	validator := security.NewSSRFValidator()
	validator.SetTestingMode(true)
	factory := func() *fetch_article_gateway.FetchArticleGateway {
		return fetch_article_gateway.NewFetchArticleGatewayWithDeps(nil, client, validator)
	}
	fetcher := NewBatchArticleFetcherWithFactory(nil, client, policy, factory)

	var results map[string]*FetchResult
	synctest.Test(t, func(t *testing.T) {
		results = fetcher.FetchMultiple(t.Context(), []string{
			"https://93.184.216.34/1",
			"https://blocked.example.com/1",
			"https://slow.example.com/1",
		})
	})

	if results["https://93.184.216.34/1"].Error != nil {
		t.Fatalf("allowed item failed: %v", results["https://93.184.216.34/1"].Error)
	}
	var complianceErr *domain.ComplianceError
	if !errors.As(results["https://blocked.example.com/1"].Error, &complianceErr) {
		t.Fatalf("expected ComplianceError, got %v", results["https://blocked.example.com/1"].Error)
	}
	var rateErr *domain.RateLimitedError
	if !errors.As(results["https://slow.example.com/1"].Error, &rateErr) {
		t.Fatalf("expected RateLimitedError, got %v", results["https://slow.example.com/1"].Error)
	}
	if len(requested) != 1 || requested[0] != "https://93.184.216.34/1" {
		t.Fatalf("expected only allowed URL to be fetched, got %v", requested)
	}
}

func TestNewBatchArticleFetcher_PanicsWithoutPolicy(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic when scraping policy is nil")
		}
	}()
	NewBatchArticleFetcher(nil, nil, nil)
}

func TestBatchArticleFetcher_CrawlDelayWaitsAndRetries(t *testing.T) {
	logger.InitLogger()
	html := `<html><head><title>OK</title></head><body><p>` + strings.Repeat("content ", 20) + `</p></body></html>`

	newFetcher := func(policy scraping_policy_port.ScrapingPolicyPort, onReq func(*http.Request)) *BatchArticleFetcher {
		client := &http.Client{
			Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
				if onReq != nil {
					onReq(r)
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(html)),
					Header:     make(http.Header),
					Request:    r,
				}, nil
			}),
		}
		validator := security.NewSSRFValidator()
		validator.SetTestingMode(true)
		factory := func() *fetch_article_gateway.FetchArticleGateway {
			return fetch_article_gateway.NewFetchArticleGatewayWithDeps(nil, client, validator)
		}
		return NewBatchArticleFetcherWithFactory(nil, client, policy, factory)
	}

	t.Run("three URLs of one site with crawl delay are all fetched in order", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			const delay = 5 * time.Second
			var mu sync.Mutex
			var nextAllowed time.Time
			var requested []string
			policy := stubBatchPolicy{fn: func(_ string) (bool, error) {
				mu.Lock()
				defer mu.Unlock()
				now := time.Now()
				if now.Before(nextAllowed) {
					return false, &scraping_policy_port.CrawlDelayError{
						Domain:     "93.184.216.34",
						RetryAfter: nextAllowed.Sub(now),
					}
				}
				nextAllowed = now.Add(delay)
				return true, nil
			}}
			fetcher := newFetcher(policy, func(r *http.Request) {
				mu.Lock()
				requested = append(requested, r.URL.String())
				mu.Unlock()
			})
			urls := []string{
				"https://93.184.216.34/1",
				"https://93.184.216.34/2",
				"https://93.184.216.34/3",
			}

			start := time.Now()
			results := fetcher.FetchMultiple(t.Context(), urls)
			elapsed := time.Since(start)

			for _, u := range urls {
				if results[u] == nil || results[u].Error != nil {
					t.Fatalf("url %s failed: %+v", u, results[u])
				}
			}
			if len(requested) != 3 || requested[0] != urls[0] || requested[1] != urls[1] || requested[2] != urls[2] {
				t.Fatalf("requested = %v, want %v", requested, urls)
			}
			if elapsed < 2*delay {
				t.Fatalf("elapsed = %v, want >= %v", elapsed, 2*delay)
			}
		})
	})

	t.Run("short deadline returns RateLimitedError without waiting", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var fetched bool
			policy := stubBatchPolicy{fn: func(_ string) (bool, error) {
				return false, &scraping_policy_port.CrawlDelayError{
					Domain:     "93.184.216.34",
					RetryAfter: 5 * time.Second,
				}
			}}
			fetcher := newFetcher(policy, func(_ *http.Request) {
				fetched = true
			})
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()

			start := time.Now()
			results := fetcher.FetchMultiple(ctx, []string{"https://93.184.216.34/1"})
			elapsed := time.Since(start)

			var rateErr *domain.RateLimitedError
			if !errors.As(results["https://93.184.216.34/1"].Error, &rateErr) {
				t.Fatalf("expected RateLimitedError, got %v", results["https://93.184.216.34/1"].Error)
			}
			if rateErr.RetryAfter != 5*time.Second {
				t.Fatalf("RetryAfter = %v, want 5s", rateErr.RetryAfter)
			}
			if fetched {
				t.Fatal("URL must not be fetched when deadline is shorter than RetryAfter")
			}
			if elapsed != 0 {
				t.Fatalf("elapsed = %v, want 0", elapsed)
			}
		})
	})

	t.Run("cancelled context stops the wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var fetched bool
			policy := stubBatchPolicy{fn: func(_ string) (bool, error) {
				return false, &scraping_policy_port.CrawlDelayError{
					Domain:     "93.184.216.34",
					RetryAfter: 5 * time.Second,
				}
			}}
			fetcher := newFetcher(policy, func(_ *http.Request) {
				fetched = true
			})
			ctx, cancel := context.WithCancel(t.Context())
			go func() {
				time.Sleep(time.Second)
				cancel()
			}()

			start := time.Now()
			results := fetcher.FetchMultiple(ctx, []string{"https://93.184.216.34/1"})
			elapsed := time.Since(start)

			if !errors.Is(results["https://93.184.216.34/1"].Error, context.Canceled) {
				t.Fatalf("expected context.Canceled, got %v", results["https://93.184.216.34/1"].Error)
			}
			if fetched {
				t.Fatal("URL must not be fetched after cancellation")
			}
			if elapsed != time.Second {
				t.Fatalf("elapsed = %v, want 1s", elapsed)
			}
		})
	})
}
