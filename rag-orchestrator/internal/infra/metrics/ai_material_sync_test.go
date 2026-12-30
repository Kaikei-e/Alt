package metrics

import (
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
)

func TestAIMaterialSyncMetrics_StartsAtZero(t *testing.T) {
	aiMaterialSyncLastSuccessTimestamp.Set(1234)
	aiMaterialSyncHostCount.Set(99)

	_ = NewAIMaterialSyncMetrics()

	assert.InDelta(t, 0.0, testutil.ToFloat64(aiMaterialSyncLastSuccessTimestamp), 1e-9)
	assert.InDelta(t, 0.0, testutil.ToFloat64(aiMaterialSyncHostCount), 1e-9)
}

func TestAIMaterialSyncMetrics_RecordsHostCountAndSuccessTimestamp(t *testing.T) {
	m := NewAIMaterialSyncMetrics()
	at := time.Unix(1767000123, 0)

	m.RecordHostsReceived(12)
	assert.InDelta(t, 12.0, testutil.ToFloat64(aiMaterialSyncHostCount), 1e-9)
	assert.InDelta(t, 0.0, testutil.ToFloat64(aiMaterialSyncLastSuccessTimestamp), 1e-9)

	m.RecordSyncSuccess(at)
	assert.InDelta(t, float64(at.Unix()), testutil.ToFloat64(aiMaterialSyncLastSuccessTimestamp), 1e-9)
	assert.InDelta(t, 12.0, testutil.ToFloat64(aiMaterialSyncHostCount), 1e-9)

	m.RecordHostsReceived(0)
	assert.InDelta(t, 0.0, testutil.ToFloat64(aiMaterialSyncHostCount), 1e-9)
	assert.InDelta(t, float64(at.Unix()), testutil.ToFloat64(aiMaterialSyncLastSuccessTimestamp), 1e-9)
}
