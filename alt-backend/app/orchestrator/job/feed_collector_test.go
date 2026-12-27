package job

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"alt/utils/rate_limiter"

	rssFeed "github.com/mmcdole/gofeed"
)

func TestConvertFeedToFeedItem(t *testing.T) {
	tests := []struct {
		name           string
		feeds          []*rssFeed.Feed
		expectedCount  int
		expectedTitles []string
		description    string
	}{
		{
			name: "valid feed items",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "Valid Article Title",
							Description:     "Valid article description",
							Link:            "https://example.com/article1",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "Another Valid Title",
							Description:     "Another valid description",
							Link:            "https://example.com/article2",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  2,
			expectedTitles: []string{"Valid Article Title", "Another Valid Title"},
			description:    "Should convert all valid feed items",
		},
		{
			name: "empty title feed items should be skipped",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "",
							Description:     "Article with empty title",
							Link:            "https://example.com/empty-title",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "Valid Title",
							Description:     "Valid description",
							Link:            "https://example.com/valid",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  1,
			expectedTitles: []string{"Valid Title"},
			description:    "Should skip items with empty titles",
		},
		{
			name: "whitespace-only title feed items should be skipped",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "   \t\n  ",
							Description:     "Article with whitespace-only title",
							Link:            "https://example.com/whitespace-title",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "Valid Title",
							Description:     "Valid description",
							Link:            "https://example.com/valid",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  1,
			expectedTitles: []string{"Valid Title"},
			description:    "Should skip items with whitespace-only titles",
		},
		{
			name: "404 page not found in description should be skipped",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "Some Article Title",
							Description:     "404 page not found",
							Link:            "https://example.com/404-article",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "Valid Title",
							Description:     "Valid description",
							Link:            "https://example.com/valid",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  1,
			expectedTitles: []string{"Valid Title"},
			description:    "Should skip items with '404 page not found' in description",
		},
		{
			name: "article that only mentions the 404 text is kept",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "Why the router answers with plain text",
							Description:     "The default handler prints \"404 page not found\". Here is how to replace it.",
							Link:            "https://example.com/router",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "Gone",
							Description:     "\n404 Page Not Found\n",
							Link:            "https://example.com/gone",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  1,
			expectedTitles: []string{"Why the router answers with plain text"},
			description:    "Should skip only items whose whole description is the error text",
		},
		{
			name: "404 in title should be skipped",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "Error 404 - Page Not Found",
							Description:     "Some description",
							Link:            "https://example.com/404-article",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "Valid Title",
							Description:     "Valid description",
							Link:            "https://example.com/valid",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  1,
			expectedTitles: []string{"Valid Title"},
			description:    "Should skip items with '404' in title",
		},
		{
			name: "not found in title should be skipped",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "Article Not Found",
							Description:     "Some description",
							Link:            "https://example.com/not-found-article",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "Valid Title",
							Description:     "Valid description",
							Link:            "https://example.com/valid",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  1,
			expectedTitles: []string{"Valid Title"},
			description:    "Should skip items with 'not found' in title",
		},
		{
			name: "title with leading/trailing whitespace should be trimmed",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "  Valid Title With Whitespace  ",
							Description:     "Valid description",
							Link:            "https://example.com/whitespace",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  1,
			expectedTitles: []string{"Valid Title With Whitespace"},
			description:    "Should trim whitespace from titles",
		},
		{
			name: "mixed valid and invalid items",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "",
							Description:     "Empty title item",
							Link:            "https://example.com/empty",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "Valid Article",
							Description:     "Valid description",
							Link:            "https://example.com/valid1",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "404 Error",
							Description:     "Some description",
							Link:            "https://example.com/404",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "Another Valid Article",
							Description:     "404 page not found",
							Link:            "https://example.com/valid2-but-404-desc",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "  Trimmed Title  ",
							Description:     "Valid description",
							Link:            "https://example.com/trimmed",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  2,
			expectedTitles: []string{"Valid Article", "Trimmed Title"},
			description:    "Should handle mixed valid and invalid items correctly",
		},
		{
			name: "empty feeds should return empty result",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{},
				},
			},
			expectedCount:  0,
			expectedTitles: []string{},
			description:    "Should return empty slice for empty feeds",
		},
		{
			name: "multiple feeds with mixed content",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "Feed 1 Article",
							Description:     "Valid description",
							Link:            "https://feed1.com/article",
							PublishedParsed: &time.Time{},
						},
					},
				},
				{
					Items: []*rssFeed.Item{
						{
							Title:           "",
							Description:     "Empty title from feed 2",
							Link:            "https://feed2.com/empty",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "Feed 2 Valid Article",
							Description:     "Valid description",
							Link:            "https://feed2.com/valid",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  2,
			expectedTitles: []string{"Feed 1 Article", "Feed 2 Valid Article"},
			description:    "Should handle multiple feeds with mixed content",
		},
		{
			name: "404 inside a number in title should be kept",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "Firmware Update Fixes Bug on Model 4040 Router",
							Description:     "Release notes for the latest router update",
							Link:            "https://example.com/model-4040",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  1,
			expectedTitles: []string{"Firmware Update Fixes Bug on Model 4040 Router"},
			description:    "Should keep items whose title merely contains 404 inside a number",
		},
		{
			name: "404 as an amount in title should be kept",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "City Approves $404 Million Transit Expansion",
							Description:     "Council votes on multi-year rail funding",
							Link:            "https://example.com/transit-budget",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  1,
			expectedTitles: []string{"City Approves $404 Million Transit Expansion"},
			description:    "Should keep items whose title mentions 404 as an amount",
		},
		{
			name: "not found inside a sentence in title should be kept",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "Missing Buoy Not Found After Three-Day Coastal Search",
							Description:     "Maritime crews conclude surface sweep",
							Link:            "https://example.com/coastal-search",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  1,
			expectedTitles: []string{"Missing Buoy Not Found After Three-Day Coastal Search"},
			description:    "Should keep items whose title uses 'not found' inside a sentence",
		},
		{
			name: "bare 404 heading with surrounding spaces should be skipped",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "404",
							Description:     "Some description",
							Link:            "https://example.com/bare-404",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "  404  ",
							Description:     "Some description",
							Link:            "https://example.com/padded-404",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "Valid Title",
							Description:     "Valid description",
							Link:            "https://example.com/valid",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  1,
			expectedTitles: []string{"Valid Title"},
			description:    "Should skip items whose whole title is just 404",
		},
		{
			name: "404 Not Found heading with case and space variations should be skipped",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "404 Not Found",
							Description:     "Some description",
							Link:            "https://example.com/404-not-found",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "  404 NOT FOUND  ",
							Description:     "Some description",
							Link:            "https://example.com/404-not-found-upper",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "Valid Title",
							Description:     "Valid description",
							Link:            "https://example.com/valid",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  1,
			expectedTitles: []string{"Valid Title"},
			description:    "Should skip items whose whole title is 404 Not Found",
		},
		{
			name: "Page not found heading with case and space variations should be skipped",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "Page not found",
							Description:     "Some description",
							Link:            "https://example.com/page-not-found",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "\tPAGE NOT FOUND\n",
							Description:     "Some description",
							Link:            "https://example.com/page-not-found-upper",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "Valid Title",
							Description:     "Valid description",
							Link:            "https://example.com/valid",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  1,
			expectedTitles: []string{"Valid Title"},
			description:    "Should skip items whose whole title is Page not found",
		},
		{
			name: "404 - Page Not Found heading with case and space variations should be skipped",
			feeds: []*rssFeed.Feed{
				{
					Items: []*rssFeed.Item{
						{
							Title:           "404 - Page Not Found",
							Description:     "Some description",
							Link:            "https://example.com/404-dash-page-not-found",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "  404 - page not found  ",
							Description:     "Some description",
							Link:            "https://example.com/404-dash-page-not-found-lower",
							PublishedParsed: &time.Time{},
						},
						{
							Title:           "Valid Title",
							Description:     "Valid description",
							Link:            "https://example.com/valid",
							PublishedParsed: &time.Time{},
						},
					},
				},
			},
			expectedCount:  1,
			expectedTitles: []string{"Valid Title"},
			description:    "Should skip items whose whole title is 404 - Page Not Found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			result := ConvertFeedToFeedItem(tt.feeds)

			// Assert
			if len(result) != tt.expectedCount {
				t.Errorf("Expected %d items, got %d items", tt.expectedCount, len(result))
			}

			// Check that all expected titles are present and correctly trimmed
			if len(tt.expectedTitles) > 0 {
				resultTitles := make([]string, len(result))
				for i, item := range result {
					resultTitles[i] = item.Title
				}

				for i, expectedTitle := range tt.expectedTitles {
					if i >= len(resultTitles) {
						t.Errorf("Expected title '%s' at index %d, but result has only %d items", expectedTitle, i, len(resultTitles))
						continue
					}
					if resultTitles[i] != expectedTitle {
						t.Errorf("Expected title '%s' at index %d, got '%s'", expectedTitle, i, resultTitles[i])
					}
				}
			}

			// Verify all returned items have non-empty titles
			for i, item := range result {
				if item.Title == "" {
					t.Errorf("Item at index %d has empty title", i)
				}
				// Verify titles don't contain 404 or suspicious content
				if containsSuspiciousContent(item.Title, item.Description) {
					t.Errorf("Item at index %d contains suspicious content: title='%s', desc='%s'", i, item.Title, item.Description)
				}
			}
		})
	}
}

