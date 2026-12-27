// Package handler provides HTTP handlers for the BFF service.
package handler

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"alt-butterfly-facade/internal/client"
	"alt-butterfly-facade/internal/middleware"
)

// maxConnectTimeout is the upper bound for unary Connect-Timeout-Ms to prevent abuse.
const maxConnectTimeout = 5 * time.Minute

// maxStreamingTimeout is the upper bound for server-streaming requests.
// Set higher than the backend's stale timer (30 min) so BFF never kills
// a stream that the backend would still serve.
const maxStreamingTimeout = 40 * time.Minute

// maxRequestBodyBytes caps unary request bodies (10 MiB) to prevent memory exhaustion.
const maxRequestBodyBytes = 10 << 20

// maxResponseBodyBytes caps unary response bodies (50 MiB) to prevent memory exhaustion.
const maxResponseBodyBytes = 50 << 20

// streamingProcedures lists Connect-RPC procedures that use server streaming
var streamingProcedures = map[string]bool{
	"/alt.feeds.v2.FeedService/StreamFeedStats":                              true,
	"/alt.feeds.v2.FeedService/StreamSummarize":                              true,
	"/alt.feeds.v2.FeedService/StreamTranslate":                              true,
	"/alt.augur.v2.AugurService/StreamChat":                                  true,
	"/alt.morning_letter.v2.MorningLetterService/StreamChat":                 true,
	"/alt.knowledge_home.v1.KnowledgeHomeService/StreamKnowledgeHomeUpdates": true,
	"/alt.acolyte.v1.AcolyteService/StreamRunProgress":                       true,
	"/alt.tts.v1.TTSService/SynthesizeStream":                                true,
	"/alt.articles.v2.ArticleService/StreamArticleTags":                      true,
	"/alt.recap.v2.JobStatusService/StreamJobProgress":                       true,
}

// ProxyHandler proxies Connect-RPC requests to the backend.
type ProxyHandler struct {
	backendClient    *client.BackendClient
	authInterceptor  *middleware.AuthInterceptor
	logger           *slog.Logger
	defaultTimeout   time.Duration
	streamingTimeout time.Duration
}

// NewProxyHandler creates a new proxy handler.
func NewProxyHandler(
	backendClient *client.BackendClient,
	key ed25519.PublicKey,
	issuer, audience string,
	logger *slog.Logger,
	defaultTimeout time.Duration,
	streamingTimeout time.Duration,
) *ProxyHandler {
	return &ProxyHandler{
		backendClient:    backendClient,
		authInterceptor:  middleware.NewAuthInterceptor(logger, key, issuer, audience),
		logger:           logger,
		defaultTimeout:   defaultTimeout,
		streamingTimeout: streamingTimeout,
	}
}

// applyConnectTimeout parses the Connect-Timeout-Ms header and sets a context
// deadline on the request. If the header is absent or invalid, defaultTimeout
// is used (or streamingTimeout for streaming procedures).
// Unary requests are capped at maxConnectTimeout (5 min).
// Streaming requests are capped at maxStreamingTimeout (40 min).
func (h *ProxyHandler) applyConnectTimeout(r *http.Request) (*http.Request, context.CancelFunc) {
	if isStreamingProcedure(r.URL.Path) {
		return resolveTimeout(r, h.streamingTimeout, maxStreamingTimeout)
	}
	return resolveTimeout(r, h.defaultTimeout, maxConnectTimeout)
}

// resolveTimeout computes a context deadline for a Connect-RPC request: base
// unless overridden by the Connect-Timeout-Ms header, capped at maxTimeout.
// Shared by ProxyHandler.applyConnectTimeout (unary and streaming
// procedures) and BFFHandler's applyConnectTimeout / applyStreamingConnectTimeout.
func resolveTimeout(r *http.Request, base, maxTimeout time.Duration) (*http.Request, context.CancelFunc) {
	timeout := base

	if ms := r.Header.Get("Connect-Timeout-Ms"); ms != "" {
		if parsed, err := strconv.ParseInt(ms, 10, 64); err == nil && parsed > 0 {
			timeout = time.Duration(parsed) * time.Millisecond
		}
	}

	if timeout > maxTimeout {
		timeout = maxTimeout
	}

	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	return r.WithContext(ctx), cancel
}

