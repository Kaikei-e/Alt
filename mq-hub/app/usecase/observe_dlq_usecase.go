package usecase

import (
	"context"
	"errors"
	"fmt"

	"mq-hub/domain"
	"mq-hub/metrics"
	"mq-hub/port"
)

// ObserveDLQReport summarizes one DLQ observation pass.
type ObserveDLQReport struct {
	PerStream map[domain.StreamKey]int64
}

// ObserveDLQUsecase exports entry counts for canonical dead-letter streams.
type ObserveDLQUsecase struct {
	reader port.StreamLengthReader
}

// NewObserveDLQUsecase creates a new ObserveDLQUsecase.
func NewObserveDLQUsecase(reader port.StreamLengthReader) *ObserveDLQUsecase {
	return &ObserveDLQUsecase{reader: reader}
}

// Execute observes all DLQ streams, keeping prior gauges on per-stream errors.
func (u *ObserveDLQUsecase) Execute(ctx context.Context) (ObserveDLQReport, error) {
	report := ObserveDLQReport{PerStream: make(map[domain.StreamKey]int64)}

	var failures []error
	for _, stream := range domain.DLQStreamKeys() {
		length, err := u.reader.StreamLength(ctx, stream)
		if err != nil {
			metrics.RecordError("observe_dlq", "redis_error")
			failures = append(failures, fmt.Errorf("observe dlq %s: %w", stream, err))
			continue
		}
		metrics.SetDLQStreamLength(stream.String(), length)
		report.PerStream[stream] = length
	}

	return report, errors.Join(failures...)
}
