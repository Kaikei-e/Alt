package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestClient creates a client with HTTP/1.1 transport for testing
func newTestClient(baseURL string) *BackendClient {
	return NewBackendClientWithTransport(baseURL, 30*time.Second, 5*time.Minute, http.DefaultTransport)
}

func TestNewBackendClient(t *testing.T) {
	client := NewBackendClient("http://localhost:9101", 30*time.Second, 5*time.Minute)

	assert.NotNil(t, client)
	assert.Equal(t, "http://localhost:9101", client.baseURL)
}

func TestBackendClient_HttpClientTimeout_IsZero(t *testing.T) {
	// httpClient.Timeout must be 0 (disabled) so that Connect-Timeout-Ms
	// header-based context deadlines are the sole timeout mechanism.
	client := NewBackendClientWithTransport("http://localhost:9101", 30*time.Second, 5*time.Minute, http.DefaultTransport)

	assert.Equal(t, time.Duration(0), client.httpClient.Timeout,
		"httpClient.Timeout should be 0; timeout is controlled via context deadline from Connect-Timeout-Ms")
}

func TestBackendClient_StreamingClientTimeout_IsZero(t *testing.T) {
	// streamingClient.Timeout must be 0 (disabled) so that server-streaming
	// responses are not killed by a hard http.Client deadline.
	// Lifetime is controlled via context deadline from applyConnectTimeout.
	client := NewBackendClientWithTransport("http://localhost:9101", 30*time.Second, 40*time.Minute, http.DefaultTransport)

	assert.Equal(t, time.Duration(0), client.streamingClient.Timeout,
		"streamingClient.Timeout should be 0; server-streaming lifetime is controlled via context deadline")
}

func TestBackendClient_DefaultTimeout(t *testing.T) {
	client := NewBackendClientWithTransport("http://localhost:9101", 30*time.Second, 5*time.Minute, http.DefaultTransport)

	assert.Equal(t, 30*time.Second, client.DefaultTimeout())
}

func TestBackendClient_ForwardRequest_Success(t *testing.T) {
	// Create a mock backend server
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify headers are forwarded
		assert.Equal(t, "test-token", r.Header.Get("X-Alt-Backend-Token"))
		assert.Equal(t, "application/proto", r.Header.Get("Content-Type"))

		// Read body
		body, _ := io.ReadAll(r.Body)
		assert.Equal(t, "request-body", string(body))

		// Send response
		w.Header().Set("Content-Type", "application/proto")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("response-body"))
	}))
	defer backend.Close()

	client := newTestClient(backend.URL)

	// Create request
	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		backend.URL+"/alt.feeds.v2.FeedService/GetFeedStats",
		strings.NewReader("request-body"),
	)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/proto")

	// Forward request
	resp, err := client.ForwardRequest(req, "test-token")

	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	body, _ := io.ReadAll(resp.Body)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, "response-body", string(body))
}

func TestBackendClient_ForwardRequest_BackendError(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("internal error"))
	}))
	defer backend.Close()

	client := newTestClient(backend.URL)

	req, _ := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		backend.URL+"/test",
		nil,
	)

	resp, err := client.ForwardRequest(req, "token")

	require.NoError(t, err) // No error, just status code
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
}

func TestBackendClient_ForwardRequest_Timeout(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	// httpClient.Timeout is 0 (disabled), so timeout is controlled via context
	client := NewBackendClientWithTransport(backend.URL, 10*time.Millisecond, 10*time.Millisecond, http.DefaultTransport)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, backend.URL+"/test", nil)

	resp, err := client.ForwardRequest(req, "token")
	if resp != nil {
		defer func() { _ = resp.Body.Close() }()
	}

	assert.Error(t, err)
}

// TestBackendClient_ForwardServiceRequest_SetsAuthorizationBearer pins the
// ForwardServiceRequest used to be a no-op stub
// (auth was mTLS-transport-only); it now carries the operator token to
// alt-backend's :9102 listener as "Authorization: Bearer <token>" so the
// listener's bearer-auth interceptor accepts the call.
func TestBackendClient_ForwardServiceRequest_SetsAuthorizationBearer(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer the-operator-token", r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	client := newTestClient(backend.URL)
	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		backend.URL+"/alt.knowledge_home.v1.KnowledgeHomeAdminService/GetOverview",
		strings.NewReader("{}"),
	)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.ForwardServiceRequest(req, "the-operator-token")

	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

