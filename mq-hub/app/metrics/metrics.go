// Package metrics provides Prometheus metrics for mq-hub.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// PublishTotal counts total publish operations.
	PublishTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "mqhub",
			Name:      "publish_total",
			Help:      "Total number of publish operations",
		},
		[]string{"stream", "status"},
	)

	// PublishDuration measures publish operation duration.
	PublishDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: "mqhub",
			Name:      "publish_duration_seconds",
			Help:      "Duration of publish operations in seconds",
			Buckets:   prometheus.DefBuckets,
		},
		[]string{"stream", "status"},
	)

	// BatchSize observes batch sizes.
	BatchSize = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: "mqhub",
			Name:      "batch_size",
			Help:      "Distribution of batch sizes",
			Buckets:   []float64{1, 5, 10, 25, 50, 100, 250, 500, 1000},
		},
		[]string{"stream"},
	)

	// ErrorsTotal counts errors by type.
	ErrorsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "mqhub",
			Name:      "errors_total",
			Help:      "Total number of errors",
		},
		[]string{"operation", "error_type"},
	)

	// RedisConnectionStatus tracks Redis connection status.
	RedisConnectionStatus = promauto.NewGauge(
		prometheus.GaugeOpts{
			Namespace: "mqhub",
			Name:      "redis_connection_status",
			Help:      "Redis connection status (1 = connected, 0 = disconnected)",
		},
	)

	// DLQStreamLength tracks the current number of entries in each dead-letter stream.
	DLQStreamLength = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: "mqhub",
			Name:      "dlq_stream_length",
			Help:      "Current number of entries in a dead-letter Redis Stream",
		},
		[]string{"stream"},
	)

	// ConsumerGroupPending tracks how many delivered events a group has not acknowledged.
	ConsumerGroupPending = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: "mqhub",
			Name:      "consumer_group_pending",
			Help:      "Events delivered to a consumer group and not yet acknowledged",
		},
		[]string{"stream", "group"},
	)

	// StreamLastPublish tracks when each live stream last received an event.
	StreamLastPublish = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: "mqhub",
			Name:      "stream_last_publish_timestamp_seconds",
			Help:      "Unix time of the newest event on a stream, 0 if it has none",
		},
		[]string{"stream"},
	)
)

// RecordPublish records a publish operation.
func RecordPublish(stream, status string, duration float64) {
	PublishTotal.WithLabelValues(stream, status).Inc()
	PublishDuration.WithLabelValues(stream, status).Observe(duration)
}

// RecordBatchPublish records a batch publish operation.
func RecordBatchPublish(stream, status string, batchSize int, duration float64) {
	PublishTotal.WithLabelValues(stream, status).Inc()
	PublishDuration.WithLabelValues(stream, status).Observe(duration)
	BatchSize.WithLabelValues(stream).Observe(float64(batchSize))
}

// RecordError records an error.
func RecordError(operation, errorType string) {
	ErrorsTotal.WithLabelValues(operation, errorType).Inc()
}

// SetRedisConnected sets Redis connection status to connected.
func SetRedisConnected() {
	RedisConnectionStatus.Set(1)
}

// SetRedisDisconnected sets Redis connection status to disconnected.
func SetRedisDisconnected() {
	RedisConnectionStatus.Set(0)
}

// SetDLQStreamLength sets the current entry count for a dead-letter stream.
func SetDLQStreamLength(stream string, length int64) {
	DLQStreamLength.WithLabelValues(stream).Set(float64(length))
}

// SetConsumerGroupPending sets how many events a group has yet to acknowledge.
func SetConsumerGroupPending(stream, group string, pending int64) {
	ConsumerGroupPending.WithLabelValues(stream, group).Set(float64(pending))
}

// DeleteConsumerGroupPending removes the pending gauge for a group no longer reported.
func DeleteConsumerGroupPending(stream, group string) {
	ConsumerGroupPending.DeleteLabelValues(stream, group)
}

// SetStreamLastPublish sets the time of the newest event on a stream.
func SetStreamLastPublish(stream string, unixMilli int64) {
	StreamLastPublish.WithLabelValues(stream).Set(float64(unixMilli) / 1000)
}
