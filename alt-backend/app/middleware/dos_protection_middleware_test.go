package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDOSProtectionMiddleware(t *testing.T) {
	tests := []struct {
		name           string
		config         DOSProtectionConfig
		requests       []testRequest
		expectedStatus []int
		description    string
	}{
		{
			name: "basic_ip_rate_limiting",
			config: DOSProtectionConfig{
				Enabled:       true,
				RateLimit:     5,
				BurstLimit:    5,
				WindowSize:    time.Minute,
				BlockDuration: 5 * time.Minute,
			},
			requests: []testRequest{
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"},
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"},
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"},
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"},
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"},
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"}, // Should be blocked
			},
			expectedStatus: []int{200, 200, 200, 200, 200, 429},
			description:    "Should allow 5 requests per minute per IP, then block",
		},
		{
			name: "different_ips_not_affected",
			config: DOSProtectionConfig{
				Enabled:       true,
				RateLimit:     2,
				BurstLimit:    2,
				WindowSize:    time.Minute,
				BlockDuration: 5 * time.Minute,
			},
			requests: []testRequest{
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"},
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"},
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"}, // Should be blocked
				{ip: "192.168.1.2", path: "/v1/feeds", method: "GET"}, // Different IP, should work
				{ip: "192.168.1.2", path: "/v1/feeds", method: "GET"}, // Different IP, should work
			},
			expectedStatus: []int{200, 200, 429, 200, 200},
			description:    "Different IPs should have separate rate limits",
		},
		{
			name: "burst_protection",
			config: DOSProtectionConfig{
				Enabled:       true,
				RateLimit:     1,
				BurstLimit:    3,
				WindowSize:    time.Minute,
				BlockDuration: 5 * time.Minute,
			},
			requests: []testRequest{
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"},
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"},
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"},
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"}, // Should be blocked
			},
			expectedStatus: []int{200, 200, 200, 429},
			description:    "Should allow burst of 3 requests, then block",
		},
		{
			name: "disabled_middleware",
			config: DOSProtectionConfig{
				Enabled: false,
			},
			requests: []testRequest{
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"},
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"},
				{ip: "192.168.1.1", path: "/v1/feeds", method: "GET"},
			},
			expectedStatus: []int{200, 200, 200},
			description:    "Disabled middleware should allow all requests",
		},
		{
			name: "whitelisted_paths",
			config: DOSProtectionConfig{
				Enabled:          true,
				RateLimit:        1,
				BurstLimit:       1,
				WindowSize:       time.Minute,
				BlockDuration:    5 * time.Minute,
				WhitelistedPaths: []string{"/v1/health"},
			},
			requests: []testRequest{
				{ip: "192.168.1.1", path: "/v1/health", method: "GET"},
				{ip: "192.168.1.1", path: "/v1/health", method: "GET"},
				{ip: "192.168.1.1", path: "/v1/health", method: "GET"},
			},
			expectedStatus: []int{200, 200, 200},
			description:    "Whitelisted paths should not be rate limited",
		},
		{
			name: "csp_report_whitelisted",
			config: DOSProtectionConfig{
				Enabled:          true,
				RateLimit:        1,
				BurstLimit:       1,
				WindowSize:       time.Minute,
				BlockDuration:    5 * time.Minute,
				WhitelistedPaths: []string{"/security/csp-report"},
			},
			requests: []testRequest{
				{ip: "192.168.1.1", path: "/security/csp-report", method: "POST"},
				{ip: "192.168.1.1", path: "/security/csp-report", method: "POST"},
				{ip: "192.168.1.1", path: "/security/csp-report", method: "POST"},
			},
			expectedStatus: []int{200, 200, 200},
			description:    "CSP report endpoint should not be rate limited",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			middleware := DOSProtectionMiddleware(context.Background(), tt.config)

			handler := middleware(func(c *echo.Context) error {
				return c.String(http.StatusOK, "OK")
			})

			// Use a single Echo instance for all requests in the test
			e := echo.New()

			for i, req := range tt.requests {
				httpReq := httptest.NewRequestWithContext(t.Context(), req.method, req.path, nil)
				httpReq.RemoteAddr = req.ip + ":12345"
				rec := httptest.NewRecorder()
				c := e.NewContext(httpReq, rec)

				err := handler(c)

				if tt.expectedStatus[i] == 429 {
					require.Error(t, err)
					httpErr := &echo.HTTPError{}
					if errors.As(err, &httpErr) {
						assert.Equal(t, tt.expectedStatus[i], httpErr.Code,
							"Request %d failed: %s", i+1, tt.description)
					} else {
						t.Errorf("Request %d: expected echo.HTTPError, got %T", i+1, err)
					}
				} else {
					require.NoError(t, err)
					assert.Equal(t, tt.expectedStatus[i], rec.Code,
						"Request %d failed: %s", i+1, tt.description)
				}
			}
		})
	}
}

