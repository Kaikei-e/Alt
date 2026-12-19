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

// ObserveDLQUsecase polls the entry count of each canonical dead-letter stream
// and exports it via mqhub_dlq_stream_length{stream}.
type ObserveDLQUsecase struct {
	reader port.StreamLengthReader
}

// NewObserveDLQUsecase creates a new ObserveDLQUsecase.
func NewObserveDLQUsecase(reader port.StreamLengthReader) *ObserveDLQUsecase {
	return &ObserveDLQUsecase{reader: reader}
}

// Execute queries every canonical DLQ stream, continuing past individual
// failures so one unreachable stream does not blind the others. On error, the
// prior gauge value for that stream is preserved and an observe_dlq error
// counter is incremented.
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
