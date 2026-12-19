package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"pre-processor/config"
)

// HTTPClient interface for dependency injection.
type HTTPClient interface {
	Get(ctx context.Context, url string) (*http.Response, error)
}

// HTTPClientWrapper wraps http.Client to implement HTTPClient interface.
type HTTPClientWrapper struct {
	*http.Client
	UserAgent string
	Config    *config.HTTPConfig
}

// Get implements HTTPClient interface with proper User-Agent setting.
func (w *HTTPClientWrapper) Get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}

	userAgent := w.UserAgent
	if userAgent == "" {
		if w.Config != nil {
			userAgent = w.Config.UserAgent
		} else {
			userAgent = "Mozilla/5.0 (compatible; AltBot/1.0; +https://alt.example.com/bot)"
		}
	}

	req.Header.Set("User-Agent", userAgent)

	if w.Config != nil && w.Config.EnableBrowserHeaders {
		headers := w.Config.GetBrowserHeaders(userAgent)
		for key, value := range headers {
			if key != "User-Agent" {
				req.Header.Set(key, value)
			}
		}
	}

	start := time.Now()
	resp, err := w.Do(req)
	duration := time.Since(start)

	metrics := GetGlobalProxyMetrics(slog.Default())

	if err != nil {
		errorType := classifyProxyError(err)
		metrics.RecordDomainRequest(url, duration, false, errorType)
		return nil, err
	}

	if w.Config != nil && w.Config.SkipErrorResponses && resp.StatusCode >= 400 {
		errorType := ProxyErrorConnection
		metrics.RecordDomainRequest(url, duration, false, errorType)
		_ = resp.Body.Close()
		return nil, fmt.Errorf("HTTP error response: %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}

	success := resp.StatusCode >= 200 && resp.StatusCode < 400
	if success {
		metrics.RecordDomainRequest(url, duration, true, ProxyErrorConfig)
	}

	return resp, nil
}

// HealthCheckerService implementation.
type healthCheckerService struct {
	logger         *slog.Logger
	client         HTTPClient
	newsCreatorURL string
}

// NewHealthCheckerService creates a new health checker service.
func NewHealthCheckerService(newsCreatorURL string, logger *slog.Logger) HealthCheckerService {
	return &healthCheckerService{
		logger:         logger,
		newsCreatorURL: newsCreatorURL,
		client: &HTTPClientWrapper{
			Client: &http.Client{
				Timeout: 30 * time.Second,
			},
		},
	}
}

// NewHealthCheckerServiceWithClient creates a HealthCheckerService backed by
// the caller-provided *http.Client. Use this in production wiring
// (bootstrap/wire.go) to inject the already-configured mTLS news client so the
// health checker performs certificate validation with the same CA as the
// summarizer — no cert duplication, no uncertified transport.
func NewHealthCheckerServiceWithClient(newsClient *http.Client, newsCreatorURL string, logger *slog.Logger) HealthCheckerService {
	return &healthCheckerService{
		logger:         logger,
		newsCreatorURL: newsCreatorURL,
		client:         &HTTPClientWrapper{Client: newsClient},
	}
}

// CheckNewsCreatorHealth checks if news creator service is healthy.
func (s *healthCheckerService) CheckNewsCreatorHealth(ctx context.Context) error {
	s.logger.DebugContext(ctx, "checking news creator health", "url", s.newsCreatorURL)

	// Liveness /health carries no Ollama state; /health/deep owns model reachability.
	healthURL, err := url.Parse(s.newsCreatorURL + "/health/deep")
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to parse news creator health URL", "error", err)
		return fmt.Errorf("failed to parse news creator health URL: %w", err)
	}

	resp, err := s.client.Get(ctx, healthURL.String())
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to check news creator health", "error", err)
		return fmt.Errorf("health check failed: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		s.logger.ErrorContext(ctx, "news creator not healthy", "status", resp.StatusCode)
		return fmt.Errorf("news creator not healthy: status %d", resp.StatusCode)
	}

	var response struct {
		Status string `json:"status"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		s.logger.ErrorContext(ctx, "failed to decode health response", "error", err)
		return fmt.Errorf("failed to decode health response: %w", err)
	}

	if response.Status != "pass" && response.Status != "warn" {
		s.logger.ErrorContext(ctx, "news creator not healthy", "status", resp.StatusCode, "reported_status", response.Status)
		return fmt.Errorf("news creator not healthy: status %d, reported status %q", resp.StatusCode, response.Status)
	}

	s.logger.DebugContext(ctx, "news creator is healthy", "reported_status", response.Status)
	return nil
}

// WaitForHealthy waits for the news creator service to become healthy.
func (s *healthCheckerService) WaitForHealthy(ctx context.Context) error {
	s.logger.DebugContext(ctx, "waiting for news creator to become healthy")

	// Simple fix: just do immediate health checks with faster retries
	// This avoids the complexity of shared state and works for the current use case

	// First check if already healthy
	if err := s.CheckNewsCreatorHealth(ctx); err == nil {
		s.logger.DebugContext(ctx, "news creator is now healthy")
		return nil
	}

	// Poll every 10 seconds instead of 30
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			s.logger.ErrorContext(ctx, "context canceled while waiting for health")
			return ctx.Err()
		case <-ticker.C:
			if err := s.CheckNewsCreatorHealth(ctx); err == nil {
				s.logger.DebugContext(ctx, "news creator is now healthy")
				return nil
			}
			// Don't log "still not healthy" - too noisy
		}
	}
}