// ServeHTTP implements http.Handler.
func (h *ProxyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Apply Connect-Timeout-Ms based context deadline
	r, cancel := h.applyConnectTimeout(r)
	defer cancel()

	// Determine if this is a streaming request
	isStreaming := isStreamingProcedure(r.URL.Path)

	start := time.Now()
	if h.logger != nil {
		h.logger.InfoContext(r.Context(), "bff.proxy_request",
			"path", r.URL.Path,
			"method", r.Method,
			"streaming", isStreaming,
		)
	}

	// Extract and validate token
	token := r.Header.Get(middleware.BackendTokenHeader)
	_, err := h.authInterceptor.ValidateToken(token)
	if err != nil {
		h.logError("authentication failed", err)
		h.writeError(w, r, http.StatusUnauthorized, "Unauthorized")
		return
	}

	var resp *http.Response
	if isStreaming {
		resp, err = h.backendClient.ForwardStreamingRequest(r, token)
	} else {
		if r.Body != nil {
			if r.ContentLength > maxRequestBodyBytes {
				h.logError("request body too large", &http.MaxBytesError{Limit: maxRequestBodyBytes})
				h.writeError(w, r, http.StatusRequestEntityTooLarge, "Request Entity Too Large")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
		}
		resp, err = h.backendClient.ForwardRequest(r, token)
	}

	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			h.logError("request body too large", err)
			h.writeError(w, r, http.StatusRequestEntityTooLarge, "Request Entity Too Large")
			return
		}
		h.logError("backend request failed", err)
		if isConnectRequest(r) {
			if writeErr := writeConnectBackendError(w, err, ""); writeErr != nil {
				h.logError("failed to write connect error response", writeErr)
			}
			return
		}
		status := backendErrorStatus(err)
		http.Error(w, http.StatusText(status), status)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	// Copy response headers
	copyResponseHeaders(resp.Header, w.Header())

	// Write status code
	w.WriteHeader(resp.StatusCode)

	if ct := w.Header().Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}

	// Copy response body
	if isStreaming {
		h.streamResponse(w, resp)
	} else if _, copyErr := io.Copy(w, io.LimitReader(resp.Body, maxResponseBodyBytes)); copyErr != nil {
		h.logError("response body copy failed", copyErr)
	}

	if h.logger != nil {
		h.logger.InfoContext(r.Context(), "bff.proxy_response",
			"path", r.URL.Path,
			"status", resp.StatusCode,
			"streaming", isStreaming,
			"elapsed_ms", time.Since(start).Milliseconds(),
		)
	}
}

// streamResponse handles streaming response copying with flushing.
func (h *ProxyHandler) streamResponse(w http.ResponseWriter, resp *http.Response) {
	streamCopy(w, resp.Body, h.logger)
}

// streamCopy copies body to w in 4KB chunks, flushing after every write, so
// server-streaming responses reach the client incrementally instead of being
// buffered until the backend closes the connection. Shared by ProxyHandler
// and BFFHandler so both streaming code paths present true chunk delivery.
func streamCopy(w http.ResponseWriter, body io.Reader, logger *slog.Logger) {
	if ct := w.Header().Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	flusher, canFlush := w.(http.Flusher)

	buf := make([]byte, 4096)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				if logger != nil {
					logger.Error("stream response write failed", "error", writeErr)
				}
				return
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if err != nil {
			break
		}
	}
}

// isStreamingProcedure checks if a procedure uses server streaming.
func isStreamingProcedure(path string) bool {
	// Normalize path
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return streamingProcedures[path]
}

// copyResponseHeaders copies relevant headers from backend response.
func copyResponseHeaders(src, dst http.Header) {
	headersToForward := []string{
		"Content-Type",
		"Grpc-Status",
		"Grpc-Message",
		"Connect-Content-Encoding",
		"Connect-Accept-Encoding",
		"Trailer",
		"Retry-After",
		FailureScopeHeader,
	}

	for _, h := range headersToForward {
		if v := src.Get(h); v != "" {
			dst.Set(h, v)
		}
	}
}

func (h *ProxyHandler) writeError(w http.ResponseWriter, r *http.Request, statusCode int, message string) {
	if isConnectRequest(r) {
		if writeErr := writeConnectStatusError(w, statusCode, ""); writeErr != nil {
			h.logError("failed to write connect error response", writeErr)
		}
		return
	}
	http.Error(w, message, statusCode)
}

// logError logs an error with context.
func (h *ProxyHandler) logError(msg string, err error) {
	if h.logger != nil {
		h.logger.Error(msg, "error", err)
	}
}
