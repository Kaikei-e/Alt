package consumer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"pre-processor/domain"
)

type outageService struct {
	down   bool
	queued []string
}

func (s *outageService) SummarizeArticle(_ context.Context, articleID, _ string, _ domain.SummarizeOrigin) error {
	if s.down {
		return errors.New("alt-data-hub: connection refused")
	}
	s.queued = append(s.queued, articleID)
	return nil
}

// sweeper drives the shipped configuration over a virtual clock, one reclaim interval at a time.
type sweeper struct {
	*Consumer
	srv *miniredis.Miniredis
	now time.Time
}

func newSweeper(t *testing.T, svc SummarizeService) *sweeper {
	t.Helper()
	srv := miniredis.RunT(t)
	cfg := DefaultConfig()
	cfg.RedisURL = "redis://" + srv.Addr()
	cfg.Enabled = true

	log := slog.New(slog.DiscardHandler)
	c, err := NewConsumer(cfg, NewPreProcessorEventHandler(svc, log), log)
	require.NoError(t, err)
	t.Cleanup(c.Stop)
	require.NoError(t, c.ensureConsumerGroup(t.Context()))

	s := &sweeper{Consumer: c, srv: srv, now: time.Now()}
	srv.SetTime(s.now)
	return s
}

func (s *sweeper) publish(t *testing.T, eventType, payload string) {
	t.Helper()
	require.NoError(t, s.client.XAdd(t.Context(), &redis.XAddArgs{
		Stream: s.config.StreamKey,
		Values: map[string]any{"event_id": "evt", "event_type": eventType, "source": "test", "payload": payload},
	}).Err())
}

func (s *sweeper) sweep(t *testing.T) {
	t.Helper()
	s.now = s.now.Add(s.config.ClaimIdleTime)
	s.srv.SetTime(s.now)
	require.NoError(t, s.reclaimPending(t.Context()))
}

func (s *sweeper) deadLettered(t *testing.T) int64 {
	t.Helper()
	n, err := s.client.XLen(t.Context(), s.config.DLQStreamKey).Result()
	require.NoError(t, err)
	return n
}

func (s *sweeper) pending(t *testing.T) int64 {
	t.Helper()
	p, err := s.client.XPending(t.Context(), s.config.StreamKey, s.config.GroupName).Result()
	require.NoError(t, err)
	return p.Count
}

func TestConsumer_DownstreamOutageDeadLettersNothing(t *testing.T) {
	const articles = 20

	for _, outage := range []time.Duration{10 * time.Minute, 50 * time.Hour} {
		t.Run(outage.String(), func(t *testing.T) {
			svc := &outageService{down: true}
			s := newSweeper(t, svc)
			for i := range articles {
				s.publish(t, EventTypeArticleCreated, fmt.Sprintf(`{"article_id":"art-%d","title":"Title"}`, i))
			}
			for range articles / int(s.config.BatchSize) {
				require.NoError(t, s.readAndProcess(t.Context()))
			}

			for end := s.now.Add(outage); s.now.Before(end); {
				s.sweep(t)
			}
			svc.down = false
			s.sweep(t)

			assert.Len(t, svc.queued, articles, "every healthy event must be processed once the downstream is back")
			assert.Zero(t, s.deadLettered(t), "an outage must not dead-letter healthy events")
			assert.Zero(t, s.pending(t))
		})
	}
}

func TestConsumer_MalformedEventStillReachesDLQAfterFiveDeliveries(t *testing.T) {
	for name, event := range map[string]struct{ eventType, payload string }{
		"unreadable ArticleCreated":      {EventTypeArticleCreated, `{"article_id":"art-1"`},
		"unreadable SummarizeRequested":  {EventTypeSummarizeRequested, `[]`},
		"ArticleCreated without an id":   {EventTypeArticleCreated, `{"title":"Title"}`},
		"SummarizeRequested without id":  {EventTypeSummarizeRequested, `{"origin":"user"}`},
		"SummarizeRequested, bad origin": {EventTypeSummarizeRequested, `{"article_id":"art-1","origin":"nobody"}`},
	} {
		t.Run(name, func(t *testing.T) {
			svc := &outageService{}
			s := newSweeper(t, svc)
			s.publish(t, event.eventType, event.payload)
			require.NoError(t, s.readAndProcess(t.Context()))

			for range 4 {
				s.sweep(t)
			}
			assert.Zero(t, s.deadLettered(t), "five deliveries are still within the limit")

			s.sweep(t)
			assert.EqualValues(t, 1, s.deadLettered(t))
			assert.Zero(t, s.pending(t))
			assert.Empty(t, svc.queued)
		})
	}
}

func TestConsumer_DisabledDLQKeepsMalformedEventPending(t *testing.T) {
	s := newSweeper(t, &outageService{})
	s.config.MaxDeliveries = 0
	s.publish(t, EventTypeArticleCreated, `not json`)
	require.NoError(t, s.readAndProcess(t.Context()))

	for range 10 {
		s.sweep(t)
	}

	assert.Zero(t, s.deadLettered(t))
	assert.EqualValues(t, 1, s.pending(t))
}
