package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rag-orchestrator/internal/fsperm"
	"rag-orchestrator/internal/usecase"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type probeReportWire struct {
	TotalCases     int                    `json:"total_cases"`
	HitCount       int                    `json:"hit_count"`
	MissCount      int                    `json:"miss_count"`
	ErrorCount     int                    `json:"error_count"`
	ContextHitRate float64                `json:"context_hit_rate"`
	MeanPosition   float64                `json:"mean_position"`
	Results        []probeResultWireEntry `json:"results"`
}

type probeResultWireEntry struct {
	CaseID            string `json:"case_id"`
	ArticleID         string `json:"article_id"`
	ExpectedSubstring string `json:"expected_substring"`
	Hit               bool   `json:"hit"`
	Position          int    `json:"position"`
	ContextCount      int    `json:"context_count"`
	Error             string `json:"error"`
}

func mustMarshalMetaSSE(t *testing.T, meta usecase.StreamMeta) string {
	t.Helper()
	b, err := json.Marshal(meta)
	require.NoError(t, err)
	return fmt.Sprintf("event: meta\ndata: %s\n\n", string(b))
}

func readJSONReportFromDir(t *testing.T, dir, name string) probeReportWire {
	t.Helper()
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })

	data, err := root.ReadFile(name)
	require.NoError(t, err)

	var report probeReportWire
	require.NoError(t, json.Unmarshal(data, &report))
	return report
}

