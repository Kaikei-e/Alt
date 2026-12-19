// Package handler provides HTTP handlers for the BFF service.
package handler

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"html"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"alt-butterfly-facade/internal/middleware"
)

// MaxQueriesPerRequest is the maximum number of queries allowed in a single aggregation request.
const MaxQueriesPerRequest = 10

// MaxAggregateRequestBodyBytes bounds /v1/aggregate request bodies (4 KiB covers
// MaxQueriesPerRequest identifiers with wide headroom).
const MaxAggregateRequestBodyBytes = 4096

// AggregationRequest represents a request to aggregate multiple queries.
type AggregationRequest struct {
	Queries []string `json:"queries"`
}

// Validate validates the aggregation request.
func (r *AggregationRequest) Validate() error {
	if len(r.Queries) == 0 {
		return errors.New("queries cannot be empty")
	}
	if len(r.Queries) > MaxQueriesPerRequest {
		return errors.New("too many queries")
	}
	return nil
}

// AggregatedResult represents the result of a single query in an aggregation.
type AggregatedResult struct {
	Data       json.RawMessage `json:"data,omitempty"`
	Error      string          `json:"error,omitempty"`
	StatusCode int             `json:"status_code"`
}

// AggregationResponse represents the response from an aggregation request.
type AggregationResponse struct {
	Results map[string]*AggregatedResult `json:"results"`
}

// QueryFetcher is a function that fetches data for a query.
type QueryFetcher func(path string, token string, body []byte) (*AggregatedResult, error)

// emptyRequestBody is the request body sent for each aggregated query. Every
// query in queryEndpointMapping is a no-argument Connect-RPC unary call, so
// each gets its own empty request rather than the client's raw
// AggregationRequest envelope (which is not the payload any backend RPC
// expects).
var emptyRequestBody = []byte("{}")

// queryEndpointMapping maps query names to backend endpoints.
var queryEndpointMapping = map[string]string{
	"feed_stats":          "/alt.feeds.v2.FeedService/GetFeedStats",
	"unread_count":        "/alt.feeds.v2.FeedService/GetUnreadCount",
	"detailed_feed_stats": "/alt.feeds.v2.FeedService/GetDetailedFeedStats",
	"trends":              "/alt.feeds.v2.FeedService/GetTrends",
}

// QueryToEndpoint converts a query name to a backend endpoint.
func QueryToEndpoint(query string) (string, bool) {
	endpoint, ok := queryEndpointMapping[query]
	return endpoint, ok
}

// AggregationHandler handles aggregation requests.
type AggregationHandler struct {
	fetcher         QueryFetcher
	authInterceptor *middleware.AuthInterceptor
	logger          *slog.Logger
}

// NewAggregationHandler creates a new aggregation handler.
func NewAggregationHandler(fetcher QueryFetcher, key ed25519.PublicKey, issuer, audience string, logger *slog.Logger) *AggregationHandler {
	return &AggregationHandler{
		fetcher:         fetcher,
		authInterceptor: middleware.NewAuthInterceptor(logger, key, issuer, audience),
		logger:          logger,
	}
}

// ServeHTTP handles aggregation requests.
func (h *AggregationHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Only accept POST requests
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Extract and validate token before doing any work: other proxies in
	// this service reject unauthenticated requests before touching the
	// backend, and aggregation must not be the one path that lets an
	// invalid/expired token through.
	token := r.Header.Get(middleware.BackendTokenHeader)
	if _, err := h.authInterceptor.ValidateToken(token); err != nil {
		if h.logger != nil {
			h.logger.Error("aggregation auth failed", "error", err)
		}
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// Read and parse request body
	r.Body = http.MaxBytesReader(w, r.Body, MaxAggregateRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			http.Error(w, "Request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "Failed to read request body", http.StatusBadRequest)
		return
	}

	var req AggregationRequest
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	if err := req.Validate(); err != nil {
		http.Error(w, html.EscapeString(err.Error()), http.StatusBadRequest)
		return
	}

	// Fetch all queries in parallel
	results := h.fetchAll(req.Queries, token, emptyRequestBody)

	// Build response
	resp := AggregationResponse{
		Results: results,
	}

	// Encode into a buffer first so an encoding failure becomes a 5xx instead of a 200 with no body.
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(resp); err != nil {
		if h.logger != nil {
			h.logger.Error("aggregation response encode failed", "error", err)
		}
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// fetchAll fetches all queries in parallel.
func (h *AggregationHandler) fetchAll(queries []string, token string, body []byte) map[string]*AggregatedResult {
	results := make(map[string]*AggregatedResult)
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, query := range queries {
		wg.Add(1)
		go func(q string) {
			defer wg.Done()

			result := h.fetchSingle(q, token, body)

			mu.Lock()
			results[q] = result
			mu.Unlock()
		}(query)
	}

	wg.Wait()
	return results
}

// fetchSingle fetches a single query.
func (h *AggregationHandler) fetchSingle(query string, token string, body []byte) *AggregatedResult {
	endpoint, ok := QueryToEndpoint(query)
	if !ok {
		return &AggregatedResult{
			Error:      "unknown query: " + query,
			StatusCode: http.StatusBadRequest,
		}
	}

	if h.fetcher == nil {
		return &AggregatedResult{
			Error:      "fetcher not configured",
			StatusCode: http.StatusInternalServerError,
		}
	}

	result, err := h.fetcher(endpoint, token, body)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("fetch failed", "query", query, "error", err)
		}
		return &AggregatedResult{
			Error:      err.Error(),
			StatusCode: http.StatusBadGateway,
		}
	}

	if result == nil {
		return &AggregatedResult{
			Error:      "no result from fetcher",
			StatusCode: http.StatusInternalServerError,
		}
	}

	if len(result.Data) > 0 && !json.Valid(result.Data) {
		errMsg := result.Error
		if errMsg == "" {
			errMsg = strings.TrimSpace(string(result.Data))
		}
		if errMsg == "" {
			errMsg = http.StatusText(result.StatusCode)
		}
		if errMsg == "" {
			errMsg = "invalid JSON response from backend"
		}
		statusCode := result.StatusCode
		if statusCode < http.StatusBadRequest {
			statusCode = http.StatusBadGateway
		}
		return &AggregatedResult{
			Error:      errMsg,
			StatusCode: statusCode,
		}
	}

	return result
}
