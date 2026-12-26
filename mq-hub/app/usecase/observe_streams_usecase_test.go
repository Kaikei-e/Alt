package usecase

import (
	"context"
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mq-hub/domain"
	"mq-hub/metrics"
)

type stubStreamInfoReader struct {
	info map[domain.StreamKey]*domain.StreamInfo
	err  map[domain.StreamKey]error
}

func (s *stubStreamInfoReader) GetStreamInfo(_ context.Context, stream domain.StreamKey) (*domain.StreamInfo, error) {
	if err := s.err[stream]; err != nil {
		return nil, err
	}
	if info := s.info[stream]; info != nil {
		return info, nil
	}
	return &domain.StreamInfo{}, nil
}

func readPendingGauge(t *testing.T, stream, group string) (float64, bool) {
	t.Helper()
	mfs, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, mf := range mfs {
		if mf.GetName() != "mqhub_consumer_group_pending" {
			continue
		}
		for _, m := range mf.GetMetric() {
			var gotStream, gotGroup string
			for _, lp := range m.GetLabel() {
				switch lp.GetName() {
				case "stream":
					gotStream = lp.GetValue()
				case "group":
					gotGroup = lp.GetValue()
				}
			}
			if gotStream == stream && gotGroup == group {
				return m.GetGauge().GetValue(), true
			}
		}
	}
	return 0, false
}

func TestObserveStreamsUsecase_RemovesStaleGroups(t *testing.T) {
	articles := domain.StreamKeyArticles.String()
	tags := domain.StreamKeyTags.String()

	t.Run("drops groups absent from the current observation", func(t *testing.T) {
		t.Cleanup(func() {
			metrics.ConsumerGroupPending.DeleteLabelValues(articles, "removed-group")
			metrics.ConsumerGroupPending.DeleteLabelValues(articles, "kept-group")
			metrics.ConsumerGroupPending.DeleteLabelValues(tags, "tags-group")
		})

		reader := &stubStreamInfoReader{
			info: map[domain.StreamKey]*domain.StreamInfo{
				domain.StreamKeyArticles: {
					LastEntryID: "1762900000000-0",
					Groups: []domain.ConsumerGroupInfo{
						{Name: "removed-group", Pending: 5},
						{Name: "kept-group", Pending: 2},
					},
				},
				domain.StreamKeyTags: {
					LastEntryID: "1762900000000-0",
					Groups: []domain.ConsumerGroupInfo{
						{Name: "tags-group", Pending: 3},
					},
				},
			},
		}

		uc := NewObserveStreamsUsecase(reader)
		require.NoError(t, uc.Execute(context.Background()))

		val, ok := readPendingGauge(t, articles, "removed-group")
		require.True(t, ok)
		assert.InDelta(t, 5, val, 0)

		reader.info[domain.StreamKeyArticles] = &domain.StreamInfo{
			LastEntryID: "1762900000001-0",
			Groups: []domain.ConsumerGroupInfo{
				{Name: "kept-group", Pending: 0},
			},
		}
		reader.info[domain.StreamKeyTags] = &domain.StreamInfo{
			LastEntryID: "1762900000001-0",
		}

		require.NoError(t, uc.Execute(context.Background()))

		_, ok = readPendingGauge(t, articles, "removed-group")
		assert.False(t, ok)

		val, ok = readPendingGauge(t, articles, "kept-group")
		require.True(t, ok)
		assert.Zero(t, val)

		_, ok = readPendingGauge(t, tags, "tags-group")
		assert.False(t, ok)
	})

	t.Run("preserves values on GetStreamInfo failure", func(t *testing.T) {
		t.Cleanup(func() {
			metrics.ConsumerGroupPending.DeleteLabelValues(articles, "fail-read-group")
			metrics.ConsumerGroupPending.DeleteLabelValues(tags, "other-stream-group")
		})

		reader := &stubStreamInfoReader{
			info: map[domain.StreamKey]*domain.StreamInfo{
				domain.StreamKeyArticles: {
					Groups: []domain.ConsumerGroupInfo{
						{Name: "fail-read-group", Pending: 4},
					},
				},
				domain.StreamKeyTags: {
					Groups: []domain.ConsumerGroupInfo{
						{Name: "other-stream-group", Pending: 6},
					},
				},
			},
		}

		uc := NewObserveStreamsUsecase(reader)
		require.NoError(t, uc.Execute(context.Background()))

		reader.err = map[domain.StreamKey]error{
			domain.StreamKeyArticles: errors.New("redis unavailable"),
		}
		reader.info[domain.StreamKeyTags] = &domain.StreamInfo{}

		require.Error(t, uc.Execute(context.Background()))

		val, ok := readPendingGauge(t, articles, "fail-read-group")
		require.True(t, ok)
		assert.InDelta(t, 4, val, 0)

		_, ok = readPendingGauge(t, tags, "other-stream-group")
		assert.False(t, ok)

		reader.err = nil
		reader.info[domain.StreamKeyArticles] = &domain.StreamInfo{}
		require.NoError(t, uc.Execute(context.Background()))

		_, ok = readPendingGauge(t, articles, "fail-read-group")
		assert.False(t, ok)
	})

	t.Run("preserves values on LastPublishMilli failure", func(t *testing.T) {
		t.Cleanup(func() {
			metrics.ConsumerGroupPending.DeleteLabelValues(articles, "bad-id-group")
		})

		reader := &stubStreamInfoReader{
			info: map[domain.StreamKey]*domain.StreamInfo{
				domain.StreamKeyArticles: {
					LastEntryID: "1762900000000-0",
					Groups: []domain.ConsumerGroupInfo{
						{Name: "bad-id-group", Pending: 7},
					},
				},
			},
		}

		uc := NewObserveStreamsUsecase(reader)
		require.NoError(t, uc.Execute(context.Background()))

		reader.info[domain.StreamKeyArticles] = &domain.StreamInfo{
			LastEntryID: "not-a-stream-id",
		}

		require.Error(t, uc.Execute(context.Background()))

		val, ok := readPendingGauge(t, articles, "bad-id-group")
		require.True(t, ok)
		assert.InDelta(t, 7, val, 0)
	})
}
