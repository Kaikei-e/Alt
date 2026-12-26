package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt-butterfly-facade/internal/client"
)

type failingReader struct {
	err error
}

func (f failingReader) Read([]byte) (int, error) {
	return 0, f.err
}

type countingReader struct {
	remaining int64
	readBytes atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	if c.remaining <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > c.remaining {
		p = p[:c.remaining]
	}
	for i := range p {
		p[i] = 'x'
	}
	c.remaining -= int64(len(p))
	c.readBytes.Add(int64(len(p)))
	return len(p), nil
}

func TestCopyResponseHeaders_ForwardsRetryAfterAndFailureScope(t *testing.T) {
	src := make(http.Header)
	src.Set("Content-Type", "application/json")
	src.Set("Retry-After", "15")
	src.Set(FailureScopeHeader, FailureScopeHost)
	src.Set("Grpc-Status", "14")
	src.Set("Grpc-Message", "unavailable")

	dst := make(http.Header)
	copyResponseHeaders(src, dst)

	assert.Equal(t, "application/json", dst.Get("Content-Type"))
	assert.Equal(t, "15", dst.Get("Retry-After"))
	assert.Equal(t, FailureScopeHost, dst.Get(FailureScopeHeader))
	assert.Equal(t, "14", dst.Get("Grpc-Status"))
	assert.Equal(t, "unavailable", dst.Get("Grpc-Message"))
}

func TestProxyHandler_StreamingForwardsRetryAfterAndFailureScope(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "12")
		w.Header().Set(FailureScopeHeader, FailureScopeHost)
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"code":"unavailable","message":"publisher down"}`))
	}))
	defer backend.Close()

	backendClient := client.NewBackendClientWithTransport(
		backend.URL,
		30*time.Second,
		5*time.Minute,
		http.DefaultTransport,
	)
	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 30*time.Second, 5*time.Minute)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/StreamSummarize", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Content-Type", "application/connect+json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "12", rec.Header().Get("Retry-After"))
	assert.Equal(t, FailureScopeHost, rec.Header().Get(FailureScopeHeader))
}

func TestBFFHandler_StreamingPreservesValidConnectErrorAndHeaders(t *testing.T) {
	const rawBody = `{"code":"unavailable","message":"publisher timed out","details":[{"type":"test.Detail","value":"AAAA"}]}`

	tests := []struct {
		name        string
		status      int
		contentType string
		code        string
		message     string
		retryAfter  string
		scope       string
		rawBody     string
	}{
		{
			name:        "503 with details and retry hints",
			status:      http.StatusServiceUnavailable,
			contentType: "application/json; charset=utf-8",
			code:        "unavailable",
			message:     "publisher timed out",
			retryAfter:  "12",
			scope:       FailureScopeHost,
			rawBody:     rawBody,
		},
		{
			name:        "429 resource_exhausted with retry hints",
			status:      http.StatusTooManyRequests,
			contentType: "application/json",
			code:        "resource_exhausted",
			message:     "rate limit exceeded upstream",
			retryAfter:  "8",
			scope:       FailureScopeHost,
			rawBody:     `{"code":"resource_exhausted","message":"rate limit exceeded upstream"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tt.contentType)
				w.Header().Set("Retry-After", tt.retryAfter)
				w.Header().Set(FailureScopeHeader, tt.scope)
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.rawBody))
			}))
			defer backend.Close()

			handler := createTestBFFHandlerWithBackend(t, backend.URL, testPublicKey, BFFConfig{
				EnableErrorNormalization: true,
			})
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/StreamSummarize", bytes.NewReader([]byte(`{}`)))
			req.Header.Set("Content-Type", "application/connect+json")
			req.Header.Set("Connect-Protocol-Version", "1")
			req.Header.Set("X-Alt-Backend-Token", createTestToken(t, testPrivateKey))
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			require.Equal(t, tt.status, rec.Code)
			assert.Equal(t, tt.retryAfter, rec.Header().Get("Retry-After"))
			assert.Equal(t, tt.scope, rec.Header().Get(FailureScopeHeader))

			var body map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			assert.Equal(t, tt.code, body["code"])
			assert.Equal(t, tt.message, body["message"])
			assert.Equal(t, tt.rawBody, rec.Body.String())
		})
	}
}