func TestDOSProtectionMiddleware_CircuitBreaker(t *testing.T) {
	config := DOSProtectionConfig{
		Enabled:       true,
		RateLimit:     10,
		BurstLimit:    10,
		WindowSize:    time.Minute,
		BlockDuration: 5 * time.Minute,
		CircuitBreaker: CircuitBreakerConfig{
			Enabled:          true,
			FailureThreshold: 5,
			TimeoutDuration:  time.Second,
			RecoveryTimeout:  30 * time.Second,
		},
	}

	middleware := DOSProtectionMiddleware(context.Background(), config)

	// Handler that simulates failures
	failureCount := 0
	handler := middleware(func(c *echo.Context) error {
		failureCount++
		if failureCount <= 5 {
			return echo.NewHTTPError(http.StatusInternalServerError, "Service error")
		}
		return c.String(http.StatusOK, "OK")
	})

	e := echo.New()

	// First 5 requests should return 500 (service errors)
	for i := 0; i < 5; i++ {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/feeds", nil)
		req.RemoteAddr = "192.168.1.1:12345"
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		err := handler(c)
		require.Error(t, err)
		assert.Equal(t, http.StatusInternalServerError, func() *echo.HTTPError {
			target := &echo.HTTPError{}
			_ = errors.As(err, &target)
			return target
		}().Code)
	}

	// Next request should trigger circuit breaker (503)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/feeds", nil)
	req.RemoteAddr = "192.168.1.1:12345"
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err := handler(c)
	require.Error(t, err)
	assert.Equal(t, http.StatusServiceUnavailable, func() *echo.HTTPError {
		target := &echo.HTTPError{}
		_ = errors.As(err, &target)
		return target
	}().Code)
}

func TestDOSProtectionMiddleware_CircuitBreaker_IgnoresClientErrors(t *testing.T) {
	config := DOSProtectionConfig{
		Enabled:       true,
		RateLimit:     100,
		BurstLimit:    100,
		WindowSize:    time.Minute,
		BlockDuration: 5 * time.Minute,
		CircuitBreaker: CircuitBreakerConfig{
			Enabled:          true,
			FailureThreshold: 3,
			TimeoutDuration:  time.Second,
			RecoveryTimeout:  30 * time.Second,
		},
	}

	middleware := DOSProtectionMiddleware(context.Background(), config)

	// Handler that returns 4xx client errors (should NOT trip circuit breaker)
	requestCount := 0
	handler := middleware(func(c *echo.Context) error {
		requestCount++
		// Return various 4xx errors - these should NOT trip the circuit breaker
		switch requestCount {
		case 1:
			return echo.NewHTTPError(http.StatusUnauthorized, "Unauthorized")
		case 2:
			return echo.NewHTTPError(http.StatusForbidden, "Forbidden")
		case 3:
			return echo.NewHTTPError(http.StatusNotFound, "Not found")
		case 4:
			return echo.NewHTTPError(http.StatusBadRequest, "Bad request")
		default:
			return c.String(http.StatusOK, "OK")
		}
	})

	e := echo.New()

	// Send 4 requests with 4xx errors - circuit breaker should NOT trip
	clientErrors := []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusBadRequest}
	for i, expectedCode := range clientErrors {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/feeds", nil)
		req.RemoteAddr = "192.168.1.1:12345"
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		err := handler(c)
		require.Error(t, err, "Request %d should return error", i+1)
		httpErr := &echo.HTTPError{}
		ok := errors.As(err, &httpErr)
		require.True(t, ok, "Error should be echo.HTTPError")
		assert.Equal(t, expectedCode, httpErr.Code, "Request %d should return %d", i+1, expectedCode)
	}

	// 5th request should succeed (circuit NOT tripped by 4xx errors)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/feeds", nil)
	req.RemoteAddr = "192.168.1.1:12345"
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err := handler(c)
	require.NoError(t, err, "5th request should succeed - circuit should NOT be open")
	assert.Equal(t, http.StatusOK, rec.Code, "Circuit breaker should not have been triggered by 4xx errors")
}

