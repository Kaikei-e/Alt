// Package client provides HTTP clients for communicating with backend services.
package client

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"alt-butterfly-facade/internal/middleware"
)

// BackendClient is an HTTP client for forwarding requests to alt-backend.
type BackendClient struct {
	baseURL          string
	httpClient       *http.Client
	streamingClient  *http.Client
	requestTimeout   time.Duration
	streamingTimeout time.Duration
}

// NewBackendClient creates a new backend client with HTTP/2 support for h2c.
func NewBackendClient(baseURL string, requestTimeout, streamingTimeout time.Duration) *BackendClient {
	return NewBackendClientWithTransport(baseURL, requestTimeout, streamingTimeout, nil)
}

// NewBackendClientWithTransport creates a new backend client with a custom transport.
// If transport is nil, uses HTTP/2 cleartext (h2c) transport for Connect-RPC.
func NewBackendClientWithTransport(baseURL string, requestTimeout, streamingTimeout time.Duration, transport http.RoundTripper) *BackendClient {
	if transport == nil {
		// HTTP/2 transport for Connect-RPC (h2c - HTTP/2 cleartext)
		var protocols http.Protocols
		protocols.SetUnencryptedHTTP2(true)
		transport = &http.Transport{
			Protocols: &protocols,
		}
	}

	return &BackendClient{
		baseURL: baseURL,
		httpClient: &http.Client{
			Transport: transport,
			// Timeout is intentionally not set (0 = no timeout).
			// Timeouts are controlled per-request via context deadline,
			// derived from Connect-Timeout-Ms header by the handler layer.
		},
		streamingClient: &http.Client{
			Transport: transport,
			// Timeout is intentionally not set (0 = no timeout).
			// http.Client.Timeout includes reading the entire response body,
			// which kills server-streaming responses after the deadline.
			// Lifetime is controlled per-request via context deadline,
			// derived from applyConnectTimeout in the handler layer.
		},
		requestTimeout:   requestTimeout,
		streamingTimeout: streamingTimeout,
	}
}

// DefaultTimeout returns the configured default request timeout.
// Handlers use this as the fallback when Connect-Timeout-Ms header is absent.
func (c *BackendClient) DefaultTimeout() time.Duration {
	return c.requestTimeout
}

// StreamingTimeout returns the configured streaming request timeout.
func (c *BackendClient) StreamingTimeout() time.Duration {
	return c.streamingTimeout
}

// ForwardRequest forwards an HTTP request to the backend with the given token.
func (c *BackendClient) ForwardRequest(req *http.Request, token string) (*http.Response, error) {
	// Build backend URL
	backendURL := c.BuildBackendURL(req.URL.Path)

	// Create new request to backend
	// #nosec G704 -- c.baseURL is fixed from server config; req.URL.Path only sets the path on that host.
	backendReq, err := http.NewRequestWithContext(req.Context(), req.Method, backendURL, req.Body)
	if err != nil {
		return nil, err
	}

	// Copy relevant headers
	copyHeaders(req.Header, backendReq.Header)

	// Set authentication token
	backendReq.Header.Set(middleware.BackendTokenHeader, token)

	// #nosec G704 -- destination host is fixed to c.baseURL from server config.
	return c.httpClient.Do(backendReq)
}

// ForwardStreamingRequest forwards a streaming request to the backend.
func (c *BackendClient) ForwardStreamingRequest(req *http.Request, token string) (*http.Response, error) {
	backendURL := c.BuildBackendURL(req.URL.Path)

	// #nosec G704 -- c.baseURL is fixed from server config; req.URL.Path only sets the path on that host.
	backendReq, err := http.NewRequestWithContext(req.Context(), req.Method, backendURL, req.Body)
	if err != nil {
		return nil, err
	}

	copyHeaders(req.Header, backendReq.Header)
	backendReq.Header.Set(middleware.BackendTokenHeader, token)

	// #nosec G704 -- destination host is fixed to c.baseURL from server config.
	return c.streamingClient.Do(backendReq)
}

