//go:build integration

package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"
	"time"

	"pre-processor/domain"
	"pre-processor/metrics"
	"pre-processor/repository"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// takeoverDB needs PRE_PROCESSOR_TEST_DATABASE_URL: a migrated pre-processor-db
// that nothing else uses. Packages sharing it must run with -p 1.
func takeoverDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("PRE_PROCESSOR_TEST_DATABASE_URL")
	require.NotEmpty(t, dsn, "PRE_PROCESSOR_TEST_DATABASE_URL must name a throwaway pre-processor-db")
	pool, err := pgxpool.New(t.Context(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	_, err = pool.Exec(t.Context(), `TRUNCATE summarize_job_queue, notification_outbox`)
	require.NoError(t, err)
	return pool
}

// summarizeFunc answers one summarization call.
type summarizeFunc func(ctx context.Context) (*domain.SummarizedContent, error)

type takeoverAPIRepo struct {
	repository.ExternalAPIRepository
	summarize summarizeFunc
}

func (r takeoverAPIRepo) SummarizeArticle(ctx context.Context, _ *domain.Article, _ string) (*domain.SummarizedContent, error) {
	return r.summarize(ctx)
}

type ownedArticleRepo struct {
	repository.ArticleRepository
}

func (ownedArticleRepo) FindByID(_ context.Context, articleID string) (*domain.Article, error) {
	return &domain.Article{
		ID:      articleID,
		UserID:  "11111111-2222-4333-8444-555555555555",
		Title:   "Example title",
		Content: "Example content",
	}, nil
}

type savedSummaries struct {
	repository.SummaryRepository
	texts []string
}

func (s *savedSummaries) Create(_ context.Context, summary *domain.ArticleSummary) error {
	s.texts = append(s.texts, summary.SummaryJapanese)
	return nil
}

func (s *savedSummaries) Exists(context.Context, string) (bool, error) { return false, nil }

func summaryOf(text string) summarizeFunc {
	return func(context.Context) (*domain.SummarizedContent, error) {
		return &domain.SummarizedContent{SummaryJapanese: text}, nil
	}
}

func failWith(err error) summarizeFunc {
	return func(context.Context) (*domain.SummarizedContent, error) { return nil, err }
}

func TestSummarizeQueueWorker_LateWorkerLeavesNewHoldersResult(t *testing.T) {
	for name, lateAnswer := range map[string]summarizeFunc{
		"late summary":       summaryOf("late summary"),
		"late too short":     failWith(domain.ErrContentTooShort),
		"late too long":      failWith(domain.ErrContentTooLong),
		"late model failure": failWith(errors.New("model failed")),
	} {
		t.Run(name, func(t *testing.T) {
			pool := takeoverDB(t)
			jobs := repository.NewSummarizeJobRepository(pool, slog.New(slog.DiscardHandler))
			saved := &savedSummaries{}
			newWorker := func(logger *slog.Logger, answer summarizeFunc) *SummarizeQueueWorker {
				return NewSummarizeQueueWorker(jobs, ownedArticleRepo{}, takeoverAPIRepo{summarize: answer}, saved, logger)
			}
			jobID, err := jobs.CreateJob(t.Context(), "article-1", domain.SummarizeOriginUser)
			require.NoError(t, err)

			var lateLog bytes.Buffer
			late := newWorker(slog.New(slog.NewTextHandler(&lateLog, nil)), func(ctx context.Context) (*domain.SummarizedContent, error) {
				_, err := pool.Exec(ctx, `UPDATE summarize_job_queue SET started_at = started_at - interval '1 hour'`)
				require.NoError(t, err)
				require.NoError(t, newWorker(slog.New(slog.DiscardHandler), summaryOf("new summary")).ProcessQueue(ctx, noRefill))
				return lateAnswer(ctx)
			})

			require.NoError(t, late.ProcessQueue(t.Context(), noRefill))

			assert.Equal(t, []string{"new summary"}, saved.texts, "only the current holder may save a summary")
			job, err := jobs.GetJob(t.Context(), jobID)
			require.NoError(t, err)
			assert.Equal(t, domain.SummarizeJobStatusCompleted, job.Status)
			if assert.NotNil(t, job.Summary) {
				assert.Equal(t, "new summary", *job.Summary)
			}
			var notifications int
			require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM notification_outbox`).Scan(&notifications))
			assert.Equal(t, 1, notifications)
			assert.Contains(t, lateLog.String(), "level=WARN msg=\"summarize job lease lost")
			assert.NotContains(t, lateLog.String(), "completed successfully")
		})
	}
}

type takeoverForwarder struct {
	forward func(ctx context.Context) error
	calls   int
}

func (f *takeoverForwarder) EnqueueNotification(ctx context.Context, _ domain.NotificationOutboxRow, _ time.Time) error {
	f.calls++
	return f.forward(ctx)
}

func TestNotificationRelay_LateRelayLeavesForwardedRow(t *testing.T) {
	for name, lateAttempts := range map[string]int{
		"late failure reschedules": 0,
		"late failure gives up":    relayMaxAttempts - 1,
	} {
		t.Run(name, func(t *testing.T) {
			pool := takeoverDB(t)
			_, err := pool.Exec(t.Context(), `
				INSERT INTO notification_outbox (dedupe_key, user_id, kind, payload, occurred_at, attempts)
				VALUES ('summary:1', $1, 'summary_ready', '{}', now(), $2)`, uuid.New(), lateAttempts)
			require.NoError(t, err)

			newRelay := func(relayName string, logger *slog.Logger, fwd NotificationForwarder) *NotificationRelay {
				relay, err := NewNotificationRelay(
					repository.NewNotificationOutboxRepository(pool, logger), fwd, metrics.NewOutboxRelayMetrics(), relayName, logger)
				require.NoError(t, err)
				relay.jitter = func(time.Duration) time.Duration { return 0 }
				return relay
			}

			holder := &takeoverForwarder{forward: func(context.Context) error { return nil }}
			holderRelay := newRelay("relay-b", slog.New(slog.DiscardHandler), holder)
			var lateLog bytes.Buffer
			late := &takeoverForwarder{forward: func(ctx context.Context) error {
				_, err := pool.Exec(ctx, `UPDATE notification_outbox SET next_attempt_at = clock_timestamp()`)
				require.NoError(t, err)
				require.NoError(t, holderRelay.Tick(ctx))
				return errors.New("timed out")
			}}

			require.NoError(t, newRelay("relay-a", slog.New(slog.NewTextHandler(&lateLog, nil)), late).Tick(t.Context()))
			require.NoError(t, holderRelay.Tick(t.Context()))

			assert.Equal(t, 1, holder.calls, "a forwarded notification must not be sent again")
			var state string
			require.NoError(t, pool.QueryRow(t.Context(), `SELECT state FROM notification_outbox`).Scan(&state))
			assert.Equal(t, "forwarded", state)
			assert.Contains(t, lateLog.String(), "level=WARN msg=\"notification lease lost")
		})
	}
}
