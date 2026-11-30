package handler

import (
	"bytes"
	"crypto/ed25519"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt-butterfly-facade/internal/client"
)

func TestNewProxyHandler(t *testing.T) {
	backendClient := client.NewBackendClientWithTransport(
		"http://localhost:9101",
		30*time.Second,
		5*time.Minute,
		http.DefaultTransport,
	)

	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 5*time.Minute)

	assert.NotNil(t, handler)
}

func TestProxyHandler_ApplyConnectTimeout_WithHeader(t *testing.T) {
	backendClient := client.NewBackendClientWithTransport(
		"http://localhost:9101",
		30*time.Second,
		5*time.Minute,
		http.DefaultTransport,
	)
	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 5*time.Minute)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/test", nil)
	req.Header.Set("Connect-Timeout-Ms", "120000")

	newReq, cancel := handler.applyConnectTimeout(req)
	defer cancel()

	deadline, ok := newReq.Context().Deadline()
	assert.True(t, ok)
	// Should be ~120s from now
	remaining := time.Until(deadline)
	assert.Greater(t, remaining, 119*time.Second)
	assert.LessOrEqual(t, remaining, 120*time.Second)
}

func TestProxyHandler_ApplyConnectTimeout_WithoutHeader(t *testing.T) {
	backendClient := client.NewBackendClientWithTransport(
		"http://localhost:9101",
		30*time.Second,
		5*time.Minute,
		http.DefaultTransport,
	)
	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 5*time.Minute)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/test", nil)

	newReq, cancel := handler.applyConnectTimeout(req)
	defer cancel()

	deadline, ok := newReq.Context().Deadline()
	assert.True(t, ok)
	// Should be ~30s (default) from now
	remaining := time.Until(deadline)
	assert.Greater(t, remaining, 29*time.Second)
	assert.LessOrEqual(t, remaining, 30*time.Second)
}

func TestProxyHandler_ApplyConnectTimeout_CappedAt5Minutes(t *testing.T) {
	backendClient := client.NewBackendClientWithTransport(
		"http://localhost:9101",
		30*time.Second,
		5*time.Minute,
		http.DefaultTransport,
	)
	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 5*time.Minute)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/test", nil)
	req.Header.Set("Connect-Timeout-Ms", "999999999") // ~277 hours

	newReq, cancel := handler.applyConnectTimeout(req)
	defer cancel()

	deadline, ok := newReq.Context().Deadline()
	assert.True(t, ok)
	// Should be capped at 5 minutes
	remaining := time.Until(deadline)
	assert.Greater(t, remaining, 4*time.Minute+59*time.Second)
	assert.LessOrEqual(t, remaining, 5*time.Minute)
}

func TestProxyHandler_ApplyConnectTimeout_StreamingUsesStreamingTimeout(t *testing.T) {
	backendClient := client.NewBackendClientWithTransport(
		"http://localhost:9101",
		30*time.Second,
		40*time.Minute,
		http.DefaultTransport,
	)
	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 40*time.Minute)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.augur.v2.AugurService/StreamChat", nil)

	newReq, cancel := handler.applyConnectTimeout(req)
	defer cancel()

	deadline, ok := newReq.Context().Deadline()
	assert.True(t, ok)
	// Streaming requests should get streaming timeout (~40 min), not default (~30s)
	remaining := time.Until(deadline)
	assert.Greater(t, remaining, 39*time.Minute+59*time.Second)
	assert.LessOrEqual(t, remaining, 40*time.Minute)
}

func TestProxyHandler_ApplyConnectTimeout_StreamingNotCappedAtUnaryMax(t *testing.T) {
	backendClient := client.NewBackendClientWithTransport(
		"http://localhost:9101",
		30*time.Second,
		40*time.Minute,
		http.DefaultTransport,
	)
	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 40*time.Minute)

	// Streaming request with Connect-Timeout-Ms = 10 minutes (exceeds unary 5 min cap)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.knowledge_home.v1.KnowledgeHomeService/StreamKnowledgeHomeUpdates", nil)
	req.Header.Set("Connect-Timeout-Ms", "600000") // 10 min

	newReq, cancel := handler.applyConnectTimeout(req)
	defer cancel()

	deadline, ok := newReq.Context().Deadline()
	assert.True(t, ok)
	// Should be ~10 min, NOT capped at 5 min (unary cap)
	remaining := time.Until(deadline)
	assert.Greater(t, remaining, 9*time.Minute+59*time.Second)
	assert.LessOrEqual(t, remaining, 10*time.Minute)
}