func TestBFFHandler_StreamingSanitizesInvalidUpstreamErrorBodies(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		contentType string
		encoding    string
		body        string
		wantCode    string
		secret      string
	}{
		{
			name:        "HTML error page from proxy",
			status:      http.StatusBadGateway,
			contentType: "text/html; charset=utf-8",
			body:        `<html><body>502 internal host detail</body></html>`,
			wantCode:    "unavailable",
			secret:      "internal host detail",
		},
		{
			name:        "JSON with uppercase non-Connect code",
			status:      http.StatusInternalServerError,
			contentType: "application/json",
			body:        `{"code":"INTERNAL_ERROR","message":"secret db stack"}`,
			wantCode:    "internal",
			secret:      "secret db stack",
		},
		{
			name:        "invalid JSON payload",
			status:      http.StatusServiceUnavailable,
			contentType: "application/json",
			body:        `{not valid json internal detail`,
			wantCode:    "unavailable",
			secret:      "internal detail",
		},
		{
			name:        "compressed non-JSON bytes clear encoding header",
			status:      http.StatusServiceUnavailable,
			contentType: "application/json",
			encoding:    "gzip",
			body:        "\x1f\x8b\x08\x00internal",
			wantCode:    "unavailable",
			secret:      "internal",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tt.contentType)
				if tt.encoding != "" {
					w.Header().Set("Connect-Content-Encoding", tt.encoding)
				}
				w.Header().Set("Retry-After", "7")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer backend.Close()

			handler := createTestBFFHandlerWithBackend(t, backend.URL, testPublicKey, BFFConfig{
				EnableErrorNormalization: true,
			})
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/StreamTranslate", bytes.NewReader([]byte(`{}`)))
			req.Header.Set("Content-Type", "application/connect+json")
			req.Header.Set("Connect-Protocol-Version", "1")
			req.Header.Set("X-Alt-Backend-Token", createTestToken(t, testPrivateKey))
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			require.Equal(t, tt.status, rec.Code)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			assert.Empty(t, rec.Header().Get("Connect-Content-Encoding"))
			assert.Equal(t, "7", rec.Header().Get("Retry-After"))
			assert.NotContains(t, rec.Body.String(), tt.secret)

			var parsed map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &parsed))
			assert.Equal(t, tt.wantCode, parsed["code"])
			assert.NotEmpty(t, parsed["message"])
		})
	}
}