func TestRun_ArticleProbeSendsFrontendScopedQueryAndAuthHeaders(t *testing.T) {
	const (
		articleID    = "00000000-0000-4000-8000-00000000005e"
		articleTitle = "Example Performance Study | Synthetic Wire"
		question     = "記事の後半で述べられたレイテンシは？"
		customUserID = "11111111-2222-4333-8444-555555555555"
		ragToken     = "rag-api-secret-token-value-1234567890"
		backendToken = "backend-jwt-secret-value-abcdef"
	)

	writeProbeGolden := func(t *testing.T, dir string) string {
		t.Helper()
		p := filepath.Join(dir, "golden.json")
		body := fmt.Sprintf(`[{
			"id": "probe-header-check",
			"query": %q,
			"category": "article-scoped",
			"article_id": %q,
			"expected_substring": "14ms",
			"article_scope": {"article_id": %q, "title": %q},
			"tags": ["article-scoped", "article-probe", "synthetic"],
			"expected": {"retrieval_scope": "article_only"}
		}]`, question, articleID, articleID, articleTitle)
		require.NoError(t, os.WriteFile(p, []byte(body), fsperm.SecretFile))
		return p
	}

	t.Run("posts to /v1/rag/answer/stream with scoped query, tokens from files, no persist warning, no secret logs", func(t *testing.T) {
		clearEvalTokenEnvs(t)
		tmp := t.TempDir()
		goldenPath := writeProbeGolden(t, tmp)
		ragTokPath := filepath.Join(tmp, "rag.tok")
		backendTokPath := filepath.Join(tmp, "backend.jwt")
		reportPath := filepath.Join(tmp, "probe_report.json")
		require.NoError(t, os.WriteFile(ragTokPath, []byte(ragToken+"\n"), fsperm.SecretFile))
		require.NoError(t, os.WriteFile(backendTokPath, []byte(backendToken+"\n"), fsperm.SecretFile))

		opts, _, parseErr := parseEvalFlagsForTest(t, []string{
			"-mode", "article-probe",
			"-addr", "http://rag-eval.local:9010/",
			"-user-id", customUserID,
			"-golden", goldenPath,
			"-rag-api-token-file", ragTokPath,
			"-backend-token-file", backendTokPath,
			"-report", reportPath,
		})
		require.Empty(t, parseErr, "parseFlags must accept -mode article-probe and token flags")

		var (
			gotMethod       string
			gotURL          string
			gotAuth         string
			gotBackendToken string
			gotUserIDHeader string
			gotBody         struct {
				Query  string `json:"query"`
				UserID string `json:"user_id"`
			}
		)

		installRoundTripper(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
			gotMethod = req.Method
			gotURL = req.URL.String()
			gotAuth = req.Header.Get("Authorization")
			gotBackendToken = req.Header.Get("X-Alt-Backend-Token")
			gotUserIDHeader = req.Header.Get("X-Alt-User-Id")
			require.NoError(t, json.NewDecoder(req.Body).Decode(&gotBody))

			sse := mustMarshalMetaSSE(t, usecase.StreamMeta{
				Contexts: []usecase.ContextItem{
					{ChunkText: "Tail benchmark showed latency at 14ms.", ArticleID: articleID},
				},
			})
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		}))

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		require.NoError(t, run(opts, logger))

		assert.Equal(t, http.MethodPost, gotMethod)
		assert.Equal(t, "http://rag-eval.local:9010/v1/rag/answer/stream", gotURL)
		assert.Equal(t, "Bearer "+ragToken, gotAuth)
		assert.Equal(t, backendToken, gotBackendToken)
		assert.Equal(t, customUserID, gotUserIDHeader)
		assert.Equal(t, customUserID, gotBody.UserID)

		parsed := usecase.ParseQueryIntent(gotBody.Query)
		assert.Equal(t, usecase.IntentArticleScoped, parsed.IntentType)
		assert.Equal(t, articleID, parsed.ArticleID)
		assert.Equal(t, articleTitle, parsed.ArticleTitle)
		assert.Equal(t, question, parsed.UserQuestion)

		report := readJSONReportFromDir(t, tmp, "probe_report.json")
		assert.Equal(t, 1, report.TotalCases)
		assert.Equal(t, 1, report.HitCount)
		assert.InDelta(t, 1.0, report.ContextHitRate, 1e-9)
		assert.InDelta(t, 1.0, report.MeanPosition, 1e-9)

		logs := logBuf.String()
		assert.NotContains(t, logs, ragToken, "RAG API token must never be logged")
		assert.NotContains(t, logs, backendToken, "backend token must never be logged")
		assert.NotContains(t, logs, "level=WARN",
			"non-persisting article-probe mode must not emit the StreamChat persistence warning")
	})

	t.Run("omits Authorization and X-Alt-Backend-Token when tokens are unset", func(t *testing.T) {
		clearEvalTokenEnvs(t)
		tmp := t.TempDir()
		goldenPath := writeProbeGolden(t, tmp)

		opts, _, parseErr := parseEvalFlagsForTest(t, []string{
			"-mode", "article-probe",
			"-addr", "http://rag-eval.local:9010",
			"-golden", goldenPath,
		})
		require.Empty(t, parseErr, "parseFlags must accept -mode article-probe")

		var hasAuth, hasBackend bool
		installRoundTripper(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
			_, hasAuth = req.Header["Authorization"]
			_, hasBackend = req.Header["X-Alt-Backend-Token"]
			sse := mustMarshalMetaSSE(t, usecase.StreamMeta{
				Contexts: []usecase.ContextItem{{ChunkText: "14ms"}},
			})
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		}))

		require.NoError(t, run(opts, slog.New(slog.NewTextHandler(io.Discard, nil))))
		assert.False(t, hasAuth, "Authorization header must be omitted when RAG API token is unset")
		assert.False(t, hasBackend, "X-Alt-Backend-Token header must be omitted when backend token is unset")
	})
}