func TestDOSProtectionMiddleware_ConcurrentRequests(t *testing.T) {
	config := DOSProtectionConfig{
		Enabled:       true,
		RateLimit:     10,
		BurstLimit:    10,
		WindowSize:    time.Minute,
		BlockDuration: 5 * time.Minute,
	}

	middleware := DOSProtectionMiddleware(context.Background(), config)
	handler := middleware(func(c *echo.Context) error {
		return c.String(http.StatusOK, "OK")
	})

	// Use a single Echo instance for all requests
	e := echo.New()

	// Test concurrent requests from same IP
	const numGoroutines = 20
	const requestsPerGoroutine = 5

	results := make(chan int, numGoroutines*requestsPerGoroutine)

	for i := 0; i < numGoroutines; i++ {
		go func() {
			for j := 0; j < requestsPerGoroutine; j++ {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/feeds", nil)
				req.RemoteAddr = "192.168.1.1:12345"
				rec := httptest.NewRecorder()
				c := e.NewContext(req, rec)

				err := handler(c)
				if err != nil {
					httpErr := &echo.HTTPError{}
					if errors.As(err, &httpErr) {
						results <- httpErr.Code
					} else {
						results <- 500 // Unexpected error type
					}
				} else {
					results <- rec.Code
				}
			}
		}()
	}

	// Collect results
	statusCodes := make([]int, 0, numGoroutines*requestsPerGoroutine)
	for i := 0; i < numGoroutines*requestsPerGoroutine; i++ {
		statusCodes = append(statusCodes, <-results)
	}

	// Count successful and rate limited requests
	successCount := 0
	rateLimitedCount := 0
	for _, code := range statusCodes {
		switch code {
		case http.StatusOK:
			successCount++
		case http.StatusTooManyRequests:
			rateLimitedCount++
		}
	}

	// Should have exactly 10 successful requests (rate limit)
	assert.Equal(t, 10, successCount, "Should have exactly 10 successful requests")
	assert.Equal(t, 90, rateLimitedCount, "Should have 90 rate limited requests")
}

