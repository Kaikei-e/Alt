package driver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pre-processor/config"
	"pre-processor/utils"
)

func TestStreamArticleTranslatorAPIClient_Success(t *testing.T) {
	utils.NewsCreatorRateLimiter().SetInterval(0)
	var captured TranslateRequest
	var capturedPath string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: \"翻訳テスト\"\n\n"))
	}))
	defer server.Close()

	cfg := &config.Config{
		NewsCreator: config.NewsCreatorConfig{
			Host:    server.URL,
			APIPath: "/api/v1/summarize",
			Timeout: 5 * time.Second,
		},
	}

	stream, err := StreamArticleTranslatorAPIClient(
		context.Background(),
		ArticlePayload{
			ID:      "art-tr-1",
			Title:   "Title",
			Content: "<h2>Intro</h2><p>Hello distributed world.</p>",
		},
		"ja",
		true,
		cfg,
		slog.New(slog.DiscardHandler),
		"high",
		server.Client(),
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer func() { _ = stream.Close() }()

	body, err := io.ReadAll(stream)
	if err != nil {
		t.Fatalf("failed to read stream: %v", err)
	}

	if capturedPath != "/api/v1/translate" {
		t.Fatalf("expected path /api/v1/translate, got %q", capturedPath)
	}
	if captured.ArticleID != "art-tr-1" || captured.TargetLanguage != "ja" || !captured.Stream || !captured.ForceRefresh || captured.Priority != "high" {
		t.Fatalf("unexpected request payload: %+v", captured)
	}
	if captured.Content != "Intro\n\nHello distributed world." {
		t.Fatalf("expected ordered extracted content, got %q", captured.Content)
	}
	if string(body) != "data: \"翻訳テスト\"\n\n" {
		t.Fatalf("unexpected SSE body: %q", string(body))
	}
}

func TestStreamArticleTranslatorAPIClient_LeavesTheLengthLimitToNewsCreator(t *testing.T) {
	utils.NewsCreatorRateLimiter().SetInterval(0)
	content := strings.Repeat("A sentence. ", 10_000)
	var captured TranslateRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&captured)
	}))
	defer server.Close()
	cfg := &config.Config{NewsCreator: config.NewsCreatorConfig{Host: server.URL}}

	stream, err := StreamArticleTranslatorAPIClient(context.Background(),
		ArticlePayload{ID: "art-long", Content: "<p>" + content + "</p>"},
		"ja", false, cfg, slog.New(slog.DiscardHandler), "high", server.Client())
	if err != nil {
		t.Fatalf("a long article must reach news-creator, which translates its first part: %v", err)
	}
	defer func() { _ = stream.Close() }()

	if got, want := len(captured.Content), len(strings.TrimSpace(content)); got != want {
		t.Fatalf("forwarded %d characters, want %d", got, want)
	}
}

func TestStreamArticleTranslatorAPIClient_Errors(t *testing.T) {
	utils.NewsCreatorRateLimiter().SetInterval(0)

	t.Run("content too short", func(t *testing.T) {
		cfg := &config.Config{
			NewsCreator: config.NewsCreatorConfig{Host: "http://127.0.0.1:1", Timeout: time.Second},
		}
		_, err := StreamArticleTranslatorAPIClient(
			context.Background(),
			ArticlePayload{ID: "art-short", Content: "tiny"},
			"ja",
			false,
			cfg,
			slog.New(slog.DiscardHandler),
			"high",
			http.DefaultClient,
		)
		if !errors.Is(err, ErrContentTooShort) {
			t.Fatalf("expected ErrContentTooShort, got %v", err)
		}
	})

	t.Run("429 maps to ErrServiceOverloaded", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"queue full"}`))
		}))
		defer server.Close()

		cfg := &config.Config{
			NewsCreator: config.NewsCreatorConfig{Host: server.URL, Timeout: time.Second},
		}
		_, err := StreamArticleTranslatorAPIClient(
			context.Background(),
			ArticlePayload{ID: "art-429", Content: "Sufficiently long article body to translate."},
			"ja",
			false,
			cfg,
			slog.New(slog.DiscardHandler),
			"high",
			server.Client(),
		)
		if !errors.Is(err, ErrServiceOverloaded) {
			t.Fatalf("expected ErrServiceOverloaded, got %v", err)
		}
	})
}
