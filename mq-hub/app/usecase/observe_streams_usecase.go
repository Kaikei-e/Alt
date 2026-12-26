package usecase

import (
	"context"
	"errors"
	"fmt"

	"mq-hub/domain"
	"mq-hub/metrics"
	"mq-hub/port"
)

// ObserveStreamsUsecase exports when each live stream last received an event and what its consumer groups have yet to finish.
type ObserveStreamsUsecase struct {
	reader port.StreamInfoReader
}

// NewObserveStreamsUsecase creates a new ObserveStreamsUsecase.
func NewObserveStreamsUsecase(reader port.StreamInfoReader) *ObserveStreamsUsecase {
	return &ObserveStreamsUsecase{reader: reader}
}

// Execute observes all live streams, keeping prior gauges on per-stream errors.
func (u *ObserveStreamsUsecase) Execute(ctx context.Context) error {
	var failures []error
	for _, stream := range domain.LiveStreamKeys() {
		info, err := u.reader.GetStreamInfo(ctx, stream)
		if err != nil {
			metrics.RecordError("observe_streams", "redis_error")
			failures = append(failures, fmt.Errorf("observe stream %s: %w", stream, err))
			continue
		}
		published, err := info.LastPublishMilli()
		if err != nil {
			failures = append(failures, fmt.Errorf("observe stream %s: %w", stream, err))
			continue
		}
		metrics.SetStreamLastPublish(stream.String(), published)
		for _, group := range info.Groups {
			metrics.SetConsumerGroupPending(stream.String(), group.Name, group.Pending)
		}
	}
	return errors.Join(failures...)
}