func TestBFFHandler_StreamingBoundsUpstreamErrorBodyRead(t *testing.T) {
	t.Run("oversized upstream error body becomes synthesized Connect error", func(t *testing.T) {
		const limit = 64 << 10
		oversized := `{"code":"internal","message":"` + strings.Repeat("a", limit+1024) + `"}`
		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(oversized))
		}))
		defer backend.Close()

		handler := createTestBFFHandlerWithBackend(t, backend.URL, testPublicKey, BFFConfig{
			EnableErrorNormalization: true,
		})
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.augur.v2.AugurService/StreamChat", bytes.NewReader([]byte(`{}`)))
		req.Header.Set("Content-Type", "application/connect+json")
		req.Header.Set("Connect-Protocol-Version", "1")
		req.Header.Set("X-Alt-Backend-Token", createTestToken(t, testPrivateKey))
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		require.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		assert.Less(t, rec.Body.Len(), limit)

		var parsed map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &parsed))
		assert.Equal(t, "internal", parsed["code"])
		assert.NotContains(t, parsed["message"], "aaaa")
	})

	t.Run("huge response body stops reading at bound", func(t *testing.T) {
		const bodySize = 512 << 10
		reader := &countingReader{remaining: bodySize}
		transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Header:     http.Header{"Content-Type": []string{"text/plain"}},
				Body:       io.NopCloser(reader),
			}, nil
		})
		backendClient := client.NewBackendClientWithTransport("http://127.0.0.1:9999", 5*time.Second, 5*time.Second, transport)
		handler := NewBFFHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, BFFConfig{
			EnableErrorNormalization: true,
		})

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.augur.v2.AugurService/StreamChat", bytes.NewReader([]byte(`{}`)))
		req.Header.Set("Content-Type", "application/connect+json")
		req.Header.Set("Connect-Protocol-Version", "1")
		req.Header.Set("X-Alt-Backend-Token", createTestToken(t, testPrivateKey))
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		require.Equal(t, http.StatusBadGateway, rec.Code)
		assert.LessOrEqual(t, reader.readBytes.Load(), int64((64<<10)+1))

		var parsed map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &parsed))
		assert.Equal(t, "unavailable", parsed["code"])
	})

	t.Run("error body read failure returns safe synthesized Connect error", func(t *testing.T) {
		transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(failingReader{err: errors.New("secret connection reset")}),
			}, nil
		})
		backendClient := client.NewBackendClientWithTransport("http://127.0.0.1:9999", 5*time.Second, 5*time.Second, transport)
		handler := NewBFFHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, BFFConfig{
			EnableErrorNormalization: true,
		})

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.augur.v2.AugurService/StreamChat", bytes.NewReader([]byte(`{}`)))
		req.Header.Set("Content-Type", "application/connect+json")
		req.Header.Set("Connect-Protocol-Version", "1")
		req.Header.Set("X-Alt-Backend-Token", createTestToken(t, testPrivateKey))
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.NotContains(t, rec.Body.String(), "secret connection reset")

		var parsed map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &parsed))
		assert.Equal(t, "unavailable", parsed["code"])
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestBFFHandler_FacadeAuthoredErrorsReturnConnectCodesForConnectCallers(t *testing.T) {
	deadBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := deadBackend.URL
	deadBackend.Close()

	token := createTestToken(t, testPrivateKey)

	tests := []struct {
		name       string
		enableNorm bool
		buildReq   func() *http.Request
		wantStatus int
		wantCode   string
	}{
		{
			name:       "unary 401 with normalization enabled",
			enableNorm: true,
			buildReq: func() *http.Request {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/GetFeedStats", bytes.NewReader([]byte(`{}`)))
				req.Header.Set("Connect-Protocol-Version", "1")
				req.Header.Set("Content-Type", "application/json")
				return req
			},
			wantStatus: http.StatusUnauthorized,
			wantCode:   "unauthenticated",
		},
		{
			name:       "streaming 401 with normalization disabled",
			enableNorm: false,
			buildReq: func() *http.Request {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.augur.v2.AugurService/StreamChat", bytes.NewReader([]byte(`{}`)))
				req.Header.Set("Content-Type", "application/connect+json")
				return req
			},
			wantStatus: http.StatusUnauthorized,
			wantCode:   "unauthenticated",
		},
		{
			name:       "unary 413 known Content-Length",
			enableNorm: true,
			buildReq: func() *http.Request {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/GetFeedStats", bytes.NewReader(make([]byte, maxRequestBodyBytes+1)))
				req.Header.Set("Connect-Protocol-Version", "1")
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-Alt-Backend-Token", token)
				return req
			},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantCode:   "resource_exhausted",
		},
		{
			name:       "unary 413 unknown Content-Length",
			enableNorm: true,
			buildReq: func() *http.Request {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/GetFeedStats", nil)
				req.Body = io.NopCloser(bytes.NewReader(make([]byte, maxRequestBodyBytes+1)))
				req.ContentLength = -1
				req.Header.Set("Connect-Protocol-Version", "1")
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-Alt-Backend-Token", token)
				return req
			},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantCode:   "resource_exhausted",
		},
		{
			name:       "unary 400 body read failure",
			enableNorm: true,
			buildReq: func() *http.Request {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/GetFeedStats", nil)
				req.Body = io.NopCloser(failingReader{err: errors.New("read failed")})
				req.ContentLength = -1
				req.Header.Set("Connect-Protocol-Version", "1")
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-Alt-Backend-Token", token)
				return req
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_argument",
		},
		{
			name:       "unary 502 backend unreachable",
			enableNorm: true,
			buildReq: func() *http.Request {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/GetFeedStats", bytes.NewReader([]byte(`{}`)))
				req.Header.Set("Connect-Protocol-Version", "1")
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-Alt-Backend-Token", token)
				return req
			},
			wantStatus: http.StatusBadGateway,
			wantCode:   "unavailable",
		},
		{
			name:       "streaming 502 backend unreachable",
			enableNorm: true,
			buildReq: func() *http.Request {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.augur.v2.AugurService/StreamChat", bytes.NewReader([]byte(`{}`)))
				req.Header.Set("Content-Type", "application/connect+json")
				req.Header.Set("X-Alt-Backend-Token", token)
				return req
			},
			wantStatus: http.StatusBadGateway,
			wantCode:   "unavailable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := createTestBFFHandlerWithBackend(t, deadURL, testPublicKey, BFFConfig{
				EnableErrorNormalization: tt.enableNorm,
			})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, tt.buildReq())

			require.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))

			var parsed map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &parsed))
			assert.Equal(t, tt.wantCode, parsed["code"])
			assert.NotEmpty(t, parsed["message"])
		})
	}
}