func TestProxyHandler_ApplyConnectTimeout_StreamingCappedAtStreamingMax(t *testing.T) {
	backendClient := client.NewBackendClientWithTransport(
		"http://localhost:9101",
		30*time.Second,
		40*time.Minute,
		http.DefaultTransport,
	)
	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 40*time.Minute)

	// Streaming request with absurdly large Connect-Timeout-Ms
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/StreamFeedStats", nil)
	req.Header.Set("Connect-Timeout-Ms", "999999999") // ~277 hours

	newReq, cancel := handler.applyConnectTimeout(req)
	defer cancel()

	deadline, ok := newReq.Context().Deadline()
	assert.True(t, ok)
	// Should be capped at streaming max (40 min), not unary max (5 min)
	remaining := time.Until(deadline)
	assert.Greater(t, remaining, 39*time.Minute+59*time.Second)
	assert.LessOrEqual(t, remaining, 40*time.Minute)
}

func TestProxyHandler_ApplyConnectTimeout_UnaryUsesDefaultTimeout(t *testing.T) {
	backendClient := client.NewBackendClientWithTransport(
		"http://localhost:9101",
		30*time.Second,
		5*time.Minute,
		http.DefaultTransport,
	)
	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 5*time.Minute)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/GetFeedStats", nil)

	newReq, cancel := handler.applyConnectTimeout(req)
	defer cancel()

	deadline, ok := newReq.Context().Deadline()
	assert.True(t, ok)
	// Unary requests should get default timeout (~30s)
	remaining := time.Until(deadline)
	assert.Greater(t, remaining, 29*time.Second)
	assert.LessOrEqual(t, remaining, 30*time.Second)
}

func TestProxyHandler_ServeHTTP_Success(t *testing.T) {
	// Create mock backend
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/alt.feeds.v2.FeedService/GetFeedStats", r.URL.Path)
		assert.NotEmpty(t, r.Header.Get("X-Alt-Backend-Token"))

		w.Header().Set("Content-Type", "application/proto")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("response"))
	}))
	defer backend.Close()

	backendClient := client.NewBackendClientWithTransport(
		backend.URL,
		30*time.Second,
		5*time.Minute,
		http.DefaultTransport,
	)

	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 5*time.Minute)

	// Create request with valid token
	req := httptest.NewRequestWithContext(t.Context(),
		http.MethodPost,
		"/alt.feeds.v2.FeedService/GetFeedStats",
		strings.NewReader("request"),
	)
	req.Header.Set("Content-Type", "application/proto")
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "response", recorder.Body.String())
}

func TestProxyHandler_ServeHTTP_MissingToken(t *testing.T) {
	backendClient := client.NewBackendClientWithTransport(
		"http://localhost:9101",
		30*time.Second,
		5*time.Minute,
		http.DefaultTransport,
	)

	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 5*time.Minute)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/test", nil)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, req)

	assert.Equal(t, http.StatusUnauthorized, recorder.Code)
}

func TestProxyHandler_ServeHTTP_InvalidToken(t *testing.T) {
	backendClient := client.NewBackendClientWithTransport(
		"http://localhost:9101",
		30*time.Second,
		5*time.Minute,
		http.DefaultTransport,
	)

	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 5*time.Minute)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/test", nil)
	req.Header.Set("X-Alt-Backend-Token", "invalid-token")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, req)

	assert.Equal(t, http.StatusUnauthorized, recorder.Code)
}

func TestProxyHandler_ServeHTTP_BackendError(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("internal error"))
	}))
	defer backend.Close()

	backendClient := client.NewBackendClientWithTransport(
		backend.URL,
		30*time.Second,
		5*time.Minute,
		http.DefaultTransport,
	)

	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 5*time.Minute)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/test", nil)
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, req)

	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
}

func TestProxyHandler_ServeHTTP_StreamingRequest(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/alt.feeds.v2.FeedService/StreamFeedStats", r.URL.Path)

		w.Header().Set("Content-Type", "application/connect+proto")
		w.WriteHeader(http.StatusOK)

		flusher, _ := w.(http.Flusher)
		for i := 0; i < 3; i++ {
			_, _ = w.Write([]byte("chunk"))
			flusher.Flush()
		}
	}))
	defer backend.Close()

	backendClient := client.NewBackendClientWithTransport(
		backend.URL,
		30*time.Second,
		5*time.Minute,
		http.DefaultTransport,
	)

	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 5*time.Minute)

	req := httptest.NewRequestWithContext(t.Context(),
		http.MethodPost,
		"/alt.feeds.v2.FeedService/StreamFeedStats",
		nil,
	)
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)

	assert.Equal(t, http.StatusOK, recorder.Code)
	body, err := io.ReadAll(recorder.Body)
	require.NoError(t, err)
	// All 3 streamed chunks must be forwarded intact, not just a substring of
	// one of them — catches truncation/buffering regressions that "Contains"
	// alone would miss.
	assert.Equal(t, "chunkchunkchunk", string(body))
}

