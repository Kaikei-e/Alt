package handler

import (
	"context"
	"crypto/ed25519"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"alt-butterfly-facade/internal/client"
	"alt-butterfly-facade/internal/middleware"
)

// RESTProxyHandler proxies REST API requests to the backend.
// It validates JWT tokens and forwards requests transparently.
// No BFF features (cache, circuit breaker, dedup) are applied.
type RESTProxyHandler struct {
	backendClient   *client.BackendClient
	authInterceptor *middleware.AuthInterceptor
	logger          *slog.Logger
	requestTimeout  time.Duration
}

// NewRESTProxyHandler creates a new REST proxy handler.
func NewRESTProxyHandler(
	backendClient *client.BackendClient,
	key ed25519.PublicKey,
	issuer, audience string,
	logger *slog.Logger,
	requestTimeout time.Duration,
) *RESTProxyHandler {
	return &RESTProxyHandler{
		backendClient:   backendClient,
		authInterceptor: middleware.NewAuthInterceptor(logger, key, issuer, audience),
		logger:          logger,
		requestTimeout:  requestTimeout,
	}
}

// ServeHTTP implements http.Handler.
func (h *RESTProxyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Bound the upstream call, like AdminProxyHandler does. The backend client
	// runs with http.Client.Timeout unset on purpose, so this deadline is the
	// only thing that frees the handler goroutine when alt-backend accepts the
	// request and never answers — the server's WriteTimeout only hangs up on
	// the caller's connection.
	ctx, cancel := context.WithTimeout(r.Context(), h.requestTimeout)
	defer cancel()
	r = r.WithContext(ctx)

	// Extract and validate JWT token
	token := r.Header.Get(middleware.BackendTokenHeader)
	userCtx, err := h.authInterceptor.ValidateToken(token)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("REST proxy auth failed", "error", err, "path", r.URL.Path)
		}
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	if (strings.HasPrefix(r.URL.Path, "/v1/dashboard/") || strings.HasPrefix(r.URL.Path, "/v1/admin/")) && userCtx.Role != "admin" {
		if h.logger != nil {
			h.logger.Warn("REST proxy admin authorization denied", "path", r.URL.Path, "user_id", userCtx.UserID)
		}
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	// Forward request to backend
	resp, err := h.backendClient.ForwardRESTRequest(r, token)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("REST proxy backend request failed", "error", err, "path", r.URL.Path)
		}
		status := backendErrorStatus(err)
		http.Error(w, http.StatusText(status), status)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	// Copy all response headers except hop-by-hop ones (mirrors
	// copyRESTHeaders in client.BackendClient, which excludes the same set
	// on the request side).
	copyRESTResponseHeaders(resp.Header, w.Header())

	// Write status code
	w.WriteHeader(resp.StatusCode)

	if ct := w.Header().Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}

	// Stream response body
	if _, err := io.Copy(w, resp.Body); err != nil {
		if h.logger != nil {
			h.logger.Error("REST proxy response copy failed", "error", err, "path", r.URL.Path)
		}
	}
}

// restHopByHopHeaders are excluded when relaying the backend response,
// matching client.copyRESTHeaders' request-side exclusion set.
var restHopByHopHeaders = map[string]bool{
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Te":                  true,
	"Trailer":             true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
}

// copyRESTResponseHeaders copies all headers except hop-by-hop headers.
func copyRESTResponseHeaders(src, dst http.Header) {
	for key, values := range src {
		if restHopByHopHeaders[http.CanonicalHeaderKey(key)] {
			continue
		}
		for _, v := range values {
			dst.Add(key, v)
		}
	}
}