func TestBFFHandler_NonConnectBackendErrorKeepsNormalizedShape(t *testing.T) {
	deadBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := deadBackend.URL
	deadBackend.Close()

	handler := createTestBFFHandlerWithBackend(t, deadURL, testPublicKey, BFFConfig{
		EnableErrorNormalization: true,
	})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/GetFeedStats", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("X-Alt-Backend-Token", createTestToken(t, testPrivateKey))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusBadGateway, rec.Code)
	var normalized NormalizedError
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &normalized))
	assert.Equal(t, CodeNetworkError, normalized.Code)
	assert.True(t, normalized.IsRetryable)
}

func TestProxyHandler_FacadeAuthoredErrorsReturnConnectCodesForConnectCallers(t *testing.T) {
	deadBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := deadBackend.URL
	deadBackend.Close()

	backendClient := client.NewBackendClientWithTransport(deadURL, 5*time.Second, 5*time.Second, http.DefaultTransport)
	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 5*time.Second, 5*time.Second)
	token := createValidToken(t, testPrivateKey)

	tests := []struct {
		name       string
		buildReq   func() *http.Request
		wantStatus int
		wantCode   string
	}{
		{
			name: "401 unauthorized",
			buildReq: func() *http.Request {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.tts.v1.TTSService/SynthesizeStream", bytes.NewReader([]byte(`{}`)))
				req.Header.Set("Content-Type", "application/connect+json")
				return req
			},
			wantStatus: http.StatusUnauthorized,
			wantCode:   "unauthenticated",
		},
		{
			name: "413 request too large",
			buildReq: func() *http.Request {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.feeds.v2.FeedService/GetFeedStats", bytes.NewReader(make([]byte, maxRequestBodyBytes+1)))
				req.Header.Set("Connect-Protocol-Version", "1")
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-Alt-Backend-Token", token)
				return req
			},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantCode:   "resource_exhausted",
		},
		{
			name: "502 backend unreachable",
			buildReq: func() *http.Request {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/alt.tts.v1.TTSService/SynthesizeStream", bytes.NewReader([]byte(`{}`)))
				req.Header.Set("Content-Type", "application/connect+json")
				req.Header.Set("X-Alt-Backend-Token", token)
				return req
			},
			wantStatus: http.StatusBadGateway,
			wantCode:   "unavailable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, tt.buildReq())

			require.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))

			var parsed map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &parsed))
			assert.Equal(t, tt.wantCode, parsed["code"])
			assert.NotEmpty(t, parsed["message"])
		})
	}
}