func TestRun_ArticleProbeCancelsStreamImmediatelyAfterMeta(t *testing.T) {
	const articleID = "00000000-0000-4000-8000-00000000005e"
	clearEvalTokenEnvs(t)

	tmp := t.TempDir()
	goldenPath := filepath.Join(tmp, "golden.json")
	reportPath := filepath.Join(tmp, "report.json")
	goldenBody := fmt.Sprintf(`[{
		"id": "probe-cancel",
		"query": "What was the final throughput?",
		"category": "article-scoped",
		"article_id": %q,
		"expected_substring": "42,000 req/s",
		"tags": ["article-scoped", "article-probe", "synthetic"],
		"expected": {"retrieval_scope": "article_only"}
	}]`, articleID)
	require.NoError(t, os.WriteFile(goldenPath, []byte(goldenBody), fsperm.SecretFile))

	opts, _, parseErr := parseEvalFlagsForTest(t, []string{
		"-mode", "article-probe",
		"-addr", "http://rag-eval.local:9010",
		"-golden", goldenPath,
		"-report", reportPath,
	})
	require.Empty(t, parseErr, "parseFlags must accept -mode article-probe")

	reqCanceled := make(chan struct{})
	installRoundTripper(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		pr, pw := io.Pipe()

		go func() {
			defer func() { _ = pw.Close() }()
			_, _ = io.WriteString(pw, ":\n\n")
			_, _ = io.WriteString(pw, "event: progress\ndata: \"searching\"\n\n")
			_, _ = io.WriteString(pw, mustMarshalMetaSSE(t, usecase.StreamMeta{
				Contexts: []usecase.ContextItem{
					{ChunkText: "Section 1: Background"},
					{ChunkText: "Section 5: Peak throughput reached 42,000 req/s."},
					{ChunkText: "Section 6: Acknowledgements"},
				},
			}))

			// Simulate a slow LLM generation phase: do not emit delta/done or EOF.
			// The probe must cancel the request context immediately after event: meta.
			<-req.Context().Done()
			close(reqCanceled)
		}()

		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       pr,
		}, nil
	}))

	done := make(chan error, 1)
	go func() {
		done <- run(opts, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("article-probe did not cancel stream after event: meta")
	}

	select {
	case <-reqCanceled:
	case <-time.After(1 * time.Second):
		t.Fatal("expected request context to be cancelled immediately after event: meta")
	}

	report := readJSONReportFromDir(t, tmp, "report.json")
	require.Len(t, report.Results, 1)
	assert.True(t, report.Results[0].Hit)
	assert.Equal(t, 2, report.Results[0].Position)
	assert.Equal(t, 3, report.Results[0].ContextCount)
	assert.Empty(t, report.Results[0].Error)
}

func TestRun_ArticleProbeHandlesLargeMetaPayload(t *testing.T) {
	const (
		articleID = "00000000-0000-4000-8000-00000000005f"
		needle    = "Example Late-Chunk Marker 98765"
	)
	clearEvalTokenEnvs(t)

	tmp := t.TempDir()
	goldenPath := filepath.Join(tmp, "golden.json")
	reportPath := filepath.Join(tmp, "report.json")
	goldenBody := fmt.Sprintf(`[{
		"id": "probe-large-meta",
		"query": "後半のマーカーは？",
		"category": "article-scoped",
		"article_id": %q,
		"expected_substring": %q,
		"tags": ["article-scoped", "article-probe", "synthetic"],
		"expected": {"retrieval_scope": "article_only"}
	}]`, articleID, needle)
	require.NoError(t, os.WriteFile(goldenPath, []byte(goldenBody), fsperm.SecretFile))

	opts, _, parseErr := parseEvalFlagsForTest(t, []string{
		"-mode", "article-probe",
		"-addr", "http://rag-eval.local:9010",
		"-golden", goldenPath,
		"-report", reportPath,
	})
	require.Empty(t, parseErr, "parseFlags must accept -mode article-probe")

	// Build 20 chunks of ~10 KiB each (~200 KiB single SSE data line, >3x bufio.MaxScanTokenSize).
	contexts := make([]usecase.ContextItem, 20)
	padding := strings.Repeat("Example filler sentence for large meta payload verification. ", 170)
	for i := range contexts {
		text := fmt.Sprintf("Chunk %d: %s", i+1, padding)
		if i == 17 {
			text += " " + needle
		}
		contexts[i] = usecase.ContextItem{
			ChunkText: text,
			ArticleID: articleID,
		}
	}
	sse := mustMarshalMetaSSE(t, usecase.StreamMeta{Contexts: contexts})
	require.Greater(t, len(sse), 128*1024, "test payload must exceed default 64 KiB bufio.Scanner limit")

	installRoundTripper(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		pr, pw := io.Pipe()
		go func() {
			defer func() { _ = pw.Close() }()
			_, _ = io.WriteString(pw, sse)
			<-req.Context().Done()
		}()
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       pr,
		}, nil
	}))

	require.NoError(t, run(opts, slog.New(slog.NewTextHandler(io.Discard, nil))))

	report := readJSONReportFromDir(t, tmp, "report.json")
	require.Len(t, report.Results, 1)
	assert.Empty(t, report.Results[0].Error, "large event: meta payload (>128 KiB) must parse cleanly")
	assert.True(t, report.Results[0].Hit)
	assert.Equal(t, 18, report.Results[0].Position)
	assert.Equal(t, 20, report.Results[0].ContextCount)
}

