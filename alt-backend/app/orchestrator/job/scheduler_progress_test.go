package job

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"
)

const (
	lastProgressMetric = "alt_job_last_progress_timestamp_seconds"
	maxSilenceMetric   = "alt_job_max_silence_seconds"
)

func gaugeByJob(mf *dto.MetricFamily) map[string]float64 {
	out := map[string]float64{}
	for _, m := range mf.GetMetric() {
		for _, lp := range m.GetLabel() {
			if lp.GetName() == "job_name" {
				out[lp.GetValue()] = m.GetGauge().GetValue()
			}
		}
	}
	return out
}

func TestJobScheduler_ReportsWhenEachJobLastMadeProgress(t *testing.T) {
	prev := otel.GetMeterProvider()
	t.Cleanup(func() { otel.SetMeterProvider(prev) })
	mp, reg := newTestPromMeterProvider(t)
	otel.SetMeterProvider(mp)

	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		recoveredRuns := 0
		s := NewJobScheduler()
		s.Add(Job{Name: "works", Interval: time.Hour, Timeout: time.Minute, Fn: func(context.Context) error { return nil }})
		s.Add(Job{Name: "never-works", Interval: time.Hour, Timeout: 30 * time.Minute, Fn: func(context.Context) error {
			return errors.New("refused")
		}})
		s.Add(Job{Name: "breaks-later", Interval: time.Hour, Timeout: time.Minute, Fn: func(context.Context) error {
			if recoveredRuns++; recoveredRuns > 1 {
				return errors.New("refused")
			}
			return nil
		}})
		s.Add(Job{Name: "panics", Interval: time.Hour, Timeout: time.Minute, Fn: func(context.Context) error { panic("boom") }})

		ctx, cancel := context.WithCancel(t.Context())
		s.Start(ctx)
		time.Sleep(3*time.Hour + time.Minute)
		cancel()
		s.Shutdown()

		assert.Equal(t, map[string]float64{
			"works":        float64(start.Add(3 * time.Hour).Unix()),
			"breaks-later": float64(start.Unix()),
		}, gaugeByJob(gatherMetricByName(t, reg, lastProgressMetric)))
	})

	// Two missed runs. Published for a job that never worked too, or its silence would have no limit to exceed.
	assert.Equal(t, map[string]float64{
		"works":        (2*time.Hour + time.Minute).Seconds(),
		"never-works":  (2*time.Hour + 30*time.Minute).Seconds(),
		"breaks-later": (2*time.Hour + time.Minute).Seconds(),
		"panics":       (2*time.Hour + time.Minute).Seconds(),
	}, gaugeByJob(gatherMetricByName(t, reg, maxSilenceMetric)))
}
