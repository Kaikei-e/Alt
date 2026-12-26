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
	groups map[domain.StreamKey]map[string]struct{}
}

// NewObserveStreamsUsecase creates a new ObserveStreamsUsecase.
func NewObserveStreamsUsecase(reader port.StreamInfoReader) *ObserveStreamsUsecase {
	return &ObserveStreamsUsecase{
		reader: reader,
		groups: make(map[domain.StreamKey]map[string]struct{}),
	}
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
		current := make(map[string]struct{}, len(info.Groups))
		for _, group := range info.Groups {
			current[group.Name] = struct{}{}
			metrics.SetConsumerGroupPending(stream.String(), group.Name, group.Pending)
		}
		for group := range u.groups[stream] {
			if _, ok := current[group]; !ok {
				metrics.DeleteConsumerGroupPending(stream.String(), group)
			}
		}
		u.groups[stream] = current
	}
	return errors.Join(failures...)
}