func TestDOSProtectionMiddleware_EdgeCases(t *testing.T) {
	tests := []struct {
		name        string
		setupFunc   func() (*echo.Context, *httptest.ResponseRecorder)
		expectError bool
		description string
	}{
		{
			name: "missing_ip_header",
			setupFunc: func() (*echo.Context, *httptest.ResponseRecorder) {
				e := echo.New()
				req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/feeds", nil)
				// No X-Real-IP header
				rec := httptest.NewRecorder()
				return e.NewContext(req, rec), rec
			},
			expectError: false,
			description: "Should handle missing IP header gracefully",
		},
		{
			name: "invalid_ip_address",
			setupFunc: func() (*echo.Context, *httptest.ResponseRecorder) {
				e := echo.New()
				req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/feeds", nil)
				req.Header.Set("X-Real-IP", "invalid.ip.address")
				rec := httptest.NewRecorder()
				return e.NewContext(req, rec), rec
			},
			expectError: false,
			description: "Should handle invalid IP addresses gracefully",
		},
		{
			name: "empty_ip_header",
			setupFunc: func() (*echo.Context, *httptest.ResponseRecorder) {
				e := echo.New()
				req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/feeds", nil)
				req.Header.Set("X-Real-IP", "")
				rec := httptest.NewRecorder()
				return e.NewContext(req, rec), rec
			},
			expectError: false,
			description: "Should handle empty IP header gracefully",
		},
	}

	config := DOSProtectionConfig{
		Enabled:       true,
		RateLimit:     10,
		BurstLimit:    10,
		WindowSize:    time.Minute,
		BlockDuration: 5 * time.Minute,
	}

	middleware := DOSProtectionMiddleware(context.Background(), config)
	handler := middleware(func(c *echo.Context) error {
		return c.String(http.StatusOK, "OK")
	})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, rec := tt.setupFunc()

			err := handler(c)

			if tt.expectError {
				assert.Error(t, err, tt.description)
			} else {
				require.NoError(t, err, tt.description)
				assert.Equal(t, http.StatusOK, rec.Code, tt.description)
			}
		})
	}
}

// Helper struct for test requests
type testRequest struct {
	ip     string
	path   string
	method string
}

func TestDOSProtectionConfig_Validation(t *testing.T) {
	tests := []struct {
		name        string
		config      DOSProtectionConfig
		expectValid bool
		description string
	}{
		{
			name: "valid_config",
			config: DOSProtectionConfig{
				Enabled:       true,
				RateLimit:     10,
				BurstLimit:    20,
				WindowSize:    time.Minute,
				BlockDuration: 5 * time.Minute,
			},
			expectValid: true,
			description: "Valid configuration should pass validation",
		},
		{
			name: "invalid_rate_limit",
			config: DOSProtectionConfig{
				Enabled:       true,
				RateLimit:     0,
				BurstLimit:    10,
				WindowSize:    time.Minute,
				BlockDuration: 5 * time.Minute,
			},
			expectValid: false,
			description: "Zero rate limit should be invalid",
		},
		{
			name: "invalid_burst_limit",
			config: DOSProtectionConfig{
				Enabled:       true,
				RateLimit:     10,
				BurstLimit:    0,
				WindowSize:    time.Minute,
				BlockDuration: 5 * time.Minute,
			},
			expectValid: false,
			description: "Zero burst limit should be invalid",
		},
		{
			name: "burst_less_than_rate",
			config: DOSProtectionConfig{
				Enabled:       true,
				RateLimit:     10,
				BurstLimit:    5,
				WindowSize:    time.Minute,
				BlockDuration: 5 * time.Minute,
			},
			expectValid: false,
			description: "Burst limit should be >= rate limit",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.Validate()
			if tt.expectValid {
				assert.NoError(t, err, tt.description)
			} else {
				assert.Error(t, err, tt.description)
			}
		})
	}
}

// M-005: isWhitelistedPath must reject substring abuse — only the explicit
// allowlist plus an exact-match `/v1/feeds/summarize/stream` exemption are
// recognised. Crafted paths like `/v1/feeds/livestream-config` must still be
// rate-limited.
func TestIsWhitelistedPath_DoesNotMatchSubstrings(t *testing.T) {
	allow := []string{"/v1/health", "/v1/feeds/summarize/stream", "/security/csp-report", "/v1/images/proxy/"}

	require.True(t, isWhitelistedPath("/v1/health", allow))
	require.False(t, isWhitelistedPath("/health/deep", allow), "deep health must not be DoS-whitelisted")
	require.False(t, isWhitelistedPath("/v1/health/deep", allow), "deep health must not be DoS-whitelisted")
	require.True(t, isWhitelistedPath("/v1/feeds/summarize/stream", allow))
	require.True(t, isWhitelistedPath("/v1/images/proxy/abc.png", allow), "prefix path under /v1/images/proxy/ allowed")

	require.False(t, isWhitelistedPath("/v1/health-hack", allow), "must not match `health` substring outside the exact path")
	require.False(t, isWhitelistedPath("/v1/feeds/livestream-config", allow), "`stream` substring must not bypass rate limiting")
	require.False(t, isWhitelistedPath("/api/v1/sse", allow), "non-registered SSE path must be rate limited")
}

