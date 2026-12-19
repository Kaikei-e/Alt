//go:build contract

// Pact consumer contract tests for alt-backend -> knowledge-sovereign admin HTTP
// surface (port :9501, ADR-000942 / ADR-001088).
//
// alt-backend proxies the admin dashboard's storage, snapshot and retention
// endpoints to knowledge-sovereign with the sovereign admin Bearer token.
// These interactions pin the request paths, Authorization header, and the
// ADR-000942 snake_case / named-envelope wire shapes.
package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/pact-foundation/pact-go/v2/consumer"
	"github.com/pact-foundation/pact-go/v2/matchers"
	"github.com/stretchr/testify/require"

	"alt/orchestrator/driver/sovereign_admin_driver"
)

const testSovereignAdminToken = "test-sovereign-admin-token"

func newSovereignAdminClient(cfg consumer.MockServerConfig) *sovereign_admin_driver.Client {
	return sovereign_admin_driver.NewClient(
		fmt.Sprintf("http://%s:%d", cfg.Host, cfg.Port),
		testSovereignAdminToken,
		http.DefaultClient,
	)
}

func sovereignAdminGetHeaders() matchers.MapMatcher {
	return matchers.MapMatcher{
		"Authorization": matchers.Regex("Bearer "+testSovereignAdminToken, `^Bearer .+$`),
	}
}

func sovereignAdminPostHeaders() matchers.MapMatcher {
	return matchers.MapMatcher{
		"Authorization": matchers.Regex("Bearer "+testSovereignAdminToken, `^Bearer .+$`),
		"Content-Type":  matchers.String("application/json"),
	}
}

func TestSovereignAdminStorageStatsContract(t *testing.T) {
	mockProvider := newSovereignPact(t)

	err := mockProvider.
		AddInteraction().
		Given("storage stats are available").
		UponReceiving("an authenticated sovereign admin storage stats query from alt-backend").
		WithCompleteRequest(consumer.Request{
			Method:  "GET",
			Path:    matchers.String("/admin/storage/stats"),
			Headers: sovereignAdminGetHeaders(),
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"tables": matchers.EachLike(
					matchers.MapMatcher{
						"name":           matchers.Like("knowledge_events"),
						"row_count":      matchers.Like(1),
						"total_size":     matchers.Like("128 kB"),
						"total_bytes":    matchers.Like(131072),
						"is_partitioned": matchers.Like(true),
					},
					1,
				),
			},
		}).
		ExecuteTest(t, func(cfg consumer.MockServerConfig) error {
			body, callErr := newSovereignAdminClient(cfg).GetStorageStats(context.Background())
			if callErr != nil {
				return callErr
			}
			var decoded struct {
				Tables []map[string]any `json:"tables"`
			}
			if err := json.Unmarshal(body, &decoded); err != nil {
				return fmt.Errorf("decode storage stats: %w", err)
			}
			if len(decoded.Tables) == 0 {
				return fmt.Errorf("expected at least one table in storage stats")
			}
			return nil
		})
	require.NoError(t, err)
}

func TestSovereignAdminSnapshotListContract(t *testing.T) {
	mockProvider := newSovereignPact(t)

	err := mockProvider.
		AddInteraction().
		Given("at least one snapshot exists").
		UponReceiving("an authenticated sovereign admin snapshot list query from alt-backend").
		WithCompleteRequest(consumer.Request{
			Method:  "GET",
			Path:    matchers.String("/admin/snapshots/list"),
			Headers: sovereignAdminGetHeaders(),
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"snapshots": matchers.EachLike(
					matchers.MapMatcher{
						"snapshot_id":        matchers.Regex("11111111-2222-3333-4444-555555555555", "^[0-9a-f]{8}-([0-9a-f]{4}-){3}[0-9a-f]{12}$"),
						"status":             matchers.Like("valid"),
						"projection_version": matchers.Like(1),
						"event_seq_boundary": matchers.Like(1),
						"snapshot_at":        matchers.Like("2026-04-23T00:00:00Z"),
					},
					1,
				),
			},
		}).
		ExecuteTest(t, func(cfg consumer.MockServerConfig) error {
			body, callErr := newSovereignAdminClient(cfg).ListSnapshots(context.Background())
			if callErr != nil {
				return callErr
			}
			var decoded struct {
				Snapshots []map[string]any `json:"snapshots"`
			}
			if err := json.Unmarshal(body, &decoded); err != nil {
				return fmt.Errorf("decode snapshot list: %w", err)
			}
			if len(decoded.Snapshots) == 0 {
				return fmt.Errorf("expected at least one snapshot")
			}
			return nil
		})
	require.NoError(t, err)
}

