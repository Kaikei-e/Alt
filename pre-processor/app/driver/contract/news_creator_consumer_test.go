//go:build contract

// Package contract contains Consumer-Driven Contract tests for pre-processor → news-creator.
//
// These tests verify that pre-processor's expectations of the news-creator
// HTTP/REST API (/api/v1/summarize) are documented as Pact contracts.
package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pact-foundation/pact-go/v2/consumer"
	"github.com/pact-foundation/pact-go/v2/matchers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	appconfig "pre-processor/config"
	"pre-processor/domain"
	"pre-processor/driver"
	"pre-processor/repository"
)

const pactDir = "../../../../pacts"

// SummarizeRequest mirrors driver.SummarizeRequest
type SummarizeRequest struct {
	ArticleID string `json:"article_id"`
	Content   string `json:"content"`
	Stream    bool   `json:"stream"`
	Priority  string `json:"priority,omitempty"`
}

// SummarizeResponse mirrors driver.SummarizeResponse
type SummarizeResponse struct {
	Success          bool     `json:"success"`
	ArticleID        string   `json:"article_id"`
	Summary          string   `json:"summary"`
	Model            string   `json:"model"`
	PromptTokens     *int     `json:"prompt_tokens,omitempty"`
	CompletionTokens *int     `json:"completion_tokens,omitempty"`
	TotalDurationMs  *float64 `json:"total_duration_ms,omitempty"`
}

func newNewsCreatorPact(t *testing.T) *consumer.V3HTTPMockProvider {
	t.Helper()
	mockProvider, err := consumer.NewV3Pact(consumer.MockHTTPProviderConfig{
		Consumer: "pre-processor",
		Provider: "news-creator",
		PactDir:  filepath.Join(pactDir),
	})
	require.NoError(t, err)
	return mockProvider
}

func TestNewsCreatorSummarizeContract(t *testing.T) {
	mockProvider := newNewsCreatorPact(t)

	err := mockProvider.
		AddInteraction().
		Given("the LLM model is loaded and ready").
		UponReceiving("a summarize request for a normal article").
		WithCompleteRequest(consumer.Request{
			Method: "POST",
			Path:   matchers.String("/api/v1/summarize"),
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"article_id": matchers.Like("article-001"),
				"content":    matchers.Like("This is a sufficiently long article content for summarization testing. It needs to be at least one hundred characters long to pass the minimum content length validation check."),
				"stream":     matchers.Like(false),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"success":    matchers.Like(true),
				"article_id": matchers.Like("article-001"),
				"summary":    matchers.Like("これはテスト記事の要約です。"),
				"model":      matchers.Like("gemma4-e4b-q4km"),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			apiURL := fmt.Sprintf("http://%s:%d/api/v1/summarize", config.Host, config.Port)

			payload := SummarizeRequest{
				ArticleID: "article-001",
				Content:   "This is a sufficiently long article content for summarization testing.",
				Stream:    false,
			}
			jsonData, _ := json.Marshal(payload)

			req, err := http.NewRequestWithContext(context.Background(), "POST", apiURL, strings.NewReader(string(jsonData)))
			if err != nil {
				return fmt.Errorf("failed to create request: %w", err)
			}
			req.Header.Set("Content-Type", "application/json")

			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return fmt.Errorf("request failed: %w", err)
			}
			defer resp.Body.Close()

			body, _ := io.ReadAll(resp.Body)
			var apiResp SummarizeResponse
			if err := json.Unmarshal(body, &apiResp); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			assert.True(t, apiResp.Success)
			assert.NotEmpty(t, apiResp.Summary)
			assert.NotEmpty(t, apiResp.Model)
			assert.Equal(t, "article-001", apiResp.ArticleID)
			return nil
		})
	require.NoError(t, err)
}

func TestNewsCreatorSummarizeQueueFullContract(t *testing.T) {
	mockProvider := newNewsCreatorPact(t)

	err := mockProvider.
		AddInteraction().
		Given("the LLM queue is full").
		UponReceiving("a summarize request when queue is full").
		WithCompleteRequest(consumer.Request{
			Method: "POST",
			Path:   matchers.String("/api/v1/summarize"),
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"article_id": matchers.Like("article-overflow"),
				"content":    matchers.Like("Content that arrives when the summarization queue is full. This article has sufficient length to pass the minimum content validation check of one hundred characters in the news-creator service."),
				"stream":     matchers.Like(false),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status: 429,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
				"Retry-After":  matchers.Like("30"),
			},
			Body: matchers.MapMatcher{
				"error": matchers.Like("queue full"),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			apiURL := fmt.Sprintf("http://%s:%d/api/v1/summarize", config.Host, config.Port)

			payload := SummarizeRequest{
				ArticleID: "article-overflow",
				Content:   "Content that arrives when queue is full.",
			}
			jsonData, _ := json.Marshal(payload)

			req, _ := http.NewRequestWithContext(context.Background(), "POST", apiURL, strings.NewReader(string(jsonData)))
			req.Header.Set("Content-Type", "application/json")

			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return fmt.Errorf("request failed: %w", err)
			}
			defer resp.Body.Close()

			assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
			assert.NotEmpty(t, resp.Header.Get("Retry-After"))
			return nil
		})
	require.NoError(t, err)
}

