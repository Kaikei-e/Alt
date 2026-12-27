package metrics

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// OutboxRelayMetrics holds the two gauges the notification-outbox relay
// publishes, in the Prometheus exposition names every outbox producer shares.
//
// Neither is written by a tick that could not read the outbox, nor before the first tick.
type OutboxRelayMetrics struct {
	mu                      sync.RWMutex
	ticked                  bool
	oldestPendingAgeSeconds float64
	lastTickUnixSeconds     float64
}

// NewOutboxRelayMetrics returns a metrics holder with no series exposed yet.
func NewOutboxRelayMetrics() *OutboxRelayMetrics {
	return &OutboxRelayMetrics{}
}

// ObserveTick records a tick that read the outbox; after a failed one a fresh time would hide the outage.
func (m *OutboxRelayMetrics) ObserveTick(oldestPendingAge time.Duration, tickAt time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ticked = true
	m.oldestPendingAgeSeconds = oldestPendingAge.Seconds()
	m.lastTickUnixSeconds = float64(tickAt.UnixNano()) / float64(time.Second)
}

// Prometheus renders the gauges in text exposition format, or the empty string
// when no tick has been observed yet.
func (m *OutboxRelayMetrics) Prometheus() string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if !m.ticked {
		return ""
	}

	var b strings.Builder
	b.WriteString("# HELP notification_outbox_oldest_pending_age_seconds Age of the oldest notification_outbox row still awaiting forwarding.\n")
	b.WriteString("# TYPE notification_outbox_oldest_pending_age_seconds gauge\n")
	b.WriteString("notification_outbox_oldest_pending_age_seconds ")
	b.WriteString(formatGauge(m.oldestPendingAgeSeconds))
	b.WriteString("\n")
	b.WriteString("# HELP notification_outbox_last_tick_timestamp_seconds Unix time of the last notification-outbox relay tick.\n")
	b.WriteString("# TYPE notification_outbox_last_tick_timestamp_seconds gauge\n")
	b.WriteString("notification_outbox_last_tick_timestamp_seconds ")
	b.WriteString(formatGauge(m.lastTickUnixSeconds))
	b.WriteString("\n")
	return b.String()
}

func formatGauge(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
