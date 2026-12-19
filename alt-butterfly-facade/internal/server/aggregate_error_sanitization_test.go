package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt-butterfly-facade/internal/handler"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type failingReader struct {
	err error
}

func (f failingReader) Read([]byte) (int, error) {
	return 0, f.err
}

func (failingReader) Close() error {
	return nil
}

func TestServer_Aggregate_UpstreamDialErrorHidesInternalURL(t *testing.T) {
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, &url.Error{
			Op:  "Post",
			URL: "http://internal-backend.local:9101/alt.feeds.v2.FeedService/GetFeedStats",
			Err: errors.New("dial tcp 198.51.100.5:9101: connection refused"),
		}
	})

	cfg := Config{
		BackendURL:       "http://internal-backend.local:9101",
		TokenVerifyKey:   testPublicKey,
		Issuer:           "auth-hub",
		Audience:         "alt-backend",
		RequestTimeout:   time.Second,
		StreamingTimeout: 5 * time.Minute,
	}
	srv := NewServerWithTransport(cfg, nil, transport)

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/aggregate",
		strings.NewReader(`{"queries":["feed_stats"]}`),
	)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))
	rec := httptest.NewRecorder()

	srv.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var resp handler.AggregationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))

	result := resp.Results["feed_stats"]
	require.NotNil(t, result)
	assert.Equal(t, http.StatusBadGateway, result.StatusCode)
	assert.NotEmpty(t, result.Error)
	assert.NotContains(t, result.Error, "internal-backend.local")
	assert.NotContains(t, result.Error, "9101")
	assert.NotContains(t, result.Error, "198.51.100.5")
	assert.NotContains(t, result.Error, "/alt.feeds.v2.")
}

func TestServer_Aggregate_UpstreamBodyReadErrorHidesInternalDetails(t *testing.T) {
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body: io.NopCloser(failingReader{
				err: errors.New("read tcp 198.51.100.5:9101: internal-backend.local reset by peer"),
			}),
		}, nil
	})

	cfg := Config{
		BackendURL:       "http://internal-backend.local:9101",
		TokenVerifyKey:   testPublicKey,
		Issuer:           "auth-hub",
		Audience:         "alt-backend",
		RequestTimeout:   time.Second,
		StreamingTimeout: 5 * time.Minute,
	}
	srv := NewServerWithTransport(cfg, nil, transport)

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/aggregate",
		strings.NewReader(`{"queries":["feed_stats"]}`),
	)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))
	rec := httptest.NewRecorder()

	srv.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var resp handler.AggregationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))

	result := resp.Results["feed_stats"]
	require.NotNil(t, result)
	assert.Equal(t, http.StatusBadGateway, result.StatusCode)
	assert.NotEmpty(t, result.Error)
	assert.NotContains(t, result.Error, "internal-backend.local")
	assert.NotContains(t, result.Error, "9101")
	assert.NotContains(t, result.Error, "198.51.100.5")
}