func TestSovereignAdminSnapshotLatestContract(t *testing.T) {
	mockProvider := newSovereignPact(t)

	err := mockProvider.
		AddInteraction().
		Given("at least one snapshot exists").
		UponReceiving("an authenticated sovereign admin latest snapshot query from alt-backend").
		WithCompleteRequest(consumer.Request{
			Method:  "GET",
			Path:    matchers.String("/admin/snapshots/latest"),
			Headers: sovereignAdminGetHeaders(),
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"snapshot_id":        matchers.Regex("11111111-2222-3333-4444-555555555555", "^[0-9a-f]{8}-([0-9a-f]{4}-){3}[0-9a-f]{12}$"),
				"status":             matchers.Like("valid"),
				"projection_version": matchers.Like(1),
				"event_seq_boundary": matchers.Like(1),
				"snapshot_at":        matchers.Like("2026-04-23T00:00:00Z"),
			},
		}).
		ExecuteTest(t, func(cfg consumer.MockServerConfig) error {
			body, callErr := newSovereignAdminClient(cfg).GetLatestSnapshot(context.Background())
			if callErr != nil {
				return callErr
			}
			var decoded map[string]any
			if err := json.Unmarshal(body, &decoded); err != nil {
				return fmt.Errorf("decode latest snapshot: %w", err)
			}
			if decoded["snapshot_id"] == "" {
				return fmt.Errorf("expected non-empty snapshot_id")
			}
			return nil
		})
	require.NoError(t, err)
}

func TestSovereignAdminSnapshotCreateContract(t *testing.T) {
	mockProvider := newSovereignPact(t)

	err := mockProvider.
		AddInteraction().
		Given("an admin operator has snapshot authority").
		UponReceiving("an authenticated sovereign admin snapshot create request from alt-backend").
		WithCompleteRequest(consumer.Request{
			Method:  "POST",
			Path:    matchers.String("/admin/snapshots/create"),
			Headers: sovereignAdminGetHeaders(),
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"snapshot_id": matchers.Regex("11111111-2222-3333-4444-555555555555", "^[0-9a-f]{8}-([0-9a-f]{4}-){3}[0-9a-f]{12}$"),
				"status":      matchers.Like("valid"),
				"snapshot_at": matchers.Like("2026-04-23T00:00:00Z"),
			},
		}).
		ExecuteTest(t, func(cfg consumer.MockServerConfig) error {
			body, callErr := newSovereignAdminClient(cfg).CreateSnapshot(context.Background())
			if callErr != nil {
				return callErr
			}
			var decoded map[string]any
			if err := json.Unmarshal(body, &decoded); err != nil {
				return fmt.Errorf("decode created snapshot: %w", err)
			}
			if decoded["snapshot_id"] == "" {
				return fmt.Errorf("expected non-empty snapshot_id")
			}
			return nil
		})
	require.NoError(t, err)
}