// M-006: rate limiter map must shrink as IPs go cold, otherwise an attacker
// using many spoofed IPs can blow up memory.
//
// Eviction must key on inactivity (lastSeen), not on "was ever blocked".
// The previous implementation only evicted entries with a stale blockedAt,
// so an IP that sends a handful of requests and never trips the rate limit
// (the common case, not just the attack case) had blockedAt permanently
// zero and was never reclaimed — unbounded growth under ordinary traffic.
func TestCleanupExpiredLimiters_EvictsByInactivityRegardlessOfBlockedState(t *testing.T) {
	limiters := map[string]*rateLimiter{
		"active-never-blocked": {
			limiter:  nil, // unused in cleanup
			lastSeen: time.Now(),
		},
		"stale-never-blocked": {
			limiter:  nil,
			lastSeen: time.Now().Add(-2 * time.Hour),
		},
		"active-blocked": {
			limiter:   nil,
			blockedAt: time.Now(),
			lastSeen:  time.Now(),
		},
		"stale-blocked": {
			limiter:   nil,
			blockedAt: time.Now().Add(-2 * time.Hour),
			lastSeen:  time.Now().Add(-2 * time.Hour),
		},
	}
	mu := sync.RWMutex{}

	CleanupExpiredLimiters(limiters, &mu, time.Hour)

	require.Contains(t, limiters, "active-never-blocked", "recently active IP must remain even though it was never blocked")
	require.NotContains(t, limiters, "stale-never-blocked", "an IP that never trips the rate limit must still be reclaimed once it goes cold (M-006 gap)")
	require.Contains(t, limiters, "active-blocked", "recently active blocked IP must remain")
	require.NotContains(t, limiters, "stale-blocked", "stale blocked IP must be evicted")
}

// TestCheckRateLimit_StampsLastSeen closes the loop between the request path
// and CleanupExpiredLimiters: a limiter that is only ever created/touched via
// checkRateLimit (the real production call path, never blocked in this test)
// must still get a non-zero lastSeen, otherwise the inactivity-based eviction
// above has nothing real to key on.
func TestCheckRateLimit_StampsLastSeen(t *testing.T) {
	limiters := make(map[string]*rateLimiter)
	mu := sync.RWMutex{}
	cfg := DOSProtectionConfig{RateLimit: 100, BurstLimit: 100, WindowSize: time.Minute, BlockDuration: time.Minute}

	before := time.Now()
	allowed := checkRateLimit("203.0.113.5", cfg, limiters, &mu)
	require.True(t, allowed)

	limiter, ok := limiters["203.0.113.5"]
	require.True(t, ok, "checkRateLimit must register a limiter for the IP")
	assert.True(t, limiter.blockedAt.IsZero(), "a well-behaved IP must never be marked blocked")
	assert.False(t, limiter.lastSeen.Before(before), "lastSeen must be stamped on every request, not just on block")
}