func TestNewsCreatorSummarizeWithPriorityContract(t *testing.T) {
	mockProvider := newNewsCreatorPact(t)

	err := mockProvider.
		AddInteraction().
		Given("the LLM model is loaded and ready").
		UponReceiving("a summarize request with HIGH priority").
		WithCompleteRequest(consumer.Request{
			Method: "POST",
			Path:   matchers.String("/api/v1/summarize"),
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"article_id": matchers.Like("article-rt"),
				"content":    matchers.Like("Real-time article content requiring immediate summarization. This article covers breaking news about artificial intelligence and needs to be processed with high priority for immediate delivery."),
				"stream":     matchers.Like(false),
				"priority":   matchers.String("high"),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"success":    matchers.Like(true),
				"article_id": matchers.Like("article-rt"),
				"summary":    matchers.Like("リアルタイム記事の要約。"),
				"model":      matchers.Like("gemma4-e4b-q4km"),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			apiURL := fmt.Sprintf("http://%s:%d/api/v1/summarize", config.Host, config.Port)

			payload := SummarizeRequest{
				ArticleID: "article-rt",
				Content:   "Real-time article content requiring immediate summarization.",
				Priority:  "high",
			}
			jsonData, _ := json.Marshal(payload)

			req, _ := http.NewRequestWithContext(context.Background(), "POST", apiURL, strings.NewReader(string(jsonData)))
			req.Header.Set("Content-Type", "application/json")

			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return fmt.Errorf("request failed: %w", err)
			}
			defer resp.Body.Close()

			body, _ := io.ReadAll(resp.Body)
			var apiResp SummarizeResponse
			if err := json.Unmarshal(body, &apiResp); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			assert.True(t, apiResp.Success)
			assert.NotEmpty(t, apiResp.Summary)
			return nil
		})
	require.NoError(t, err)
}

// TestNewsCreatorSummarizeWithPublishedDateContract records what the real driver sends.
func TestNewsCreatorSummarizeWithPublishedDateContract(t *testing.T) {
	mockProvider := newNewsCreatorPact(t)

	err := mockProvider.
		AddInteraction().
		Given("the LLM model is loaded and ready").
		UponReceiving("a summarize request for an article with a known published date").
		WithCompleteRequest(consumer.Request{
			Method: "POST",
			Path:   matchers.String("/api/v1/summarize"),
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"article_id":   matchers.Like("article-dated"),
				"content":      matchers.Like(datedArticleContent),
				"stream":       matchers.Like(false),
				"priority":     matchers.String("low"),
				"published_at": matchers.Regex("2026-03-25T09:30:00Z", `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z$`),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"success":    matchers.Like(true),
				"article_id": matchers.Like("article-dated"),
				"summary":    matchers.Like("これはテスト記事の要約です。"),
				"model":      matchers.Like("gemma4-e4b-q4km"),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			cfg := &appconfig.Config{NewsCreator: appconfig.NewsCreatorConfig{
				Host:    fmt.Sprintf("http://%s:%d", config.Host, config.Port),
				APIPath: "/api/v1/summarize",
				Timeout: 5 * time.Second,
			}}
			repo := repository.NewExternalAPIRepository(cfg, slog.New(slog.DiscardHandler), http.DefaultClient)
			summary, err := repo.SummarizeArticle(context.Background(), &domain.Article{
				ID:          "article-dated",
				Content:     datedArticleContent,
				PublishedAt: time.Date(2026, 3, 25, 18, 30, 0, 0, time.FixedZone("JST", 9*60*60)),
			}, "low")
			if err != nil {
				return err
			}
			assert.NotEmpty(t, summary.SummaryJapanese)
			return nil
		})
	require.NoError(t, err)
}

const datedArticleContent = "The city council approved a new library on Wednesday. Construction will start in June and the building will open to the public two years later."

