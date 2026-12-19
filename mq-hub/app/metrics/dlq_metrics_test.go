package metrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
)

func TestDLQStreamLengthMetric_Registered(t *testing.T) {
	// Probing DefaultRegisterer with the exact metric descriptor verifies
	// mqhub_dlq_stream_length{stream} is registered via promauto without
	// pre-seeding label values in init() (which would mask an unwired observer).
	probe := prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: "mqhub",
			Name:      "dlq_stream_length",
			Help:      "Current number of entries in a dead-letter Redis Stream",
		},
		[]string{"stream"},
	)

	err := prometheus.Register(probe)
	if err == nil {
		prometheus.Unregister(probe)
	}

	var alreadyRegistered prometheus.AlreadyRegisteredError
	assert.ErrorAs(t, err, &alreadyRegistered,
		"mqhub_dlq_stream_length{stream} must be registered in mq-hub/metrics (ADR-001087)")
}
