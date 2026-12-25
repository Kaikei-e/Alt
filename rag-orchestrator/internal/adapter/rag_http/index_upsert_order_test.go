package rag_http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"rag-orchestrator/internal/adapter/rag_http"
	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/indextest"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
)

// droppedTexts reads the counter the way Prometheus does, by its exported name.
func droppedTexts(t *testing.T, reason string) float64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() != "rag_orchestrator_index_text_dropped_total" {
			continue
		}
		for _, m := range family.GetMetric() {
			if m.GetLabel()[0].GetValue() == reason {
				return m.GetCounter().GetValue()
			}
		}
	}
	return 0
}

func TestUpsertIndex_DropsOlderTextWithATrace(t *testing.T) {
	earlier := savedAt(1)
	tests := []struct {
		reason string
		hold   func(*testing.T, *indextest.Index, *rag_http.Handler)
		at     *time.Time
	}{
		{"older_than_held", func(t *testing.T, _ *indextest.Index, h *rag_http.Handler) {
			t.Helper()
			upsertSavedText(t, h, 2, 2)
		}, &earlier},
		{"held_time_unknown", func(_ *testing.T, x *indextest.Index, _ *rag_http.Handler) {
			seedText(x, 2, domain.NewChunker().Version(), 2)
		}, &earlier},
		{"save_time_missing", func(t *testing.T, _ *indextest.Index, h *rag_http.Handler) {
			t.Helper()
			upsertSavedText(t, h, 2, 2)
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.reason, func(t *testing.T) {
			var logs bytes.Buffer
			index := &indextest.Index{}
			handler := newIndexHandler(index.Usecase(nil, slog.New(slog.NewJSONHandler(&logs, nil))))
			tt.hold(t, index, handler)
			before := droppedTexts(t, tt.reason)
			require.Empty(t, logs.String(), "a text that is taken is not reported as dropped")

			rec := postText(t, handler, "a", savedText(1), tt.at)

			require.Equal(t, savedText(2), index.Text())
			require.Equal(t, http.StatusOK, rec.Code, "the outbox row must still end as PROCESSED")
			require.JSONEq(t, `{"status":"dropped"}`, rec.Body.String())
			require.InDelta(t, before+1, droppedTexts(t, tt.reason), 0)
			var line map[string]any
			require.NoError(t, json.Unmarshal(logs.Bytes(), &line), "exactly one log line")
			require.Equal(t, "index_text_dropped", line["msg"])
			require.Equal(t, "a", line["article_id"])
			require.Equal(t, tt.reason, line["reason"])
			require.Contains(t, line, "held_at")
		})
	}
}

type countingEncoder struct{ calls atomic.Int32 }

func (e *countingEncoder) Version() string { return "counting" }

func (e *countingEncoder) Encode(_ context.Context, texts []string) ([][]float32, error) {
	e.calls.Add(1)
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = make([]float32, domain.EmbeddingDimension)
	}
	return out, nil
}

func TestUpsertIndex_DroppedTextIsNotEmbedded(t *testing.T) {
	encoder := &countingEncoder{}
	handler := newIndexHandler((&indextest.Index{}).Usecase(encoder, slog.New(slog.DiscardHandler)))
	upsertSavedText(t, handler, 2, 2)
	upsertSavedText(t, handler, 1, 1)
	require.EqualValues(t, 1, encoder.calls.Load())
}

// Another delivery of the same article commits after Upsert looked at the index and before it holds the lock.
func TestUpsertIndex_ComparesWithWhatIsHeldUnderTheLock(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	t.Run("two first deliveries, the newer one commits first", func(t *testing.T) {
		index := &indextest.Index{}
		handler := newIndexHandler(index.Usecase(nil, quiet))
		index.BeforeTx = func() { upsertSavedText(t, handler, 2, 2) }
		upsertSavedText(t, handler, 1, 1)
		require.Equal(t, savedText(2), index.Text())
	})
	t.Run("an unchanged text is replaced before its time moves", func(t *testing.T) {
		index := &indextest.Index{}
		handler := newIndexHandler(index.Usecase(nil, quiet))
		upsertSavedText(t, handler, 1, 1)
		index.BeforeTx = func() { upsertSavedText(t, handler, 2, 2) }
		upsertSavedText(t, handler, 1, 3)
		require.Nil(t, index.BeforeTx, "the other delivery must land in between")
		require.Equal(t, savedText(1), index.Text())
	})
}

func TestUpsertIndex_NewChunkerReindexesTheSameTextAndKeepsItsTime(t *testing.T) {
	index := &indextest.Index{}
	handler := newIndexHandler(index.Usecase(nil, slog.New(slog.DiscardHandler)))
	seedText(index, 1, domain.ChunkerVersionV9, 3)

	upsertSavedText(t, handler, 1, 1)
	chunker, _ := index.Derivation()
	require.Equal(t, string(domain.NewChunker().Version()), chunker)

	upsertSavedText(t, handler, 2, 2)
	require.Equal(t, savedText(1), index.Text(), "text 2 was saved before text 1 was indexed")
}

func TestBackfill_QueuesTheSaveTime(t *testing.T) {
	jobs := &stubJobRepo{}
	handler := rag_http.NewHandler(nil, nil, nil, jobs, nil, slog.New(slog.DiscardHandler))
	body := `{"article_id":"` + uuid.NewString() + `","user_id":"` + testUserID +
		`","title":"t","body":"b","updated_at":"2026-01-01T00:00:00.000001Z"}`
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/internal/rag/backfill", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	require.NoError(t, handler.Backfill(echo.New().NewContext(req, rec)))
	require.Equal(t, http.StatusAccepted, rec.Code)
	require.Equal(t, "2026-01-01T00:00:00.000001Z", jobs.enqueued[0].Payload["updated_at"])
}