func TestDOSProtectionMiddleware_DirectPeerOutsideTrustedListIgnoresHeaders(t *testing.T) {
	cfg := DOSProtectionConfig{
		Enabled:       true,
		RateLimit:     2,
		BurstLimit:    2,
		WindowSize:    time.Minute,
		BlockDuration: 5 * time.Minute,
	}
	mw := DOSProtectionMiddleware(context.Background(), cfg)
	handler := mw(func(c *echo.Context) error {
		return c.String(http.StatusOK, "OK")
	})

	e := echo.New()
	spoofedHeaders := []string{"1.1.1.1", "2.2.2.2", "3.3.3.3"}
	wantCodes := []int{http.StatusOK, http.StatusOK, http.StatusTooManyRequests}
	for i, spoof := range spoofedHeaders {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/feeds", nil)
		req.RemoteAddr = "198.51.100.25:40000"
		req.Header.Set("X-Forwarded-For", spoof)
		req.Header.Set("X-Real-IP", spoof)
		rec := httptest.NewRecorder()
		err := handler(e.NewContext(req, rec))
		if wantCodes[i] == http.StatusTooManyRequests {
			require.Error(t, err)
			assert.Equal(t, http.StatusTooManyRequests, func() *echo.HTTPError {
				target := &echo.HTTPError{}
				_ = errors.As(err, &target)
				return target
			}().Code)
		} else {
			require.NoError(t, err)
			assert.Equal(t, http.StatusOK, rec.Code)
		}
	}
}

func TestDOSProtectionMiddleware_CircuitBreakerDoesNotBlockOtherClients(t *testing.T) {
	cfg := DOSProtectionConfig{
		Enabled:       true,
		RateLimit:     50,
		BurstLimit:    50,
		WindowSize:    time.Minute,
		BlockDuration: 5 * time.Minute,
		CircuitBreaker: CircuitBreakerConfig{
			Enabled:          true,
			FailureThreshold: 3,
			TimeoutDuration:  time.Second,
			RecoveryTimeout:  30 * time.Second,
		},
	}

	mw := DOSProtectionMiddleware(context.Background(), cfg)
	handler := mw(func(c *echo.Context) error {
		if c.Request().Header.Get("X-Fail") == "1" {
			return echo.NewHTTPError(http.StatusInternalServerError, "upstream failed")
		}
		return c.String(http.StatusOK, "OK")
	})

	e := echo.New()

	for i := 0; i < 3; i++ {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/feeds", nil)
		req.RemoteAddr = "192.168.1.1:12345"
		req.Header.Set("X-Fail", "1")
		rec := httptest.NewRecorder()
		err := handler(e.NewContext(req, rec))
		require.Error(t, err)
		assert.Equal(t, http.StatusInternalServerError, func() *echo.HTTPError {
			target := &echo.HTTPError{}
			_ = errors.As(err, &target)
			return target
		}().Code)
	}

	blockedReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/feeds", nil)
	blockedReq.RemoteAddr = "192.168.1.1:12345"
	blockedRec := httptest.NewRecorder()
	err := handler(e.NewContext(blockedReq, blockedRec))
	require.Error(t, err)
	assert.Equal(t, http.StatusServiceUnavailable, func() *echo.HTTPError {
		target := &echo.HTTPError{}
		_ = errors.As(err, &target)
		return target
	}().Code)

	otherClientReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/feeds", nil)
	otherClientReq.RemoteAddr = "192.168.1.2:54321"
	otherClientRec := httptest.NewRecorder()
	err = handler(e.NewContext(otherClientReq, otherClientRec))
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, otherClientRec.Code)
}

func dosProtectedStatus(t *testing.T, cfg DOSProtectionConfig, answer *int) func() int {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	handler := DOSProtectionMiddleware(ctx, cfg)(func(c *echo.Context) error {
		if *answer != http.StatusOK {
			return echo.NewHTTPError(*answer, "failed")
		}
		return c.NoContent(http.StatusOK)
	})
	e := echo.New()
	return func() int {
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/feeds", nil)
		req.RemoteAddr = "192.168.1.1:12345"
		rec := httptest.NewRecorder()
		if err := handler(e.NewContext(req, rec)); err != nil {
			return echo.StatusCode(err)
		}
		return rec.Code
	}
}