func TestTruncateString(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		maxLength int
		expected  string
	}{
		{
			name:      "string shorter than max length",
			input:     "short",
			maxLength: 10,
			expected:  "short",
		},
		{
			name:      "string equal to max length",
			input:     "exact",
			maxLength: 5,
			expected:  "exact",
		},
		{
			name:      "string longer than max length",
			input:     "this is a very long string that needs truncation",
			maxLength: 10,
			expected:  "this is a ...",
		},
		{
			name:      "empty string",
			input:     "",
			maxLength: 5,
			expected:  "",
		},
		{
			name:      "max length zero",
			input:     "test",
			maxLength: 0,
			expected:  "...",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := truncateString(tt.input, tt.maxLength)
			if result != tt.expected {
				t.Errorf("Expected '%s', got '%s'", tt.expected, result)
			}
		})
	}
}

// Helper function to check if content contains suspicious patterns
func containsSuspiciousContent(title, description string) bool {
	return strings.EqualFold(strings.TrimSpace(description), "404 page not found") ||
		isErrorPageTitle(title)
}

func TestIsPersistentFeedError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "nil error returns false",
			err:  nil,
			want: false,
		},
		{
			name: "400 error is persistent",
			err:  rssFeed.HTTPError{StatusCode: 400, Status: "400 Bad Request"},
			want: true,
		},
		{
			name: "403 error is persistent (retries exhausted before reaching here)",
			err:  rssFeed.HTTPError{StatusCode: 403, Status: "403 Forbidden"},
			want: true,
		},
		{
			name: "404 error is persistent",
			err:  rssFeed.HTTPError{StatusCode: 404, Status: "404 Not Found"},
			want: true,
		},
		{
			name: "429 error is NOT persistent",
			err:  rssFeed.HTTPError{StatusCode: 429, Status: "429 Too Many Requests"},
			want: false,
		},
		{
			name: "500 error is NOT persistent",
			err:  rssFeed.HTTPError{StatusCode: 500, Status: "500 Internal Server Error"},
			want: false,
		},
		{
			name: "gofeed ErrFeedTypeNotDetected sentinel is persistent",
			err:  rssFeed.ErrFeedTypeNotDetected,
			want: true,
		},
		{
			name: "network timeout is NOT persistent",
			err:  errorWithMessage("context deadline exceeded"),
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isPersistentFeedError(tt.err); got != tt.want {
				t.Errorf("isPersistentFeedError() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIs429Error(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "nil error returns false",
			err:  nil,
			want: false,
		},
		{
			name: "429 HTTPError returns true",
			err:  rssFeed.HTTPError{StatusCode: 429, Status: "429 Too Many Requests"},
			want: true,
		},
		{
			name: "plain string 429 without HTTPError returns false",
			err:  errorWithMessage("http error: 429 too many requests"),
			want: false,
		},
		{
			name: "400 error returns false",
			err:  rssFeed.HTTPError{StatusCode: 400, Status: "400 Bad Request"},
			want: false,
		},
		{
			name: "500 error returns false",
			err:  rssFeed.HTTPError{StatusCode: 500, Status: "500 Internal Server Error"},
			want: false,
		},
		{
			name: "network error returns false",
			err:  errorWithMessage("connection refused"),
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := is429Error(tt.err); got != tt.want {
				t.Errorf("is429Error() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIs403Error(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "nil error returns false",
			err:  nil,
			want: false,
		},
		{
			name: "403 Forbidden returns true",
			err:  rssFeed.HTTPError{StatusCode: 403, Status: "403 Forbidden"},
			want: true,
		},
		{
			name: "404 Not Found returns false",
			err:  rssFeed.HTTPError{StatusCode: 404, Status: "404 Not Found"},
			want: false,
		},
		{
			name: "500 error returns false",
			err:  rssFeed.HTTPError{StatusCode: 500, Status: "500 Internal Server Error"},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := is403Error(tt.err); got != tt.want {
				t.Errorf("is403Error() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFeedErrorClassifiers_IgnoreStatusDigitsInTransportURLAndMatchGofeedHTTPError(t *testing.T) {
	timeoutURLs := []error{
		&url.Error{Op: "Get", URL: "https://example.com/feed/2404.xml", Err: errorWithMessage("dial tcp: i/o timeout")},
		&url.Error{Op: "Get", URL: "https://example.com:4040/feed.xml", Err: errorWithMessage("dial tcp: i/o timeout")},
		&url.Error{Op: "Get", URL: "https://example.com/feed/403/rss.xml", Err: errorWithMessage("dial tcp: i/o timeout")},
		&url.Error{Op: "Get", URL: "https://example.com/feed/429/rss.xml", Err: errorWithMessage("dial tcp: i/o timeout")},
		&url.Error{Op: "Get", URL: "https://example.com/feed/400/rss.xml", Err: errorWithMessage("dial tcp: i/o timeout")},
	}

	for _, err := range timeoutURLs {
		if isPersistentFeedError(err) {
			t.Errorf("isPersistentFeedError(%q) = true, want false for transport timeout", err)
		}
		if is403Error(err) {
			t.Errorf("is403Error(%q) = true, want false for transport timeout", err)
		}
		if is429Error(err) {
			t.Errorf("is429Error(%q) = true, want false for transport timeout", err)
		}
	}

	err404 := rssFeed.HTTPError{StatusCode: 404, Status: "404 Not Found"}
	if !isPersistentFeedError(err404) {
		t.Errorf("isPersistentFeedError(%v) = false, want true", err404)
	}
	if is403Error(err404) {
		t.Errorf("is403Error(%v) = true, want false", err404)
	}
	if is429Error(err404) {
		t.Errorf("is429Error(%v) = true, want false", err404)
	}

	err403 := rssFeed.HTTPError{StatusCode: 403, Status: "403 Forbidden"}
	if !isPersistentFeedError(err403) {
		t.Errorf("isPersistentFeedError(%v) = false, want true", err403)
	}
	if !is403Error(err403) {
		t.Errorf("is403Error(%v) = false, want true", err403)
	}
	if is429Error(err403) {
		t.Errorf("is429Error(%v) = true, want false", err403)
	}

	err429 := rssFeed.HTTPError{StatusCode: 429, Status: "429 Too Many Requests"}
	if isPersistentFeedError(err429) {
		t.Errorf("isPersistentFeedError(%v) = true, want false", err429)
	}
	if is403Error(err429) {
		t.Errorf("is403Error(%v) = true, want false", err429)
	}
	if !is429Error(err429) {
		t.Errorf("is429Error(%v) = false, want true", err429)
	}
}

// fastRetryLimiter keeps the retry ladder inside the test's own budget. The
// backoff is measured in host intervals, so a millisecond interval makes the
// retries immediate without changing how many of them there are — and the
// limiter is what these subtests exercise the retries through.
func fastRetryLimiter() *rate_limiter.HostRateLimiter {
	return rate_limiter.NewHostRateLimiter(time.Millisecond)
}

func TestFetchWithRetryOn403(t *testing.T) {
	t.Run("first attempt succeeds without retry", func(t *testing.T) {
		expectedFeed := &rssFeed.Feed{Title: "Test Feed"}
		callCount := 0
		fetchFn := func() (*rssFeed.Feed, error) {
			callCount++
			return expectedFeed, nil
		}

		feed, err := fetchWithRetryOn403(context.Background(), fetchFn, "https://example.com/feed", fastRetryLimiter())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if feed != expectedFeed {
			t.Errorf("expected feed %v, got %v", expectedFeed, feed)
		}
		if callCount != 1 {
			t.Errorf("expected 1 call, got %d", callCount)
		}
	})

	t.Run("403 on first attempt then succeeds on retry", func(t *testing.T) {
		expectedFeed := &rssFeed.Feed{Title: "Test Feed"}
		callCount := 0
		fetchFn := func() (*rssFeed.Feed, error) {
			callCount++
			if callCount == 1 {
				return nil, rssFeed.HTTPError{StatusCode: 403, Status: "403 Forbidden"}
			}
			return expectedFeed, nil
		}

		feed, err := fetchWithRetryOn403(context.Background(), fetchFn, "https://example.com/feed", fastRetryLimiter())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if feed != expectedFeed {
			t.Errorf("expected feed %v, got %v", expectedFeed, feed)
		}
		if callCount != 2 {
			t.Errorf("expected 2 calls, got %d", callCount)
		}
	})

	t.Run("403 three times then succeeds on fourth attempt", func(t *testing.T) {
		expectedFeed := &rssFeed.Feed{Title: "Test Feed"}
		callCount := 0
		fetchFn := func() (*rssFeed.Feed, error) {
			callCount++
			if callCount <= 3 {
				return nil, rssFeed.HTTPError{StatusCode: 403, Status: "403 Forbidden"}
			}
			return expectedFeed, nil
		}

		feed, err := fetchWithRetryOn403(context.Background(), fetchFn, "https://example.com/feed", fastRetryLimiter())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if feed != expectedFeed {
			t.Errorf("expected feed %v, got %v", expectedFeed, feed)
		}
		if callCount != 4 {
			t.Errorf("expected 4 calls (1 initial + 3 retries), got %d", callCount)
		}
	})

	t.Run("403 on all attempts returns error", func(t *testing.T) {
		callCount := 0
		fetchFn := func() (*rssFeed.Feed, error) {
			callCount++
			return nil, rssFeed.HTTPError{StatusCode: 403, Status: "403 Forbidden"}
		}

		feed, err := fetchWithRetryOn403(context.Background(), fetchFn, "https://example.com/feed", fastRetryLimiter())
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if feed != nil {
			t.Errorf("expected nil feed, got %v", feed)
		}
		if callCount != 4 {
			t.Errorf("expected 4 calls (1 initial + 3 retries), got %d", callCount)
		}
		if !strings.Contains(err.Error(), "403") {
			t.Errorf("expected error to contain '403', got: %v", err)
		}
	})

	t.Run("non-403 error does not retry", func(t *testing.T) {
		callCount := 0
		fetchFn := func() (*rssFeed.Feed, error) {
			callCount++
			return nil, rssFeed.HTTPError{StatusCode: 404, Status: "404 Not Found"}
		}

		_, err := fetchWithRetryOn403(context.Background(), fetchFn, "https://example.com/feed", fastRetryLimiter())
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if callCount != 1 {
			t.Errorf("expected 1 call (no retry for non-403), got %d", callCount)
		}
	})

	t.Run("context cancellation stops retry", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		callCount := 0
		fetchFn := func() (*rssFeed.Feed, error) {
			callCount++
			cancel() // Cancel after first call
			return nil, rssFeed.HTTPError{StatusCode: 403, Status: "403 Forbidden"}
		}

		_, err := fetchWithRetryOn403(ctx, fetchFn, "https://example.com/feed", fastRetryLimiter())
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if callCount != 1 {
			t.Errorf("expected 1 call before context cancel, got %d", callCount)
		}
	})
}

// errorWithMessage creates a simple error with the given message
type testError struct {
	msg string
}

func (e *testError) Error() string {
	return e.msg
}

func errorWithMessage(msg string) error {
	return &testError{msg: msg}
}

func TestValidateFeedURL(t *testing.T) {
	tests := []struct {
		name    string
		url     url.URL
		wantErr bool
		errMsg  string
	}{
		{
			name:    "valid https URL",
			url:     url.URL{Scheme: "https", Host: "example.com", Path: "/feed.xml"},
			wantErr: false,
		},
		{
			name:    "valid http URL",
			url:     url.URL{Scheme: "http", Host: "example.com", Path: "/rss"},
			wantErr: false,
		},
		{
			name:    "invalid scheme ftp",
			url:     url.URL{Scheme: "ftp", Host: "example.com", Path: "/feed.xml"},
			wantErr: true,
			errMsg:  "invalid URL scheme",
		},
		{
			name:    "empty scheme",
			url:     url.URL{Scheme: "", Host: "example.com"},
			wantErr: true,
			errMsg:  "invalid URL scheme",
		},
		{
			name:    "missing host",
			url:     url.URL{Scheme: "https", Host: ""},
			wantErr: true,
			errMsg:  "missing host",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateFeedURL(tt.url)
			if tt.wantErr {
				if err == nil {
					t.Errorf("validateFeedURL() expected error, got nil")
				} else if tt.errMsg != "" && !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("validateFeedURL() error = %v, want containing %q", err, tt.errMsg)
				}
			} else {
				if err != nil {
					t.Errorf("validateFeedURL() unexpected error: %v", err)
				}
			}
		})
	}
}
