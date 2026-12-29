package register_feed_gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/mmcdole/gofeed"
)

// A retry is another request to the same host, and only the first one holds the host's turn.
func TestDefaultRSSFeedFetcher_AsksTheSiteOnce(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	_, err := newDefaultRSSFeedFetcher(true).FetchRSSFeed(t.Context(), server.URL+"/rss")

	if err == nil {
		t.Fatal("expected the 503 to be reported")
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("the site was asked %d times, want 1", got)
	}
}

func TestMockRSSFeedFetcher_Basic(t *testing.T) {
	fetcher := NewMockRSSFeedFetcher()

	// Default: returns a valid feed
	feed, err := fetcher.FetchRSSFeed(context.Background(), "https://example.com/rss")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if feed.Title != "Test Feed" {
		t.Errorf("expected 'Test Feed', got %q", feed.Title)
	}

	// SetError: returns error
	fetcher.SetError("https://fail.com/rss", errors.New("network error"))
	_, err = fetcher.FetchRSSFeed(context.Background(), "https://fail.com/rss")
	if err == nil {
		t.Fatal("expected error for fail URL")
	}

	// SetFeed: returns custom feed
	fetcher.SetFeed("https://custom.com/rss", &gofeed.Feed{Title: "Custom Feed", FeedLink: "https://custom.com/rss"})
	feed, err = fetcher.FetchRSSFeed(context.Background(), "https://custom.com/rss")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if feed.Title != "Custom Feed" {
		t.Errorf("expected 'Custom Feed', got %q", feed.Title)
	}
}