func TestRun_ArticleProbeReportMetricsMissesAndErrors(t *testing.T) {
	const ragSecret = "super-secret-rag-bearer-env-value"
	clearEvalTokenEnvs(t)
	t.Setenv(testRAGAPITokenEnv, ragSecret)

	tmp := t.TempDir()
	goldenPath := filepath.Join(tmp, "golden.json")
	reportPath := filepath.Join(tmp, "report.json")
	goldenBody := `[
		{
			"id": "general-non-probe",
			"query": "General question",
			"category": "recall-miss",
			"expected": {"retrieval_scope": "global"}
		},
		{
			"id": "probe-hit-pos1",
			"query": "Q1",
			"category": "article-scoped",
			"article_id": "00000000-0000-4000-8000-00000000005e",
			"expected_substring": "AlphaMarker",
			"expected": {"retrieval_scope": "article_only"}
		},
		{
			"id": "probe-hit-pos3",
			"query": "Q2",
			"category": "article-scoped",
			"article_id": "00000000-0000-4000-8000-00000000005f",
			"expected_substring": "BetaMarker",
			"expected": {"retrieval_scope": "article_only"}
		},
		{
			"id": "probe-miss",
			"query": "Q3",
			"category": "article-scoped",
			"article_id": "00000000-0000-4000-8000-000000000060",
			"expected_substring": "MissingMarker",
			"expected": {"retrieval_scope": "article_only"}
		},
		{
			"id": "probe-err-http401",
			"query": "Q4",
			"category": "article-scoped",
			"article_id": "00000000-0000-4000-8000-000000000061",
			"expected_substring": "NeverReached1",
			"expected": {"retrieval_scope": "article_only"}
		},
		{
			"id": "probe-err-fallback",
			"query": "Q5",
			"category": "article-scoped",
			"article_id": "00000000-0000-4000-8000-000000000062",
			"expected_substring": "NeverReached2",
			"expected": {"retrieval_scope": "article_only"}
		},
		{
			"id": "probe-err-eof",
			"query": "Q6",
			"category": "article-scoped",
			"article_id": "00000000-0000-4000-8000-000000000063",
			"expected_substring": "NeverReached3",
			"expected": {"retrieval_scope": "article_only"}
		}
	]`
	require.NoError(t, os.WriteFile(goldenPath, []byte(goldenBody), fsperm.SecretFile))

	opts, _, parseErr := parseEvalFlagsForTest(t, []string{
		"-mode", "article-probe",
		"-addr", "http://rag-eval.local:9010",
		"-golden", goldenPath,
		"-report", reportPath,
	})
	require.Empty(t, parseErr, "parseFlags must accept -mode article-probe")

	callCount := 0
	installRoundTripper(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		callCount++
		assert.Equal(t, "Bearer "+ragSecret, req.Header.Get("Authorization"))

		var body struct {
			Query string `json:"query"`
		}
		require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
		parsed := usecase.ParseQueryIntent(body.Query)

		switch parsed.ArticleID {
		case "00000000-0000-4000-8000-00000000005e":
			sse := mustMarshalMetaSSE(t, usecase.StreamMeta{
				Contexts: []usecase.ContextItem{
					{ChunkText: "AlphaMarker in first chunk"},
					{ChunkText: "Second chunk"},
				},
			})
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		case "00000000-0000-4000-8000-00000000005f":
			sse := mustMarshalMetaSSE(t, usecase.StreamMeta{
				Contexts: []usecase.ContextItem{
					{ChunkText: "Intro"},
					{ChunkText: "Middle"},
					{ChunkText: "Tail with BetaMarker"},
					{ChunkText: "Duplicate BetaMarker"},
				},
			})
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		case "00000000-0000-4000-8000-000000000060":
			sse := mustMarshalMetaSSE(t, usecase.StreamMeta{
				Contexts: []usecase.ContextItem{
					{ChunkText: "Opening paragraph"},
					{ChunkText: "Second paragraph"},
				},
			})
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		case "00000000-0000-4000-8000-000000000061":
			return &http.Response{
				StatusCode: http.StatusUnauthorized,
				Status:     "401 Unauthorized",
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"error":"unauthorized"}`)),
			}, nil
		case "00000000-0000-4000-8000-000000000062":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader("event: fallback\ndata: \"retrieval_empty\"\n\n")),
			}, nil
		default:
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader("event: progress\ndata: \"searching\"\n\n")),
			}, nil
		}
	}))

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	require.NoError(t, run(opts, logger))

	assert.Equal(t, 6, callCount, "article-probe mode must skip non-probe cases and run all 6 article-probe cases")
	assert.NotContains(t, logBuf.String(), ragSecret, "RAG API token must never appear in logs")

	report := readJSONReportFromDir(t, tmp, "report.json")
	assert.Equal(t, 6, report.TotalCases)
	assert.Equal(t, 2, report.HitCount)
	assert.Equal(t, 1, report.MissCount)
	assert.Equal(t, 3, report.ErrorCount)
	assert.InDelta(t, 2.0/6.0, report.ContextHitRate, 1e-6)
	assert.InDelta(t, 2.0, report.MeanPosition, 1e-6, "mean position must average hits only: (1+3)/2 = 2.0")

	byID := make(map[string]probeResultWireEntry, len(report.Results))
	for _, r := range report.Results {
		byID[r.CaseID] = r
		assert.NotContains(t, r.Error, ragSecret, "error messages must never leak bearer tokens")
	}

	assert.True(t, byID["probe-hit-pos1"].Hit)
	assert.Equal(t, 1, byID["probe-hit-pos1"].Position)
	assert.Equal(t, 2, byID["probe-hit-pos1"].ContextCount)

	assert.True(t, byID["probe-hit-pos3"].Hit)
	assert.Equal(t, 3, byID["probe-hit-pos3"].Position)
	assert.Equal(t, 4, byID["probe-hit-pos3"].ContextCount)

	assert.False(t, byID["probe-miss"].Hit)
	assert.Equal(t, 0, byID["probe-miss"].Position)
	assert.Equal(t, 2, byID["probe-miss"].ContextCount)
	assert.Empty(t, byID["probe-miss"].Error)

	assert.False(t, byID["probe-err-http401"].Hit)
	assert.Contains(t, byID["probe-err-http401"].Error, "401")

	assert.False(t, byID["probe-err-fallback"].Hit)
	assert.NotEmpty(t, byID["probe-err-fallback"].Error)

	assert.False(t, byID["probe-err-eof"].Hit)
	assert.NotEmpty(t, byID["probe-err-eof"].Error)
}
