//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"testing"
	"time"

	"pre-processor/domain"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// leaseDB needs PRE_PROCESSOR_TEST_DATABASE_URL: a migrated pre-processor-db
// that nothing else uses. Both queues are emptied before every test, so
// packages sharing the database must run with -p 1.
func leaseDB(t *testing.T) *pgxpool.Pool {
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

func rowState(t *testing.T, pool *pgxpool.Pool, query string, args ...any) string {
	t.Helper()
	var state []byte
	require.NoError(t, pool.QueryRow(t.Context(), query, args...).Scan(&state))
	require.True(t, json.Valid(state))
	return string(state)
}

func dequeueOne(t *testing.T, repo SummarizeJobRepository) *domain.SummarizeJob {
	t.Helper()
	jobs, err := repo.DequeueJobs(t.Context(), 1)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	return jobs[0]
}

// summarizeWrites is every way a worker can end its hold on a job.
var summarizeWrites = map[string]func(context.Context, SummarizeJobRepository, *domain.SummarizeJob) error{
	"complete": func(ctx context.Context, repo SummarizeJobRepository, job *domain.SummarizeJob) error {
		return repo.UpdateJobStatus(ctx, job.JobID.String(), domain.SummarizeJobStatusCompleted, "late summary", "")
	},
	"complete with notification": func(ctx context.Context, repo SummarizeJobRepository, job *domain.SummarizeJob) error {
		return repo.CompleteJobWithNotification(ctx, job.JobID.String(), "late summary", uuid.NewString(), job.ArticleID)
	},
	"fail": func(ctx context.Context, repo SummarizeJobRepository, job *domain.SummarizeJob) error {
		return repo.UpdateJobStatus(ctx, job.JobID.String(), domain.SummarizeJobStatusFailed, "", "late failure")
	},
	"dead letter": func(ctx context.Context, repo SummarizeJobRepository, job *domain.SummarizeJob) error {
		return repo.UpdateJobStatus(ctx, job.JobID.String(), domain.SummarizeJobStatusDeadLetter, "", "late failure")
	},
	"release": func(ctx context.Context, repo SummarizeJobRepository, job *domain.SummarizeJob) error {
		return repo.UpdateJobStatus(ctx, job.JobID.String(), domain.SummarizeJobStatusPending, "", "")
	},
}

func TestSummarizeJobLease_LateWorkerCannotOverwriteNewHolder(t *testing.T) {
	for name, lateWrite := range summarizeWrites {
		for _, newHolderDone := range []bool{false, true} {
			title := name + " while the new holder is still working"
			if newHolderDone {
				title = name + " after the new holder finished"
			}
			t.Run(title, func(t *testing.T) {
				pool := leaseDB(t)
				repo := NewSummarizeJobRepository(pool, slog.New(slog.DiscardHandler))

				jobID, err := repo.CreateJob(t.Context(), "article-1", domain.SummarizeOriginSystem)
				require.NoError(t, err)
				late := dequeueOne(t, repo)

				_, err = pool.Exec(t.Context(), `UPDATE summarize_job_queue SET started_at = started_at - interval '1 hour'`)
				require.NoError(t, err)
				recovered, err := repo.RecoverStuckJobs(t.Context())
				require.NoError(t, err)
				require.EqualValues(t, 1, recovered)
				holder := dequeueOne(t, repo)
				require.Equal(t, jobID, holder.JobID.String())

				if newHolderDone {
					require.NoError(t, repo.UpdateJobStatus(t.Context(), holder.JobID.String(), domain.SummarizeJobStatusCompleted, "new summary", ""))
				}
				const snapshot = `SELECT to_jsonb(q) FROM summarize_job_queue q WHERE job_id = $1`
				before := rowState(t, pool, snapshot, jobID)

				err = lateWrite(t.Context(), repo, late)

				assert.Error(t, err)
				assert.JSONEq(t, before, rowState(t, pool, snapshot, jobID))
				var notifications int
				require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM notification_outbox`).Scan(&notifications))
				assert.Zero(t, notifications, "a worker that lost the job must not announce it")
			})
		}
	}
}

func TestSummarizeJobLease_CurrentHolderStillWrites(t *testing.T) {
	want := map[string]domain.SummarizeJobStatus{
		"complete":                   domain.SummarizeJobStatusCompleted,
		"complete with notification": domain.SummarizeJobStatusCompleted,
		"fail":                       domain.SummarizeJobStatusPending,
		"dead letter":                domain.SummarizeJobStatusDeadLetter,
		"release":                    domain.SummarizeJobStatusPending,
	}
	for name, write := range summarizeWrites {
		t.Run(name, func(t *testing.T) {
			pool := leaseDB(t)
			repo := NewSummarizeJobRepository(pool, slog.New(slog.DiscardHandler))
			jobID, err := repo.CreateJob(t.Context(), "article-1", domain.SummarizeOriginSystem)
			require.NoError(t, err)

			require.NoError(t, write(t.Context(), repo, dequeueOne(t, repo)))

			job, err := repo.GetJob(t.Context(), jobID)
			require.NoError(t, err)
			assert.Equal(t, want[name], job.Status)
		})
	}
}

func TestRecoverStuckJobs_WaitsOutTheSlowestModelCall(t *testing.T) {
	for age, want := range map[time.Duration]domain.SummarizeJobStatus{
		11 * time.Minute: domain.SummarizeJobStatusRunning,
		14 * time.Minute: domain.SummarizeJobStatusRunning,
		16 * time.Minute: domain.SummarizeJobStatusPending,
	} {
		t.Run(age.String(), func(t *testing.T) {
			pool := leaseDB(t)
			repo := NewSummarizeJobRepository(pool, slog.New(slog.DiscardHandler))
			jobID, err := repo.CreateJob(t.Context(), "article-1", domain.SummarizeOriginSystem)
			require.NoError(t, err)
			dequeueOne(t, repo)
			_, err = pool.Exec(t.Context(), `UPDATE summarize_job_queue SET started_at = now() - make_interval(secs => $1)`, age.Seconds())
			require.NoError(t, err)

			_, err = repo.RecoverStuckJobs(t.Context())
			require.NoError(t, err)

			job, err := repo.GetJob(t.Context(), jobID)
			require.NoError(t, err)
			assert.Equal(t, want, job.Status)
		})
	}
}

// outboxWrites is every way a relay can end its hold on a notification, keyed
// by the state it leaves behind.
var outboxWrites = map[string]func(context.Context, NotificationOutboxRepository, domain.NotificationOutboxRow) error{
	"forwarded": func(ctx context.Context, repo NotificationOutboxRepository, row domain.NotificationOutboxRow) error {
		return repo.MarkForwarded(ctx, row.ID)
	},
	"pending": func(ctx context.Context, repo NotificationOutboxRepository, row domain.NotificationOutboxRow) error {
		return repo.MarkAttemptFailed(ctx, row.ID, time.Minute, "late failure")
	},
	"dead": func(ctx context.Context, repo NotificationOutboxRepository, row domain.NotificationOutboxRow) error {
		return repo.MarkDead(ctx, row.ID, "late failure")
	},
}

func claimOne(t *testing.T, repo NotificationOutboxRepository, relay string) domain.NotificationOutboxRow {
	t.Helper()
	rows, err := repo.ClaimBatch(t.Context(), relay, 1, 2*time.Minute)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	return rows[0]
}

func seedNotification(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `
		INSERT INTO notification_outbox (dedupe_key, user_id, kind, payload, occurred_at)
		VALUES ('summary:1', $1, 'summary_ready', '{}', now())`, uuid.New())
	require.NoError(t, err)
}

func TestNotificationOutboxLease_LateRelayCannotOverwriteNewHolder(t *testing.T) {
	for name, lateWrite := range outboxWrites {
		for _, newHolderDone := range []bool{false, true} {
			title := name + " while the new holder is still forwarding"
			if newHolderDone {
				title = name + " after the new holder forwarded"
			}
			t.Run(title, func(t *testing.T) {
				pool := leaseDB(t)
				repo := NewNotificationOutboxRepository(pool, slog.New(slog.DiscardHandler))
				seedNotification(t, pool)
				late := claimOne(t, repo, "relay-a")

				_, err := pool.Exec(t.Context(), `UPDATE notification_outbox SET next_attempt_at = clock_timestamp() - interval '1 second'`)
				require.NoError(t, err)
				holder := claimOne(t, repo, "relay-b")
				if newHolderDone {
					require.NoError(t, repo.MarkForwarded(t.Context(), holder.ID))
				}
				const snapshot = `SELECT to_jsonb(o) FROM notification_outbox o`
				before := rowState(t, pool, snapshot)

				err = lateWrite(t.Context(), repo, late)

				assert.Error(t, err)
				assert.JSONEq(t, before, rowState(t, pool, snapshot))
			})
		}
	}
}

func TestNotificationOutboxLease_CurrentHolderStillWrites(t *testing.T) {
	for want, write := range outboxWrites {
		t.Run(want, func(t *testing.T) {
			pool := leaseDB(t)
			repo := NewNotificationOutboxRepository(pool, slog.New(slog.DiscardHandler))
			seedNotification(t, pool)

			require.NoError(t, write(t.Context(), repo, claimOne(t, repo, "relay-a")))

			var state string
			require.NoError(t, pool.QueryRow(t.Context(), `SELECT state FROM notification_outbox`).Scan(&state))
			assert.Equal(t, want, state)
		})
	}
}