// TestProxyHandler_ServeHTTP_LogsAccess gives ops a breadcrumb per proxy hop.
// Without this the BFF chain (SvelteKit → butterfly-facade → alt-backend) has
// an observability gap that hides whether a Connect-RPC request reached the
// facade at all. See plan db-dwir7y3s Phase 1-C.
func TestProxyHandler_ServeHTTP_LogsAccess(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"accepted":true}`))
	}))
	defer backend.Close()

	backendClient := client.NewBackendClientWithTransport(
		backend.URL,
		30*time.Second,
		5*time.Minute,
		http.DefaultTransport,
	)

	buf := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo}))

	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", logger, 30*time.Second, 5*time.Minute)

	req := httptest.NewRequestWithContext(t.Context(),
		http.MethodPost,
		"/alt.knowledge_home.v1.KnowledgeHomeService/GetKnowledgeHome",
		strings.NewReader(`{}`),
	)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)

	assert.Equal(t, http.StatusOK, recorder.Code)
	out := buf.String()
	assert.Contains(t, out, `"msg":"bff.proxy_request"`, "expected inbound access log")
	assert.Contains(t, out, `"path":"/alt.knowledge_home.v1.KnowledgeHomeService/GetKnowledgeHome"`)
	assert.Contains(t, out, `"streaming":false`)
	assert.Contains(t, out, `"msg":"bff.proxy_response"`, "expected outbound response log")
	assert.Contains(t, out, `"status":200`)
}

// createValidToken creates a valid JWT for testing
func createValidToken(t *testing.T, key ed25519.PrivateKey) string {
	t.Helper()

	claims := jwt.MapClaims{
		"sub":   uuid.New().String(),
		"email": "test@example.com",
		"role":  "user",
		"sid":   "session-123",
		"iss":   "auth-hub",
		"aud":   []string{"alt-backend"},
		"exp":   time.Now().Add(time.Hour).Unix(),
		"iat":   time.Now().Unix(),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	tokenStr, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("failed to create test token: %v", err)
	}
	return tokenStr
}

func TestProxyHandler_ServeHTTP_RejectsOversizedUnaryRequestBody(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	backendClient := client.NewBackendClientWithTransport(
		backend.URL,
		30*time.Second,
		5*time.Minute,
		http.DefaultTransport,
	)
	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 5*time.Minute)
	token := createValidToken(t, testPrivateKey)

	t.Run("known Content-Length exceeding maxRequestBodyBytes", func(t *testing.T) {
		oversized := bytes.NewReader(make([]byte, maxRequestBodyBytes+1))
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/GetFeedStats", oversized)
		req.Header.Set("Content-Type", "application/proto")
		req.Header.Set("X-Alt-Backend-Token", token)

		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)

		assert.Equal(t, http.StatusRequestEntityTooLarge, recorder.Code)
	})

	t.Run("unknown Content-Length stream exceeding maxRequestBodyBytes", func(t *testing.T) {
		oversizedStream := io.NopCloser(bytes.NewReader(make([]byte, maxRequestBodyBytes+1)))
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/GetFeedStats", nil)
		req.Body = oversizedStream
		req.ContentLength = -1
		req.Header.Set("Content-Type", "application/proto")
		req.Header.Set("X-Alt-Backend-Token", token)

		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)

		assert.Equal(t, http.StatusRequestEntityTooLarge, recorder.Code)
	})
}

type zeroReader struct {
	remaining int64
}

func (z *zeroReader) Read(p []byte) (int, error) {
	if z.remaining <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > z.remaining {
		p = p[:z.remaining]
	}
	for i := range p {
		p[i] = 'a'
	}
	z.remaining -= int64(len(p))
	return len(p), nil
}

func TestProxyHandler_ServeHTTP_BoundsUnaryResponseBody(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/proto")
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, &zeroReader{remaining: maxResponseBodyBytes + 1024})
	}))
	defer backend.Close()

	backendClient := client.NewBackendClientWithTransport(
		backend.URL,
		30*time.Second,
		5*time.Minute,
		http.DefaultTransport,
	)
	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 5*time.Minute)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/GetFeedStats", strings.NewReader("req"))
	req.Header.Set("Content-Type", "application/proto")
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, int(maxResponseBodyBytes), recorder.Body.Len())
}

func TestIsStreamingProcedure_IncludesAllPublicServerStreamingRPCs(t *testing.T) {
	paths := []string{
		"/alt.feeds.v2.FeedService/StreamFeedStats",
		"/alt.feeds.v2.FeedService/StreamSummarize",
		"/alt.feeds.v2.FeedService/StreamTranslate",
		"/alt.augur.v2.AugurService/StreamChat",
		"/alt.morning_letter.v2.MorningLetterService/StreamChat",
		"/alt.knowledge_home.v1.KnowledgeHomeService/StreamKnowledgeHomeUpdates",
		"/alt.acolyte.v1.AcolyteService/StreamRunProgress",
		"/alt.tts.v1.TTSService/SynthesizeStream",
		"/alt.articles.v2.ArticleService/StreamArticleTags",
		"/alt.recap.v2.JobStatusService/StreamJobProgress",
	}

	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			assert.True(t, isStreamingProcedure(path), "expected %s to be recognized as a streaming procedure", path)
		})
	}
}
