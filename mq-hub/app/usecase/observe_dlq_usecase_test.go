package usecase

import (
	"context"
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mq-hub/domain"
	"mq-hub/metrics"
)

type stubStreamLengthReader struct {
	calls   []domain.StreamKey
	lengths map[domain.StreamKey]int64
	failOn  domain.StreamKey
}

func (s *stubStreamLengthReader) StreamLength(_ context.Context, stream domain.StreamKey) (int64, error) {
	s.calls = append(s.calls, stream)
	if stream == s.failOn {
		return 0, errors.New("redis unavailable")
	}
	return s.lengths[stream], nil
}

func readDLQGauge(t *testing.T, stream string) float64 {
	t.Helper()
	mfs, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, mf := range mfs {
		if mf.GetName() != "mqhub_dlq_stream_length" {
			continue
		}
		for _, m := range mf.GetMetric() {
			for _, lp := range m.GetLabel() {
				if lp.GetName() == "stream" && lp.GetValue() == stream {
					return m.GetGauge().GetValue()
				}
			}
		}
	}
	t.Fatalf("gauge mqhub_dlq_stream_length{stream=%q} not found", stream)
	return 0
}

func readErrorCounter(t *testing.T, operation, errorType string) float64 {
	t.Helper()
	mfs, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, mf := range mfs {
		if mf.GetName() != "mqhub_errors_total" {
			continue
		}
		for _, m := range mf.GetMetric() {
			var gotOp, gotErr string
			for _, lp := range m.GetLabel() {
				switch lp.GetName() {
				case "operation":
					gotOp = lp.GetValue()
				case "error_type":
					gotErr = lp.GetValue()
				}
			}
			if gotOp == operation && gotErr == errorType {
				return m.GetCounter().GetValue()
			}
		}
	}
	return 0
}

func TestObserveDLQUsecase(t *testing.T) {
	t.Run("observes all canonical DLQ streams and updates gauges", func(t *testing.T) {
		reader := &stubStreamLengthReader{
			lengths: map[domain.StreamKey]int64{
				domain.StreamKeyArticlesDLQ: 4,
				domain.StreamKeyTagsDLQ:     0,
			},
		}

		report, err := NewObserveDLQUsecase(reader).Execute(context.Background())

		require.NoError(t, err)
		assert.Equal(t, domain.DLQStreamKeys(), reader.calls)
		assert.Equal(t, int64(4), report.PerStream[domain.StreamKeyArticlesDLQ])
		assert.Equal(t, int64(0), report.PerStream[domain.StreamKeyTagsDLQ])
		assert.InDelta(t, float64(4), readDLQGauge(t, domain.StreamKeyArticlesDLQ.String()), 0)
		assert.Zero(t, readDLQGauge(t, domain.StreamKeyTagsDLQ.String()))
	})

	t.Run("preserves prior gauge value and increments error counter on read failure", func(t *testing.T) {
		metrics.SetDLQStreamLength(domain.StreamKeyArticlesDLQ.String(), 7)
		beforeErrors := readErrorCounter(t, "observe_dlq", "redis_error")

		reader := &stubStreamLengthReader{
			lengths: map[domain.StreamKey]int64{
				domain.StreamKeyTagsDLQ: 2,
			},
			failOn: domain.StreamKeyArticlesDLQ,
		}

		report, err := NewObserveDLQUsecase(reader).Execute(context.Background())

		require.Error(t, err)
		assert.Equal(t, domain.DLQStreamKeys(), reader.calls)
		_, hasFailedStream := report.PerStream[domain.StreamKeyArticlesDLQ]
		assert.False(t, hasFailedStream)
		assert.Equal(t, int64(2), report.PerStream[domain.StreamKeyTagsDLQ])
		assert.InDelta(t, float64(7), readDLQGauge(t, domain.StreamKeyArticlesDLQ.String()), 0,
			"failing read must preserve previous gauge value instead of overwriting with 0")
		assert.InDelta(t, float64(2), readDLQGauge(t, domain.StreamKeyTagsDLQ.String()), 0)
		afterErrors := readErrorCounter(t, "observe_dlq", "redis_error")
		assert.InDelta(t, beforeErrors+1, afterErrors, 0)
	})
}
