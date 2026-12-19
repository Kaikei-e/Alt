package handler

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewAggregationHandler(t *testing.T) {
	handler := NewAggregationHandler(nil, testPublicKey, "auth-hub", "alt-backend", nil)
	assert.NotNil(t, handler)
}

func TestAggregationRequest_Parse(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr bool
		queries []string
	}{
		{
			name:    "valid request",
			body:    `{"queries": ["feed_stats", "unread_count"]}`,
			wantErr: false,
			queries: []string{"feed_stats", "unread_count"},
		},
		{
			name:    "empty queries",
			body:    `{"queries": []}`,
			wantErr: true,
		},
		{
			name:    "invalid json",
			body:    `{invalid}`,
			wantErr: true,
		},
		{
			name:    "missing queries field",
			body:    `{}`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req AggregationRequest
			err := json.Unmarshal([]byte(tt.body), &req)
			if err != nil {
				if !tt.wantErr {
					t.Errorf("unexpected error: %v", err)
				}
				return
			}

			err = req.Validate()
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.queries, req.Queries)
			}
		})
	}
}

func TestAggregationHandler_ServeHTTP_Success(t *testing.T) {
	// Create mock backend
	mockBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/alt.feeds.v2.FeedService/GetFeedStats":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"total_feeds": 10}`))
		case "/alt.feeds.v2.FeedService/GetUnreadCount":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"unread_count": 5}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockBackend.Close()

	handler := NewAggregationHandler(
		func(path string, token string, body []byte) (*AggregatedResult, error) {
			// Mock fetcher
			switch path {
			case "/alt.feeds.v2.FeedService/GetFeedStats":
				return &AggregatedResult{
					Data:       json.RawMessage(`{"total_feeds": 10}`),
					StatusCode: http.StatusOK,
				}, nil
			case "/alt.feeds.v2.FeedService/GetUnreadCount":
				return &AggregatedResult{
					Data:       json.RawMessage(`{"unread_count": 5}`),
					StatusCode: http.StatusOK,
				}, nil
			}
			return nil, nil
		},
		testPublicKey, "auth-hub", "alt-backend", nil,
	)

	reqBody := `{"queries": ["feed_stats", "unread_count"]}`
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/aggregate", bytes.NewReader([]byte(reqBody)))
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)

	var resp AggregationResponse
	err := json.Unmarshal(rec.Body.Bytes(), &resp)
	require.NoError(t, err)

	assert.Contains(t, resp.Results, "feed_stats")
	assert.Contains(t, resp.Results, "unread_count")
}

func TestAggregationHandler_ServeHTTP_InvalidMethod(t *testing.T) {
	handler := NewAggregationHandler(nil, testPublicKey, "auth-hub", "alt-backend", nil)

	req := httptest.NewRequestWithContext(t.Context(), "GET", "/v1/aggregate", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}

func TestAggregationHandler_ServeHTTP_InvalidBody(t *testing.T) {
	handler := NewAggregationHandler(nil, testPublicKey, "auth-hub", "alt-backend", nil)

	req := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/aggregate", bytes.NewReader([]byte(`{invalid`)))
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestAggregationHandler_ServeHTTP_UnknownQuery(t *testing.T) {
	handler := NewAggregationHandler(
		func(path string, token string, body []byte) (*AggregatedResult, error) {
			return nil, nil
		},
		testPublicKey, "auth-hub", "alt-backend", nil,
	)

	reqBody := `{"queries": ["unknown_query"]}`
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/aggregate", bytes.NewReader([]byte(reqBody)))
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)

	var resp AggregationResponse
	err := json.Unmarshal(rec.Body.Bytes(), &resp)
	require.NoError(t, err)

	// Unknown queries should have error in result
	result, ok := resp.Results["unknown_query"]
	assert.True(t, ok)
	assert.NotNil(t, result.Error)
}

func TestAggregationHandler_ParallelFetch(t *testing.T) {
	var callCount int32
	var maxConcurrent int32
	var currentConcurrent int32

	handler := NewAggregationHandler(
		func(path string, token string, body []byte) (*AggregatedResult, error) {
			current := atomic.AddInt32(&currentConcurrent, 1)
			atomic.AddInt32(&callCount, 1)

			// Track max concurrency
			for {
				max := atomic.LoadInt32(&maxConcurrent)
				if current <= max || atomic.CompareAndSwapInt32(&maxConcurrent, max, current) {
					break
				}
			}

			time.Sleep(50 * time.Millisecond) // Simulate work
			atomic.AddInt32(&currentConcurrent, -1)

			return &AggregatedResult{
				Data:       json.RawMessage(`{}`),
				StatusCode: http.StatusOK,
			}, nil
		},
		testPublicKey, "auth-hub", "alt-backend", nil,
	)

	reqBody := `{"queries": ["feed_stats", "unread_count", "trends"]}`
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/aggregate", bytes.NewReader([]byte(reqBody)))
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	// All queries should have been fetched
	assert.Equal(t, int32(3), callCount)
	// Requests should have been parallel (max concurrent > 1)
	assert.GreaterOrEqual(t, maxConcurrent, int32(2))
}

func TestQueryToEndpoint(t *testing.T) {
	tests := []struct {
		query    string
		expected string
		ok       bool
	}{
		{"feed_stats", "/alt.feeds.v2.FeedService/GetFeedStats", true},
		{"unread_count", "/alt.feeds.v2.FeedService/GetUnreadCount", true},
		{"detailed_feed_stats", "/alt.feeds.v2.FeedService/GetDetailedFeedStats", true},
		{"unknown", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			endpoint, ok := QueryToEndpoint(tt.query)
			assert.Equal(t, tt.ok, ok)
			if ok {
				assert.Equal(t, tt.expected, endpoint)
			}
		})
	}
}

