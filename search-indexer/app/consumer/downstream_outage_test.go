package consumer

import (
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/ikawaha/kagome/v2/tokenizer"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"search-indexer/domain"
	"search-indexer/usecase"
)

// sweeper drives the shipped configuration over a virtual clock, one reclaim interval at a time.
type sweeper struct {
	*Consumer
	index *IndexEventHandler
	srv   *miniredis.Miniredis
	now   time.Time
}

func newSweeper(t *testing.T, repo *mockArticleRepo, engine *mockSearchEngine) *sweeper {
	t.Helper()
	srv := miniredis.RunT(t)
	cfg := DefaultConfig()
	cfg.RedisURL = "redis://" + srv.Addr()
	cfg.Enabled = true

	log := slog.New(slog.DiscardHandler)
	h := NewIndexEventHandler(usecase.NewIndexArticlesUsecase(repo, engine, (*tokenizer.Tokenizer)(nil)), log)
	c, err := NewConsumer(cfg, h, log)
	require.NoError(t, err)
	t.Cleanup(func() {
		h.Stop()
		c.Stop()
	})
	require.NoError(t, ProvisionConsumerGroup(t.Context(), c.client, cfg.StreamKey, cfg.GroupName))

	s := &sweeper{Consumer: c, index: h, srv: srv, now: time.Now()}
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

func (s *sweeper) firstRead(t *testing.T) {
	t.Helper()
	require.NoError(t, s.readAndProcess(t.Context()))
	s.index.flush(t.Context())
}

func (s *sweeper) sweep(t *testing.T) {
	t.Helper()
	s.now = s.now.Add(s.config.ReaperInterval)
	s.srv.SetTime(s.now)
	require.NoError(t, s.reclaimPending(t.Context()))
	s.index.flush(t.Context())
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

	for name, setDown := range map[string]func(*mockArticleRepo, *mockSearchEngine, error){
		"alt-data-hub": func(r *mockArticleRepo, _ *mockSearchEngine, err error) { r.err = err },
		"meilisearch":  func(_ *mockArticleRepo, e *mockSearchEngine, err error) { e.err = err },
	} {
		for _, outage := range []time.Duration{10 * time.Minute, 50 * time.Hour} {
			t.Run(name+" "+outage.String(), func(t *testing.T) {
				repo := &mockArticleRepo{articles: map[string]*domain.Article{}}
				engine := &mockSearchEngine{}
				s := newSweeper(t, repo, engine)
				for i := range articles {
					id := fmt.Sprintf("art-%d", i)
					article, err := domain.NewArticle(id, "Title", "Content", nil, time.Now(), "user")
					require.NoError(t, err)
					repo.articles[id] = article
					s.publish(t, "ArticleCreated", fmt.Sprintf(`{"article_id":%q}`, id))
				}

				setDown(repo, engine, errors.New("connection refused"))
				s.firstRead(t)
				for end := s.now.Add(outage); s.now.Before(end); {
					s.sweep(t)
				}
				setDown(repo, engine, nil)
				s.sweep(t)

				assert.Len(t, engine.indexedDocs, articles, "every healthy event must be indexed once the downstream is back")
				assert.Zero(t, s.deadLettered(t), "an outage must not dead-letter healthy events")
				assert.Zero(t, s.pending(t))
			})
		}
	}
}

func TestConsumer_MalformedEventStillReachesDLQAfterFiveDeliveries(t *testing.T) {
	for name, payload := range map[string]string{
		"unreadable payload": `{"article_id":"art-1"`,
		"no article id":      `{"title":"Title"}`,
	} {
		t.Run(name, func(t *testing.T) {
			engine := &mockSearchEngine{}
			s := newSweeper(t, &mockArticleRepo{}, engine)
			s.publish(t, "ArticleCreated", payload)
			s.firstRead(t)

			for range 4 {
				s.sweep(t)
			}
			assert.Zero(t, s.deadLettered(t), "five deliveries are still within the limit")

			s.sweep(t)
			assert.EqualValues(t, 1, s.deadLettered(t))
			assert.Zero(t, s.pending(t))
			assert.Empty(t, engine.indexedDocs)
		})
	}
}

func TestConsumer_DisabledDLQKeepsMalformedEventPending(t *testing.T) {
	s := newSweeper(t, &mockArticleRepo{}, &mockSearchEngine{})
	s.config.MaxDeliveries = 0
	s.publish(t, "ArticleCreated", `not json`)
	s.firstRead(t)

	for range 10 {
		s.sweep(t)
	}

	assert.Zero(t, s.deadLettered(t))
	assert.EqualValues(t, 1, s.pending(t))
}
