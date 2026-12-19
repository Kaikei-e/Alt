package sovereign_admin_driver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient_AllAdminEndpoints(t *testing.T) {
	const token = "test-sovereign-admin-bearer-token"

	tests := []struct {
		name         string
		wantMethod   string
		wantPath     string
		wantCT       string
		wantDryRun   *bool
		responseBody string
		invoke       func(c *Client) ([]byte, error)
	}{
		{
			name:         "GetStorageStats",
			wantMethod:   http.MethodGet,
			wantPath:     "/admin/storage/stats",
			responseBody: `{"tables":[]}`,
			invoke:       func(c *Client) ([]byte, error) { return c.GetStorageStats(context.Background()) },
		},
		{
			name:         "ListSnapshots",
			wantMethod:   http.MethodGet,
			wantPath:     "/admin/snapshots/list",
			responseBody: `{"snapshots":[]}`,
			invoke:       func(c *Client) ([]byte, error) { return c.ListSnapshots(context.Background()) },
		},
		{
			name:         "GetLatestSnapshot",
			wantMethod:   http.MethodGet,
			wantPath:     "/admin/snapshots/latest",
			responseBody: `null`,
			invoke:       func(c *Client) ([]byte, error) { return c.GetLatestSnapshot(context.Background()) },
		},
		{
			name:         "CreateSnapshot",
			wantMethod:   http.MethodPost,
			wantPath:     "/admin/snapshots/create",
			responseBody: `{"snapshot_id":"11111111-2222-3333-4444-555555555555","status":"valid"}`,
			invoke:       func(c *Client) ([]byte, error) { return c.CreateSnapshot(context.Background()) },
		},
		{
			name:         "GetRetentionStatus",
			wantMethod:   http.MethodGet,
			wantPath:     "/admin/retention/status",
			responseBody: `{"logs":[]}`,
			invoke:       func(c *Client) ([]byte, error) { return c.GetRetentionStatus(context.Background()) },
		},
		{
			name:         "GetEligiblePartitions",
			wantMethod:   http.MethodGet,
			wantPath:     "/admin/retention/eligible",
			responseBody: `{"partitions":[]}`,
			invoke:       func(c *Client) ([]byte, error) { return c.GetEligiblePartitions(context.Background()) },
		},
		{
			name:         "RunRetention dry_run true",
			wantMethod:   http.MethodPost,
			wantPath:     "/admin/retention/run",
			wantCT:       "application/json",
			wantDryRun:   new(true),
			responseBody: `{"dry_run":true,"actions":[]}`,
			invoke:       func(c *Client) ([]byte, error) { return c.RunRetention(context.Background(), true) },
		},
		{
			name:         "RunRetention dry_run false",
			wantMethod:   http.MethodPost,
			wantPath:     "/admin/retention/run",
			wantCT:       "application/json",
			wantDryRun:   new(false),
			responseBody: `{"dry_run":false,"actions":[]}`,
			invoke:       func(c *Client) ([]byte, error) { return c.RunRetention(context.Background(), false) },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, tt.wantMethod, r.Method)
				assert.Equal(t, tt.wantPath, r.URL.Path)
				assert.Equal(t, "Bearer "+token, r.Header.Get("Authorization"))
				if tt.wantCT != "" {
					assert.Equal(t, tt.wantCT, r.Header.Get("Content-Type"))
				}
				if tt.wantDryRun != nil {
					var payload struct {
						DryRun bool `json:"dry_run"`
					}
					assert.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
					assert.Equal(t, *tt.wantDryRun, payload.DryRun)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tt.responseBody))
			}))
			defer srv.Close()

			cli := NewClient(srv.URL+"/", token, srv.Client())
			got, err := tt.invoke(cli)
			require.NoError(t, err)
			assert.JSONEq(t, tt.responseBody, string(got))
		})
	}
}

func TestClient_OmitsAuthorizationWhenTokenEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tables":[]}`))
	}))
	defer srv.Close()

	cli := NewClient(srv.URL, "", srv.Client())
	got, err := cli.GetStorageStats(context.Background())
	require.NoError(t, err)
	assert.JSONEq(t, `{"tables":[]}`, string(got))
}

func TestClient_Non200ReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
	}))
	defer srv.Close()

	cli := NewClient(srv.URL, "secret-token", srv.Client())
	_, err := cli.GetStorageStats(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "401")
	assert.NotContains(t, err.Error(), "secret-token")
}