func TestSovereignAdminRetentionStatusContract(t *testing.T) {
	mockProvider := newSovereignPact(t)

	err := mockProvider.
		AddInteraction().
		Given("at least one retention log entry exists").
		UponReceiving("an authenticated sovereign admin retention status query from alt-backend").
		WithCompleteRequest(consumer.Request{
			Method:  "GET",
			Path:    matchers.String("/admin/retention/status"),
			Headers: sovereignAdminGetHeaders(),
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"logs": matchers.EachLike(
					matchers.MapMatcher{
						"log_id":           matchers.Regex("11111111-2222-3333-4444-555555555555", "^[0-9a-f]{8}-([0-9a-f]{4}-){3}[0-9a-f]{12}$"),
						"action":           matchers.Like("export"),
						"target_table":     matchers.Like("knowledge_events"),
						"target_partition": matchers.Like("knowledge_events_y2025m01"),
						"rows_affected":    matchers.Like(1),
						"dry_run":          matchers.Like(false),
						"status":           matchers.Like("success"),
						"run_at":           matchers.Like("2026-04-23T00:00:00Z"),
					},
					1,
				),
			},
		}).
		ExecuteTest(t, func(cfg consumer.MockServerConfig) error {
			body, callErr := newSovereignAdminClient(cfg).GetRetentionStatus(context.Background())
			if callErr != nil {
				return callErr
			}
			var decoded struct {
				Logs []map[string]any `json:"logs"`
			}
			if err := json.Unmarshal(body, &decoded); err != nil {
				return fmt.Errorf("decode retention status: %w", err)
			}
			if len(decoded.Logs) == 0 {
				return fmt.Errorf("expected at least one retention log")
			}
			return nil
		})
	require.NoError(t, err)
}

func TestSovereignAdminRetentionEligibleContract(t *testing.T) {
	mockProvider := newSovereignPact(t)

	err := mockProvider.
		AddInteraction().
		Given("retention policies are configured").
		UponReceiving("an authenticated sovereign admin retention eligible query from alt-backend").
		WithCompleteRequest(consumer.Request{
			Method:  "GET",
			Path:    matchers.String("/admin/retention/eligible"),
			Headers: sovereignAdminGetHeaders(),
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"partitions": matchers.EachLike(
					matchers.MapMatcher{
						"table_name":     matchers.Like("knowledge_events"),
						"partition_name": matchers.Like("knowledge_events_y2025m01"),
						"range_start":    matchers.Like("2025-01-01T00:00:00Z"),
						"range_end":      matchers.Like("2025-02-01T00:00:00Z"),
						"row_count":      matchers.Like(1),
						"size_bytes":     matchers.Like(1),
					},
					1,
				),
			},
		}).
		ExecuteTest(t, func(cfg consumer.MockServerConfig) error {
			body, callErr := newSovereignAdminClient(cfg).GetEligiblePartitions(context.Background())
			if callErr != nil {
				return callErr
			}
			var decoded struct {
				Partitions []map[string]any `json:"partitions"`
			}
			if err := json.Unmarshal(body, &decoded); err != nil {
				return fmt.Errorf("decode eligible partitions: %w", err)
			}
			if len(decoded.Partitions) == 0 {
				return fmt.Errorf("expected at least one eligible partition")
			}
			return nil
		})
	require.NoError(t, err)
}

func TestSovereignAdminRetentionRunDryContract(t *testing.T) {
	mockProvider := newSovereignPact(t)

	err := mockProvider.
		AddInteraction().
		Given("retention policies are configured").
		UponReceiving("an authenticated sovereign admin retention dry-run request from alt-backend").
		WithCompleteRequest(consumer.Request{
			Method:  "POST",
			Path:    matchers.String("/admin/retention/run"),
			Headers: sovereignAdminPostHeaders(),
			Body: matchers.MapMatcher{
				"dry_run": matchers.Like(true),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"dry_run": matchers.Like(true),
				"actions": matchers.EachLike(
					matchers.MapMatcher{
						"action":    matchers.Like("export"),
						"table":     matchers.Like("knowledge_events"),
						"partition": matchers.Like("knowledge_events_y2025m01"),
						"status":    matchers.Like("dry_run"),
					},
					1,
				),
			},
		}).
		ExecuteTest(t, func(cfg consumer.MockServerConfig) error {
			body, callErr := newSovereignAdminClient(cfg).RunRetention(context.Background(), true)
			if callErr != nil {
				return callErr
			}
			var decoded struct {
				DryRun  bool             `json:"dry_run"`
				Actions []map[string]any `json:"actions"`
			}
			if err := json.Unmarshal(body, &decoded); err != nil {
				return fmt.Errorf("decode retention run: %w", err)
			}
			if !decoded.DryRun {
				return fmt.Errorf("expected dry_run=true")
			}
			return nil
		})
	require.NoError(t, err)
}