// ForwardServiceRequest forwards a Connect-RPC request to the backend using
// service-token authentication (Authorization: Bearer <serviceToken>)
// instead of a user backend token.
func (c *BackendClient) ForwardServiceRequest(req *http.Request, serviceToken string) (*http.Response, error) {
	backendURL := c.BuildBackendURL(req.URL.Path)

	// #nosec G704 -- c.baseURL is fixed from server config; req.URL.Path only sets the path on that host.
	backendReq, err := http.NewRequestWithContext(req.Context(), req.Method, backendURL, req.Body)
	if err != nil {
		return nil, err
	}

	copyHeaders(req.Header, backendReq.Header)
	backendReq.Header.Del(middleware.BackendTokenHeader)
	if serviceToken != "" {
		backendReq.Header.Set("Authorization", "Bearer "+serviceToken)
	}

	// #nosec G704 -- destination host is fixed to c.baseURL from server config.
	return c.httpClient.Do(backendReq)
}

// ForwardRESTRequest forwards a REST API request to the backend.
// Unlike ForwardRequest (which copies only Connect-RPC headers),
// this copies all relevant HTTP headers for REST compatibility.
func (c *BackendClient) ForwardRESTRequest(req *http.Request, token string) (*http.Response, error) {
	backendURL := c.BuildBackendURL(req.URL.Path)
	if req.URL.RawQuery != "" {
		backendURL += "?" + req.URL.RawQuery
	}

	// #nosec G704 -- c.baseURL is fixed from server config; only path and query on that host come from req.
	backendReq, err := http.NewRequestWithContext(req.Context(), req.Method, backendURL, req.Body)
	if err != nil {
		return nil, err
	}

	// Copy all request headers except hop-by-hop and spoofable headers
	copyRESTHeaders(req.Header, backendReq.Header)

	// Append the immediate peer IP so right-to-left TRUSTED_PROXY_CIDRS walking
	// upstream preserves real client chains without letting untrusted peers spoof.
	if peerIP := extractRemoteIP(req.RemoteAddr); peerIP != "" {
		incoming := req.Header.Values("X-Forwarded-For")
		chain := make([]string, 0, len(incoming)+1)
		for _, v := range incoming {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				chain = append(chain, trimmed)
			}
		}
		chain = append(chain, peerIP)
		backendReq.Header.Set("X-Forwarded-For", strings.Join(chain, ", "))
	}

	// Set authentication token
	backendReq.Header.Set(middleware.BackendTokenHeader, token)

	// Preserve Content-Length for proper body forwarding
	backendReq.ContentLength = req.ContentLength

	// #nosec G704 -- destination host is fixed to c.baseURL from server config.
	return c.httpClient.Do(backendReq)
}

// copyRESTHeaders copies all headers except hop-by-hop and caller-spoofable auth/identity headers.
func copyRESTHeaders(src, dst http.Header) {
	hopByHop := map[string]bool{
		"Connection":          true,
		"Keep-Alive":          true,
		"Proxy-Authenticate":  true,
		"Proxy-Authorization": true,
		"Te":                  true,
		"Trailer":             true,
		"Transfer-Encoding":   true,
		"Upgrade":             true,
		"Host":                true,
		"Cookie":              true,
		"Authorization":       true,
		"X-Forwarded-For":     true,
		"X-Real-Ip":           true,
		"Forwarded":           true,
	}

	for key, values := range src {
		if hopByHop[http.CanonicalHeaderKey(key)] {
			continue
		}
		if strings.HasPrefix(strings.ToLower(key), "x-alt-") {
			continue
		}
		for _, v := range values {
			dst.Add(key, v)
		}
	}
}

func extractRemoteIP(remoteAddr string) string {
	raw := strings.TrimSpace(remoteAddr)
	if raw == "" {
		return ""
	}
	host, _, err := net.SplitHostPort(raw)
	if err != nil {
		host = raw
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return ""
	}
	return addr.Unmap().String()
}

// BuildBackendURL constructs the full backend URL from a path.
func (c *BackendClient) BuildBackendURL(path string) string {
	if strings.HasPrefix(path, "/") {
		return c.baseURL + path
	}
	return c.baseURL + "/" + path
}

// copyHeaders copies relevant headers from source to destination.
func copyHeaders(src, dst http.Header) {
	// Headers to copy for Connect-RPC
	// Note: Accept-Encoding is intentionally excluded.
	// Go's http2.Transport does not auto-decompress when Accept-Encoding is set manually,
	// which causes gzip-compressed responses to be forwarded without decompression.
	// See: https://github.com/golang/go/issues/13298
	headersToForward := []string{
		"Content-Type",
		"Accept",
		"Connect-Protocol-Version",
		"Connect-Timeout-Ms",
		"Grpc-Timeout",
	}

	for _, h := range headersToForward {
		if v := src.Get(h); v != "" {
			dst.Set(h, v)
		}
	}
}
