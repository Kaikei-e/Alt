package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	aiMaterialSyncLastSuccessTimestamp = promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace,
		Subsystem: "rag",
		Name:      "ai_material_sync_last_success_timestamp_seconds",
		Help:      "Unix timestamp of the last AI-material host sync that updated successfully; 0 before the first success.",
	})

	aiMaterialSyncHostCount = promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace,
		Subsystem: "rag",
		Name:      "ai_material_sync_host_count",
		Help:      "Number of normalized hosts in the last AI-material host list received.",
	})
)

// AIMaterialSyncMetrics publishes AI-material host sync freshness and list size.
type AIMaterialSyncMetrics struct{}

// NewAIMaterialSyncMetrics resets both sync gauges to 0 so startup state never looks fresh.
func NewAIMaterialSyncMetrics() *AIMaterialSyncMetrics {
	aiMaterialSyncLastSuccessTimestamp.Set(0)
	aiMaterialSyncHostCount.Set(0)
	return &AIMaterialSyncMetrics{}
}

func (m *AIMaterialSyncMetrics) RecordHostsReceived(count int) {
	aiMaterialSyncHostCount.Set(float64(count))
}

func (m *AIMaterialSyncMetrics) RecordSyncSuccess(at time.Time) {
	aiMaterialSyncLastSuccessTimestamp.Set(float64(at.Unix()))
}