func TestAggregationResponse_JSON(t *testing.T) {
	resp := AggregationResponse{
		Results: map[string]*AggregatedResult{
			"feed_stats": {
				Data:       json.RawMessage(`{"total": 10}`),
				StatusCode: http.StatusOK,
			},
			"unread_count": {
				Data:       json.RawMessage(`{"count": 5}`),
				StatusCode: http.StatusOK,
			},
		},
	}

	jsonBytes, err := json.Marshal(resp)
	require.NoError(t, err)

	assert.Contains(t, string(jsonBytes), `"feed_stats"`)
	assert.Contains(t, string(jsonBytes), `"unread_count"`)
	assert.Contains(t, string(jsonBytes), `"total":10`)
	assert.Contains(t, string(jsonBytes), `"count":5`)
}

func TestAggregatedResult_WithError(t *testing.T) {
	result := &AggregatedResult{
		Error:      "backend unavailable",
		StatusCode: http.StatusServiceUnavailable,
	}

	jsonBytes, err := json.Marshal(result)
	require.NoError(t, err)

	assert.Contains(t, string(jsonBytes), `"error":"backend unavailable"`)
	assert.Contains(t, string(jsonBytes), `"status_code":503`)
}

func TestAggregationHandler_PartialFailure(t *testing.T) {
	handler := NewAggregationHandler(
		func(path string, token string, body []byte) (*AggregatedResult, error) {
			switch path {
			case "/alt.feeds.v2.FeedService/GetFeedStats":
				return &AggregatedResult{
					Data:       json.RawMessage(`{"total": 10}`),
					StatusCode: http.StatusOK,
				}, nil
			case "/alt.feeds.v2.FeedService/GetUnreadCount":
				return &AggregatedResult{
					Error:      "service unavailable",
					StatusCode: http.StatusServiceUnavailable,
				}, nil
			}
			return nil, nil
		},
		testPublicKey, "auth-hub", "alt-backend", nil,
	)

	reqBody := `{"queries": ["feed_stats", "unread_count"]}`
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/aggregate", bytes.NewReader([]byte(reqBody)))
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// Should still return 200, with partial results
	assert.Equal(t, http.StatusOK, rec.Code)

	var resp AggregationResponse
	err := json.Unmarshal(rec.Body.Bytes(), &resp)
	require.NoError(t, err)

	// Successful query
	feedStats := resp.Results["feed_stats"]
	assert.Equal(t, http.StatusOK, feedStats.StatusCode)

	// Failed query
	unreadCount := resp.Results["unread_count"]
	assert.Equal(t, http.StatusServiceUnavailable, unreadCount.StatusCode)
	assert.Equal(t, "service unavailable", unreadCount.Error)
}

