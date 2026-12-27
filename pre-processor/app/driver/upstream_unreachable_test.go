package driver

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"pre-processor/config"
)

func summarizeAgainst(t *testing.T, host string, client *http.Client) error {
	t.Helper()
	cfg := &config.Config{NewsCreator: config.NewsCreatorConfig{Host: host, APIPath: "/api/v1/summarize", Timeout: 5 * time.Second}}
	article := ArticlePayload{ID: "art-1", Content: strings.Repeat("Test content for summarization. ", 10)}
	_, err := ArticleSummarizerAPIClient(t.Context(), article, cfg, slog.New(slog.DiscardHandler), "low", client)
	require.Error(t, err)
	return err
}

// The queue worker spaces its retries only for ErrUpstreamBusy; anything else spends them within seconds.
func TestArticleSummarizerAPIClient_UnreachableUpstreamIsRetriedLater(t *testing.T) {
	t.Run("connection refused", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		server.Close()

		require.ErrorIs(t, summarizeAgainst(t, server.URL, &http.Client{}), ErrUpstreamBusy)
	})

	t.Run("name does not resolve", func(t *testing.T) {
		client := &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "summarizer.invalid", IsNotFound: true}}
		}}}

		require.ErrorIs(t, summarizeAgainst(t, "http://summarizer.invalid", client), ErrUpstreamBusy)
	})

	t.Run("answer cut off after the connection stays a failure of the article", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler)
		}))
		defer server.Close()

		assert.NotErrorIs(t, summarizeAgainst(t, server.URL, &http.Client{}), ErrUpstreamBusy)
	})
}
