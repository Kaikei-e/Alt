package sovereign_admin_driver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultTimeout      = 30 * time.Second
	maxResponseBytes    = 16 << 20
	maxErrorSnippetSize = 512
)

// Client performs HTTP calls against knowledge-sovereign's :9501 admin surface.
// The listener is plain HTTP authenticated with a Bearer token.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// NewClient creates a knowledge-sovereign admin HTTP client.
func NewClient(baseURL, token string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultTimeout}
	}
	return &Client{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:      strings.TrimSpace(token),
		httpClient: httpClient,
	}
}

func (c *Client) GetStorageStats(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/admin/storage/stats", nil)
}

func (c *Client) ListSnapshots(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/admin/snapshots/list", nil)
}

func (c *Client) GetLatestSnapshot(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/admin/snapshots/latest", nil)
}

func (c *Client) CreateSnapshot(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/admin/snapshots/create", nil)
}

func (c *Client) GetRetentionStatus(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/admin/retention/status", nil)
}

func (c *Client) GetEligiblePartitions(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/admin/retention/eligible", nil)
}

type retentionRunPayload struct {
	DryRun bool `json:"dry_run"`
}

func (c *Client) RunRetention(ctx context.Context, dryRun bool) ([]byte, error) {
	body, err := json.Marshal(retentionRunPayload{DryRun: dryRun})
	if err != nil {
		return nil, fmt.Errorf("marshal retention run payload: %w", err)
	}
	return c.do(ctx, http.MethodPost, "/admin/retention/run", body)
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	if c.baseURL == "" {
		return nil, fmt.Errorf("sovereign admin base URL is empty")
	}

	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("create request %s %s: %w", method, path, err)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute %s %s: %w", method, path, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorSnippetSize))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorSnippetSize))
		return nil, fmt.Errorf("sovereign admin %s %s returned status %d: %s",
			method, path, resp.StatusCode, strings.TrimSpace(string(snippet)))
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read response %s %s: %w", method, path, err)
	}
	if len(data) > maxResponseBytes {
		return nil, fmt.Errorf("response %s %s exceeded %d bytes", method, path, maxResponseBytes)
	}
	return data, nil
}