func TestAggregationHandler_ReadBody(t *testing.T) {
	var receivedBody []byte

	handler := NewAggregationHandler(
		func(path string, token string, body []byte) (*AggregatedResult, error) {
			receivedBody = body
			return &AggregatedResult{
				Data:       json.RawMessage(`{}`),
				StatusCode: http.StatusOK,
			}, nil
		},
		testPublicKey, "auth-hub", "alt-backend", nil,
	)

	reqBody := `{"queries": ["feed_stats"]}`
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/aggregate", bytes.NewReader([]byte(reqBody)))
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// The handler should have read and forwarded the exact request body, not
	// just some non-nil placeholder.
	assert.Equal(t, []byte(`{}`), receivedBody)
}

func TestAggregationHandler_TokenForwarding(t *testing.T) {
	var receivedToken string

	handler := NewAggregationHandler(
		func(path string, token string, body []byte) (*AggregatedResult, error) {
			receivedToken = token
			return &AggregatedResult{
				Data:       json.RawMessage(`{}`),
				StatusCode: http.StatusOK,
			}, nil
		},
		testPublicKey, "auth-hub", "alt-backend", nil,
	)

	reqBody := `{"queries": ["feed_stats"]}`
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/aggregate", bytes.NewReader([]byte(reqBody)))
	token := createValidToken(t, testPrivateKey)
	req.Header.Set("X-Alt-Backend-Token", token)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, token, receivedToken)
}

func TestMaxQueries(t *testing.T) {
	handler := NewAggregationHandler(
		func(path string, token string, body []byte) (*AggregatedResult, error) {
			return &AggregatedResult{
				Data:       json.RawMessage(`{}`),
				StatusCode: http.StatusOK,
			}, nil
		},
		testPublicKey, "auth-hub", "alt-backend", nil,
	)

	// Request with too many queries
	queries := make([]string, MaxQueriesPerRequest+1)
	for i := range queries {
		queries[i] = "feed_stats"
	}

	reqBody, _ := json.Marshal(AggregationRequest{Queries: queries})
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/aggregate", bytes.NewReader(reqBody))
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusBadRequest, rec.Code)

	body, _ := io.ReadAll(rec.Body)
	assert.Contains(t, string(body), "too many queries")
}

func TestAggregationHandler_NonJSONBackendBodyBecomesQueryError(t *testing.T) {
	handler := NewAggregationHandler(
		func(path string, token string, body []byte) (*AggregatedResult, error) {
			switch path {
			case "/alt.feeds.v2.FeedService/GetFeedStats":
				return &AggregatedResult{
					Data:       json.RawMessage(`{"total": 10}`),
					StatusCode: http.StatusOK,
				}, nil
			case "/alt.feeds.v2.FeedService/GetUnreadCount":
				return &AggregatedResult{
					Data:       []byte("Bad Gateway"),
					StatusCode: http.StatusBadGateway,
				}, nil
			}
			return nil, nil
		},
		testPublicKey, "auth-hub", "alt-backend", nil,
	)

	reqBody := `{"queries": ["feed_stats", "unread_count"]}`
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/aggregate", bytes.NewReader([]byte(reqBody)))
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)

	var resp AggregationResponse
	err := json.Unmarshal(rec.Body.Bytes(), &resp)
	require.NoError(t, err, "aggregation response must remain valid JSON when a query body is non-JSON: %q", rec.Body.String())

	unreadCount := resp.Results["unread_count"]
	require.NotNil(t, unreadCount)
	assert.Equal(t, http.StatusBadGateway, unreadCount.StatusCode)
	assert.NotEmpty(t, unreadCount.Error)
	assert.Empty(t, unreadCount.Data)
}

func TestAggregationHandler_ServeHTTP_RejectsOversizedBody(t *testing.T) {
	var fetcherCalled atomic.Bool
	handler := NewAggregationHandler(
		func(path string, token string, body []byte) (*AggregatedResult, error) {
			fetcherCalled.Store(true)
			return &AggregatedResult{
				Data:       json.RawMessage(`{}`),
				StatusCode: http.StatusOK,
			}, nil
		},
		testPublicKey, "auth-hub", "alt-backend", nil,
	)

	padding := bytes.Repeat([]byte(" "), 64*1024)
	reqBody := append([]byte(`{"queries":["feed_stats"]}`), padding...)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/aggregate", bytes.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	assert.False(t, fetcherCalled.Load(), "fetcher must not be called for oversized request body")
}