func TestDOSProtectionMiddleware_BlockLastsForTheBlockDuration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		answer := http.StatusOK
		request := dosProtectedStatus(t, DOSProtectionConfig{
			Enabled: true, RateLimit: 1, BurstLimit: 1, WindowSize: time.Second, BlockDuration: 10 * time.Minute,
		}, &answer)

		require.Equal(t, http.StatusOK, request())
		require.Equal(t, http.StatusTooManyRequests, request())

		time.Sleep(9 * time.Minute)
		assert.Equal(t, http.StatusTooManyRequests, request(), "the refilled rate budget must not end the block early")

		time.Sleep(time.Minute)
		assert.Equal(t, http.StatusOK, request(), "the block must end")
	})
}

func TestDOSProtectionMiddleware_OpenCircuitSurvivesTheIdleSweep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		answer := http.StatusInternalServerError
		request := dosProtectedStatus(t, DOSProtectionConfig{
			Enabled: true, RateLimit: 100, BurstLimit: 100, WindowSize: time.Second, BlockDuration: time.Minute,
			CircuitBreaker: CircuitBreakerConfig{Enabled: true, FailureThreshold: 1, TimeoutDuration: time.Second, RecoveryTimeout: 20 * time.Minute},
		}, &answer)

		require.Equal(t, http.StatusInternalServerError, request())
		answer = http.StatusOK

		time.Sleep(12 * time.Minute)
		assert.Equal(t, http.StatusServiceUnavailable, request(), "a client seen minutes ago must keep its open circuit")

		time.Sleep(9 * time.Minute)
		assert.Equal(t, http.StatusOK, request(), "the circuit must close again after the recovery timeout")
	})
}

// H-004: Circuit breaker state transitions must be race-free under concurrent
// shouldBlock/recordFailure/recordSuccess calls. Run with `go test -race`.
func TestCircuitBreaker_ConcurrentStateIsRaceFree(t *testing.T) {
	cb := &circuitBreaker{
		config: CircuitBreakerConfig{
			Enabled:          true,
			FailureThreshold: 5,
			TimeoutDuration:  time.Second,
			RecoveryTimeout:  10 * time.Millisecond,
		},
		state: circuitClosed,
	}

	const goroutines = 64
	const iterations = 200
	done := make(chan struct{})
	for i := 0; i < goroutines; i++ {
		go func(id int) {
			for j := 0; j < iterations; j++ {
				switch (id + j) % 3 {
				case 0:
					_ = cb.shouldBlock()
				case 1:
					cb.recordFailure()
				case 2:
					cb.recordSuccess()
				}
			}
			done <- struct{}{}
		}(i)
	}
	for i := 0; i < goroutines; i++ {
		<-done
	}

	// State must be one of the three valid states at the end; no sentinel
	// corruption such as intermediate unexpected values.
	require.Contains(t,
		[]circuitState{circuitClosed, circuitOpen, circuitHalfOpen},
		cb.state,
		"circuit breaker state must remain within the known state set",
	)
}

// H-004: After the recovery timeout, a single shouldBlock call on a breaker
// in the open state must transition it to half-open exactly once. No other
// state than open or half-open is reachable from an open breaker within a
// single shouldBlock call.
func TestCircuitBreaker_OpenToHalfOpenTransitionIsSingleStep(t *testing.T) {
	cb := &circuitBreaker{
		config: CircuitBreakerConfig{
			Enabled:          true,
			FailureThreshold: 1,
			TimeoutDuration:  time.Second,
			RecoveryTimeout:  5 * time.Millisecond,
		},
		state:           circuitOpen,
		failures:        1,
		lastFailureTime: time.Now().Add(-time.Second),
	}

	require.False(t, cb.shouldBlock(), "breaker past recovery timeout should allow the probe")
	require.Equal(t, circuitHalfOpen, cb.state, "breaker should transition open->half-open")
}
