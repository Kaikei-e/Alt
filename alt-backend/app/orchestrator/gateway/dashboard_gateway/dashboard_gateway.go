package dashboard_gateway

import (
	"alt/orchestrator/port/dashboard_port"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

// Verify interface compliance at compile time.
var _ dashboard_port.DashboardMetricsPort = (*DashboardGateway)(nil)

type DashboardGateway struct {
	httpClient     *http.Client
	recapWorkerURL string
}

// NewDashboardGatewayWithConfig creates a DashboardGateway with the injected
// HTTP client and recap-worker base URL (for DI, testing, and contract tests).
func NewDashboardGatewayWithConfig(httpClient *http.Client, recapWorkerURL string) *DashboardGateway {
	if httpClient == nil {
		panic("dashboard_gateway: an HTTP client is required")
	}
	if recapWorkerURL == "" {
		panic("dashboard_gateway: recap-worker URL is required")
	}

	return &DashboardGateway{
		httpClient:     httpClient,
		recapWorkerURL: recapWorkerURL,
	}
}

// GetMetrics fetches system metrics from recap-worker
func (g *DashboardGateway) GetMetrics(ctx context.Context, metricType string, windowSeconds, limit int64) ([]byte, error) {
	reqURL, err := buildDashboardQueryURL(g.recapWorkerURL, "/v1/dashboard/metrics", metricType, windowSeconds, limit)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch metrics from recap-worker: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			// Log but don't fail - response has been processed
			_ = closeErr
		}
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	if err := checkDashboardStatus(resp.StatusCode, body); err != nil {
		return nil, err
	}

	return body, nil
}

// GetOverview fetches recent activity from recap-worker
func (g *DashboardGateway) GetOverview(ctx context.Context, windowSeconds, limit int64) ([]byte, error) {
	reqURL, err := buildDashboardQueryURL(g.recapWorkerURL, "/v1/dashboard/overview", "", windowSeconds, limit)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch overview from recap-worker: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			// Log but don't fail - response has been processed
			_ = closeErr
		}
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	if err := checkDashboardStatus(resp.StatusCode, body); err != nil {
		return nil, err
	}

	return body, nil
}

// GetLogs fetches error logs from recap-worker
func (g *DashboardGateway) GetLogs(ctx context.Context, windowSeconds, limit int64) ([]byte, error) {
	reqURL, err := buildDashboardQueryURL(g.recapWorkerURL, "/v1/dashboard/logs", "", windowSeconds, limit)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch logs from recap-worker: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			// Log but don't fail - response has been processed
			_ = closeErr
		}
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	if err := checkDashboardStatus(resp.StatusCode, body); err != nil {
		return nil, err
	}

	return body, nil
}

// GetJobs fetches admin jobs from recap-worker
func (g *DashboardGateway) GetJobs(ctx context.Context, windowSeconds, limit int64) ([]byte, error) {
	reqURL, err := buildDashboardQueryURL(g.recapWorkerURL, "/v1/dashboard/jobs", "", windowSeconds, limit)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch jobs from recap-worker: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			// Log but don't fail - response has been processed
			_ = closeErr
		}
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	if err := checkDashboardStatus(resp.StatusCode, body); err != nil {
		return nil, err
	}

	return body, nil
}

// GetJobProgress fetches comprehensive job progress from recap-worker.
func (g *DashboardGateway) GetJobProgress(ctx context.Context, userID string, windowSeconds, limit int64) ([]byte, error) {
	reqURL, err := buildJobProgressURL(g.recapWorkerURL, userID, windowSeconds, limit)
	if err != nil {
		return nil, err
	}

	return g.doGet(ctx, reqURL, "job progress")
}

// GetJobStats fetches job statistics from recap-worker.
func (g *DashboardGateway) GetJobStats(ctx context.Context) ([]byte, error) {
	reqURL, err := buildDashboardQueryURL(g.recapWorkerURL, "/v1/dashboard/job-stats", "", 0, 0)
	if err != nil {
		return nil, err
	}

	return g.doGet(ctx, reqURL, "job stats")
}

// TriggerThreeDaysRecap triggers a 3-day recap run on recap-worker and returns
// the raw response body alongside the HTTP status code so callers can preserve
// accepted/conflict/validation responses.
func (g *DashboardGateway) TriggerThreeDaysRecap(ctx context.Context, payload []byte) ([]byte, int, error) {
	return g.doTriggerPost(ctx, "/v1/generate/recaps/3days", payload, "3-day recap trigger")
}

// TriggerTopicCards triggers topic-cards generation on recap-worker and returns
// the raw response body alongside the HTTP status code.
func (g *DashboardGateway) TriggerTopicCards(ctx context.Context, payload []byte) ([]byte, int, error) {
	return g.doTriggerPost(ctx, "/v1/generate/topic-cards", payload, "topic cards trigger")
}

func (g *DashboardGateway) doGet(ctx context.Context, reqURL, label string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch %s from recap-worker: %w", label, err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			_ = closeErr
		}
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	if err := checkDashboardStatus(resp.StatusCode, body); err != nil {
		return nil, err
	}

	return body, nil
}

func (g *DashboardGateway) doTriggerPost(ctx context.Context, path string, payload []byte, label string) ([]byte, int, error) {
	if len(bytes.TrimSpace(payload)) == 0 {
		payload = []byte(`{}`)
	}

	reqURL := fmt.Sprintf("%s%s", g.recapWorkerURL, path)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, fmt.Errorf("failed to create %s request: %w", label, err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to call %s on recap-worker: %w", label, err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			_ = closeErr
		}
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to read %s response body: %w", label, err)
	}

	return body, resp.StatusCode, nil
}

func buildJobProgressURL(baseURL, userID string, windowSeconds, limit int64) (string, error) {
	u, err := url.Parse(fmt.Sprintf("%s/v1/dashboard/job-progress", baseURL))
	if err != nil {
		return "", fmt.Errorf("failed to parse URL: %w", err)
	}

	q := u.Query()
	if userID != "" {
		q.Set("user_id", userID)
	}
	if windowSeconds > 0 {
		q.Set("window", strconv.FormatInt(windowSeconds, 10))
	}
	if limit > 0 {
		q.Set("limit", strconv.FormatInt(limit, 10))
	}
	u.RawQuery = q.Encode()

	return u.String(), nil
}

func buildDashboardQueryURL(baseURL, path, metricType string, windowSeconds, limit int64) (string, error) {
	u, err := url.Parse(fmt.Sprintf("%s%s", baseURL, path))
	if err != nil {
		return "", fmt.Errorf("failed to parse URL: %w", err)
	}

	q := u.Query()
	if metricType != "" {
		q.Set("type", metricType)
	}
	if windowSeconds > 0 {
		q.Set("window", strconv.FormatInt(windowSeconds, 10))
	}
	if limit > 0 {
		q.Set("limit", strconv.FormatInt(limit, 10))
	}
	u.RawQuery = q.Encode()

	return u.String(), nil
}

func checkDashboardStatus(statusCode int, body []byte) error {
	if statusCode != http.StatusOK {
		return fmt.Errorf("recap-worker returned status %d: %s", statusCode, string(body))
	}
	return nil
}