// TranslateRequest mirrors driver.TranslateRequest
type TranslateRequest struct {
	ArticleID      string `json:"article_id"`
	Content        string `json:"content"`
	TargetLanguage string `json:"target_language"`
	Stream         bool   `json:"stream"`
	Priority       string `json:"priority,omitempty"`
	ForceRefresh   bool   `json:"force_refresh,omitempty"`
}

// TranslateResponse mirrors news-creator TranslateResponse
type TranslateResponse struct {
	Success        bool   `json:"success"`
	ArticleID      string `json:"article_id"`
	Translation    string `json:"translation"`
	TargetLanguage string `json:"target_language"`
	Model          string `json:"model"`
	IsCached       bool   `json:"is_cached"`
}

func TestNewsCreatorTranslateContract(t *testing.T) {
	mockProvider := newNewsCreatorPact(t)

	err := mockProvider.
		AddInteraction().
		Given("the LLM model is loaded and ready").
		UponReceiving("a translate request for an English article").
		WithCompleteRequest(consumer.Request{
			Method: "POST",
			Path:   matchers.String("/api/v1/translate"),
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"article_id":      matchers.Like("article-tr-001"),
				"content":         matchers.Like("This is an English article to translate into Japanese."),
				"target_language": matchers.String("ja"),
				"stream":          matchers.Like(false),
				"priority":        matchers.String("high"),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"success":         matchers.Like(true),
				"article_id":      matchers.Like("article-tr-001"),
				"translation":     matchers.Like("これは日本語へ翻訳された英語記事です。"),
				"target_language": matchers.String("ja"),
				"model":           matchers.Like("gemma4-e4b-12k"),
				"is_cached":       matchers.Like(false),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			apiURL := fmt.Sprintf("http://%s:%d/api/v1/translate", config.Host, config.Port)
			payload := TranslateRequest{
				ArticleID:      "article-tr-001",
				Content:        "This is an English article to translate into Japanese.",
				TargetLanguage: "ja",
				Stream:         false,
				Priority:       "high",
			}
			jsonData, _ := json.Marshal(payload)

			req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, apiURL, strings.NewReader(string(jsonData)))
			if err != nil {
				return fmt.Errorf("failed to create translate request: %w", err)
			}
			req.Header.Set("Content-Type", "application/json")

			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return fmt.Errorf("translate request failed: %w", err)
			}
			defer resp.Body.Close()

			body, _ := io.ReadAll(resp.Body)
			var apiResp TranslateResponse
			if err := json.Unmarshal(body, &apiResp); err != nil {
				return fmt.Errorf("failed to parse translate response: %w", err)
			}

			assert.True(t, apiResp.Success)
			assert.Equal(t, "article-tr-001", apiResp.ArticleID)
			assert.Equal(t, "ja", apiResp.TargetLanguage)
			assert.NotEmpty(t, apiResp.Translation)
			return nil
		})
	require.NoError(t, err)
}

func TestNewsCreatorPartialTranslateStreamContract(t *testing.T) {
	const stream = "data: \"First part.\"\n\nevent: truncated\ndata: \"\"\n\n"
	mockProvider := newNewsCreatorPact(t)

	err := mockProvider.
		AddInteraction().
		Given("the article is longer than one translation can cover").
		UponReceiving("a streaming translate request for an article that is too long").
		WithRequest(http.MethodPost, "/api/v1/translate", func(b *consumer.V3RequestBuilder) {
			b.JSONBody(matchers.MapMatcher{
				"article_id":      matchers.Like("article-tr-002"),
				"content":         matchers.Like("This is an English article to translate into Japanese."),
				"target_language": matchers.String("ja"),
				"stream":          matchers.Equality(true),
				"priority":        matchers.String("high"),
			})
		}).
		WillRespondWith(http.StatusOK, func(b *consumer.V3ResponseBuilder) {
			b.Body("text/event-stream; charset=utf-8", []byte(stream))
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			cfg := &appconfig.Config{NewsCreator: appconfig.NewsCreatorConfig{
				Host: fmt.Sprintf("http://%s:%d", config.Host, config.Port),
			}}
			body, err := driver.StreamArticleTranslatorAPIClient(
				context.Background(),
				driver.ArticlePayload{ID: "article-tr-002", Content: "<p>This is an English article to translate into Japanese.</p>"},
				"ja", false, cfg, slog.New(slog.DiscardHandler), "high", http.DefaultClient,
			)
			if err != nil {
				return fmt.Errorf("translate request failed: %w", err)
			}
			defer body.Close()

			received, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.Equal(t, stream, string(received))
			return nil
		})
	require.NoError(t, err)
}
