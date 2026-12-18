package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandleHealth_LivenessOnly_DoesNotExposeInternalState(t *testing.T) {
	now := time.Date(2026, 12, 19, 3, 0, 0, 0, time.UTC)

	tests := map[string]struct {
		provider *fakeIngestionHealth
	}{
		"fresh_and_token_available": {
			provider: &fakeIngestionHealth{
				last:     now.Add(-5 * time.Minute),
				cbState:  "CLOSED",
				tokenAvl: true,
			},
		},
		"stale_no_token_circuit_open": {
			provider: &fakeIngestionHealth{
				last:     now.Add(-90 * time.Minute),
				cbState:  "OPEN",
				tokenAvl: false,
			},
		},
	}

	forbiddenKeys := []string{
		"token_available",
		"circuit_breaker_state",
		"last_successful_fetch_at",
		"seconds_since_last_fetch",
		"ingestion_silent_threshold_seconds",
		"ingestion_silent",
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			h := NewHealthHandler(tc.provider, &fakeHealthClock{now: now}, 1800, newHealthTestLogger())

			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/admin/health", nil)
			h.HandleHealth(rec, req)

			assert.Equal(t, http.StatusOK, rec.Code)

			var payload map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
			assert.Equal(t, "ok", payload["status"])
			for _, key := range forbiddenKeys {
				assert.NotContains(t, payload, key, "unauthenticated /admin/health must not expose %s", key)
			}
		})
	}
}
