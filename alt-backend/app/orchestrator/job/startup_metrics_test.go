package job

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	promexporter "go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"alt/di"
	"alt/orchestrator/usecase/push_dispatch_usecase"
)

func newTestPromMeterProvider(t *testing.T) (*sdkmetric.MeterProvider, *prometheus.Registry) {
	t.Helper()
	reg := prometheus.NewRegistry()
	exp, err := promexporter.New(promexporter.WithRegisterer(reg))
	require.NoError(t, err)
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(exp))
	t.Cleanup(func() {
		_ = mp.Shutdown(context.Background())
	})
	return mp, reg
}

func gatherMetricByName(t *testing.T, reg *prometheus.Registry, name string) *dto.MetricFamily {
	t.Helper()
	families, err := reg.Gather()
	require.NoError(t, err)
	for _, mf := range families {
		if mf.GetName() == name {
			return mf
		}
	}
	return nil
}

func counterSamples(mf *dto.MetricFamily) map[string]float64 {
	out := make(map[string]float64)
	if mf == nil {
		return out
	}
	for _, m := range mf.GetMetric() {
		var parts []string
		for _, lp := range m.GetLabel() {
			if strings.HasPrefix(lp.GetName(), "otel_scope_") {
				continue
			}
			parts = append(parts, lp.GetName()+"="+lp.GetValue())
		}
		out[strings.Join(parts, ",")] = m.GetCounter().GetValue()
	}
	return out
}

func TestOtelCounterExportedOnlyAfterAddZero(t *testing.T) {
	mp, reg := newTestPromMeterProvider(t)
	meter := mp.Meter("test.startup-zero")

	seeded, err := meter.Int64Counter("test_seeded_events_total")
	require.NoError(t, err)
	_, err = meter.Int64Counter("test_unseeded_events_total")
	require.NoError(t, err)

	seeded.Add(context.Background(), 0, metric.WithAttributes(attribute.String("kind", "rare")))

	seededMF := gatherMetricByName(t, reg, "test_seeded_events_total")
	require.NotNil(t, seededMF, "counter must be exported after Add(0)")
	assert.Equal(t, map[string]float64{"kind=rare": 0}, counterSamples(seededMF))

	// Control case: an untouched counter is absent from the Prometheus scrape.
	unseededMF := gatherMetricByName(t, reg, "test_unseeded_events_total")
	assert.Nil(t, unseededMF, "counter without Add(0) must remain absent")
}

func TestRegisterNotifierJobs_ExportsZeroMetricsAtStartup(t *testing.T) {
	prevProvider := otel.GetMeterProvider()
	prevSend := pushSendCounter
	prevDead := pushDeadCounter
	prevFailures := pushClaimFailures
	prevLastTick := pushLastTickGauge
	prevBacklogAge := pushBacklogAgeGauge
	prevPending := pushPendingGauge
	prevSubs := pushSubscriptions
	t.Cleanup(func() {
		otel.SetMeterProvider(prevProvider)
		dispatchMeterOnce = sync.Once{}
		pushSendCounter = prevSend
		pushDeadCounter = prevDead
		pushClaimFailures = prevFailures
		pushLastTickGauge = prevLastTick
		pushBacklogAgeGauge = prevBacklogAge
		pushPendingGauge = prevPending
		pushSubscriptions = prevSubs
	})

	mp, reg := newTestPromMeterProvider(t)
	otel.SetMeterProvider(mp)
	dispatchMeterOnce = sync.Once{}

	uc := push_dispatch_usecase.New(&stubDeliveryPort{}, stubSubscriptionPort{}, stubSenderPort{})
	RegisterNotifierJobs(NewJobScheduler(), &di.NotifierComponents{Dispatch: uc})

	sendMF := gatherMetricByName(t, reg, "push_send_total")
	require.NotNil(t, sendMF, "push_send_total must be exported at startup")
	sendSamples := counterSamples(sendMF)
	assert.Equal(t, map[string]float64{
		"result=dead,status_code=401": 0,
		"result=dead,status_code=403": 0,
		"result=sent,status_code=201": 0,
	}, sendSamples)

	deadMF := gatherMetricByName(t, reg, "push_delivery_dead_total")
	require.NotNil(t, deadMF, "push_delivery_dead_total must be exported at startup")
	assert.Equal(t, map[string]float64{"": 0}, counterSamples(deadMF))

	// Control case: unrelated status codes are not pre-created.
	_, hasOther := sendSamples["result=dead,status_code=418"]
	assert.False(t, hasOther, "unseeded status code must remain absent")
}

func TestOutboxWorkerJob_ExportsZeroFailedMetricsAtStartup(t *testing.T) {
	prevProvider := otel.GetMeterProvider()
	prevProcessed := outboxProcessedCounter
	prevRetried := outboxRetriedCounter
	prevFailed := outboxFailedCounter
	prevReleaseFailed := outboxReleaseFailedCounter
	t.Cleanup(func() {
		otel.SetMeterProvider(prevProvider)
		outboxMeterOnce = sync.Once{}
		outboxProcessedCounter = prevProcessed
		outboxRetriedCounter = prevRetried
		outboxFailedCounter = prevFailed
		outboxReleaseFailedCounter = prevReleaseFailed
	})

	mp, reg := newTestPromMeterProvider(t)
	otel.SetMeterProvider(mp)
	outboxMeterOnce = sync.Once{}

	_ = OutboxWorkerJob(&mockOutboxRepo{}, nil, nil)

	failedMF := gatherMetricByName(t, reg, "alt_harvester_outbox_events_failed_total")
	require.NotNil(t, failedMF, "alt_harvester_outbox_events_failed_total must be exported at startup")
	assert.Equal(t, map[string]float64{
		"reason=missing_user_id":                   0,
		"reason=unmarshal_error":                   0,
		"reason=unknown_event_type":                0,
		"reason=retries_exhausted":                 0,
		"reason=non_retryable_error":               0,
		"reason=article_created_retries_exhausted": 0,
	}, counterSamples(failedMF))

	// Control case: processed counter is not pre-created by failure seeding.
	processedMF := gatherMetricByName(t, reg, "alt_harvester_outbox_events_processed_total")
	assert.Nil(t, processedMF, "alt_harvester_outbox_events_processed_total must remain absent")
}