// TestBackendClient_ForwardServiceRequest_EmptyToken_NoAuthorizationHeader
// covers the OPERATOR_AUTH=disabled / operator auth not configured path:
// an empty serviceToken must not send a bogus "Bearer " header that would
// only confuse a provider expecting either a real token or none at all.
func TestBackendClient_ForwardServiceRequest_EmptyToken_NoAuthorizationHeader(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	client := newTestClient(backend.URL)
	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		backend.URL+"/alt.knowledge_home.v1.KnowledgeHomeAdminService/GetOverview",
		strings.NewReader("{}"),
	)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.ForwardServiceRequest(req, "")

	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

// TestBackendClient_ForwardServiceRequest_StripsCallerBackendToken proves the
// caller's own X-Alt-Backend-Token (a user session token) never reaches
// alt-backend's admin surface alongside the operator token — the admin RPC
// caller is the BFF/altctl operator identity, not the end user whose JWT
// happened to authorize the proxy hop at the BFF boundary.
func TestBackendClient_ForwardServiceRequest_StripsCallerBackendToken(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("X-Alt-Backend-Token"))
		assert.Equal(t, "Bearer the-operator-token", r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	client := newTestClient(backend.URL)
	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		backend.URL+"/alt.knowledge_home.v1.KnowledgeHomeAdminService/GetOverview",
		strings.NewReader("{}"),
	)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Alt-Backend-Token", "user-session-jwt")

	resp, err := client.ForwardServiceRequest(req, "the-operator-token")

	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestBackendClient_BuildBackendURL(t *testing.T) {
	client := newTestClient("http://localhost:9101")

	tests := []struct {
		path     string
		expected string
	}{
		{"/alt.feeds.v2.FeedService/GetFeedStats", "http://localhost:9101/alt.feeds.v2.FeedService/GetFeedStats"},
		{"alt.feeds.v2.FeedService/GetFeedStats", "http://localhost:9101/alt.feeds.v2.FeedService/GetFeedStats"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			result := client.BuildBackendURL(tt.path)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestBackendClient_ForwardStreamingRequest(t *testing.T) {
	// Create a mock streaming backend
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "test-token", r.Header.Get("X-Alt-Backend-Token"))

		w.Header().Set("Content-Type", "application/connect+proto")
		w.WriteHeader(http.StatusOK)

		flusher, ok := w.(http.Flusher)
		if !assert.True(t, ok) {
			return
		}

		// Send streaming chunks
		for i := 0; i < 3; i++ {
			_, _ = w.Write([]byte("chunk"))
			flusher.Flush()
		}
	}))
	defer backend.Close()

	client := newTestClient(backend.URL)

	req, _ := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		backend.URL+"/alt.feeds.v2.FeedService/StreamFeedStats",
		nil,
	)

	resp, err := client.ForwardStreamingRequest(req, "test-token")

	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	defer func() { _ = resp.Body.Close() }()

	// Verify the streamed chunks are actually forwarded intact, not just that
	// the initial response arrived — a regression that buffered/truncated the
	// stream would still pass a status-code-only check.
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, "chunkchunkchunk", string(body))
}

func TestCopyHeaders_ExcludesAcceptEncoding(t *testing.T) {
	// Accept-Encoding should NOT be forwarded to backend.
	// Go's http2.Transport does not auto-decompress when Accept-Encoding is set manually,
	// which causes gzip-compressed responses to be forwarded without decompression.
	src := http.Header{}
	src.Set("Content-Type", "application/proto")
	src.Set("Accept", "application/proto")
	src.Set("Accept-Encoding", "gzip, deflate, br") // Should be excluded
	src.Set("Connect-Protocol-Version", "1")

	dst := http.Header{}
	copyHeaders(src, dst)

	assert.Equal(t, "application/proto", dst.Get("Content-Type"))
	assert.Equal(t, "application/proto", dst.Get("Accept"))
	assert.Equal(t, "1", dst.Get("Connect-Protocol-Version"))
	assert.Empty(t, dst.Get("Accept-Encoding"), "Accept-Encoding should not be forwarded")
}

func TestCopyHeaders_ForwardsRequiredHeaders(t *testing.T) {
	src := http.Header{}
	src.Set("Content-Type", "application/connect+proto")
	src.Set("Accept", "application/connect+proto")
	src.Set("Connect-Protocol-Version", "1")
	src.Set("Connect-Timeout-Ms", "30000")
	src.Set("Grpc-Timeout", "30S")

	dst := http.Header{}
	copyHeaders(src, dst)

	assert.Equal(t, "application/connect+proto", dst.Get("Content-Type"))
	assert.Equal(t, "application/connect+proto", dst.Get("Accept"))
	assert.Equal(t, "1", dst.Get("Connect-Protocol-Version"))
	assert.Equal(t, "30000", dst.Get("Connect-Timeout-Ms"))
	assert.Equal(t, "30S", dst.Get("Grpc-Timeout"))
}

func TestCopyRESTHeaders_StripsCallerXAltAndAuthorizationHeaders(t *testing.T) {
	src := http.Header{}
	src.Set("Accept", "application/json")
	src.Set("Content-Type", "application/json")
	src.Set("X-Request-Id", "req-1")
	src.Set("Authorization", "Bearer spoofed-bearer")
	src.Set("X-Alt-User-Id", "spoofed-user")
	src.Set("X-Alt-Tenant-Id", "spoofed-tenant")
	src.Set("X-Alt-Shared-Secret", "spoofed-secret")
	src.Add("x-alt-role", "admin")
	src.Set("Cookie", "ory_kratos_session=secret")

	dst := http.Header{}
	copyRESTHeaders(src, dst)

	assert.Equal(t, "application/json", dst.Get("Accept"))
	assert.Equal(t, "application/json", dst.Get("Content-Type"))
	assert.Equal(t, "req-1", dst.Get("X-Request-Id"))
	assert.Empty(t, dst.Get("Authorization"))
	assert.Empty(t, dst.Get("X-Alt-User-Id"))
	assert.Empty(t, dst.Get("X-Alt-Tenant-Id"))
	assert.Empty(t, dst.Get("X-Alt-Shared-Secret"))
	assert.Empty(t, dst.Get("x-alt-role"))
	assert.Empty(t, dst.Get("Cookie"))
}

func TestBackendClient_ForwardRESTRequest_StripsSpoofedHeadersAndSetsVerifiedToken(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, []string{"verified-backend-token"}, r.Header.Values("X-Alt-Backend-Token"))
		assert.Empty(t, r.Header.Get("X-Alt-User-Id"))
		assert.Empty(t, r.Header.Get("X-Alt-Tenant-Id"))
		assert.Empty(t, r.Header.Get("X-Alt-Shared-Secret"))
		assert.Empty(t, r.Header.Get("Authorization"))
		assert.Equal(t, "application/json", r.Header.Get("Accept"))
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	client := newTestClient(backend.URL)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, backend.URL+"/v1/feeds", nil)
	require.NoError(t, err)
	req.Header.Set("Accept", "application/json")
	req.Header.Add("X-Alt-Backend-Token", "spoofed-token")
	req.Header.Set("X-Alt-User-Id", "attacker-user")
	req.Header.Set("X-Alt-Tenant-Id", "attacker-tenant")
	req.Header.Set("X-Alt-Shared-Secret", "attacker-secret")
	req.Header.Set("Authorization", "Bearer attacker-jwt")

	resp, err := client.ForwardRESTRequest(req, "verified-backend-token")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestCopyRESTHeaders_DropsSpoofableForwardedHeaders(t *testing.T) {
	src := http.Header{}
	src.Set("Accept", "application/json")
	src.Set("X-Forwarded-For", "203.0.113.99")
	src.Set("X-Real-IP", "203.0.113.88")
	src.Set("Forwarded", "for=203.0.113.77")

	dst := http.Header{}
	copyRESTHeaders(src, dst)

	assert.Equal(t, "application/json", dst.Get("Accept"))
	assert.Empty(t, dst.Get("X-Forwarded-For"))
	assert.Empty(t, dst.Get("X-Real-IP"))
	assert.Empty(t, dst.Get("Forwarded"))
}

func TestBackendClient_ForwardRESTRequest_AppendsRemoteAddrToXFF(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, []string{"203.0.113.99, 198.51.100.10"}, r.Header.Values("X-Forwarded-For"))
		assert.Empty(t, r.Header.Get("X-Real-IP"))
		assert.Empty(t, r.Header.Get("Forwarded"))
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	client := newTestClient(backend.URL)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, backend.URL+"/v1/feeds", nil)
	require.NoError(t, err)
	req.RemoteAddr = "198.51.100.10:54321"
	req.Header.Set("X-Forwarded-For", "203.0.113.99")
	req.Header.Set("X-Real-IP", "203.0.113.88")
	req.Header.Set("Forwarded", "for=203.0.113.77")

	resp, err := client.ForwardRESTRequest(req, "verified-backend-token")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}
