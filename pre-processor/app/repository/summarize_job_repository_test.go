package repository

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"pre-processor/domain"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newMockJobRepo returns a summarizeJobRepository backed by a pgxmock pool
// instead of a real *pgxpool.Pool, so tests below can assert on the actual
// SQL text and argument bindings the repository sends — not just the
// nil-db/empty-articleID early returns, which never reach the query at all.
func newMockJobRepo(t *testing.T) (*summarizeJobRepository, pgxmock.PgxPoolIface) {
	t.Helper()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	t.Cleanup(mock.Close)
	return &summarizeJobRepository{db: mock, logger: testSummarizeJobLogger()}, mock
}

func dequeuedJob() *domain.SummarizeJob {
	startedAt := time.Date(2026, 8, 8, 9, 0, 0, 0, time.UTC)
	return &domain.SummarizeJob{JobID: uuid.New(), ArticleID: "article-1", StartedAt: &startedAt}
}

func testSummarizeJobLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelError, // Only errors in tests
	}))
}

func TestSummarizeJobRepository_InterfaceCompliance(t *testing.T) {
	t.Run("should implement SummarizeJobRepository interface", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		assert.NotNil(t, repo)
	})
}

func TestSummarizeJobRepository_CreateJob(t *testing.T) {
	t.Run("should handle nil database gracefully", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		jobID, err := repo.CreateJob(context.Background(), "test-article-id", domain.SummarizeOriginSystem)

		require.Error(t, err)
		assert.Empty(t, jobID)
	})

	t.Run("should reject empty article ID", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		jobID, err := repo.CreateJob(context.Background(), "", domain.SummarizeOriginSystem)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "article ID cannot be empty")
		assert.Empty(t, jobID)
	})

	t.Run("should reject empty or invalid origin without touching database", func(t *testing.T) {
		for _, invalid := range []domain.SummarizeOrigin{"", "unknown", "USER"} {
			repo, mock := newMockJobRepo(t)

			jobID, err := repo.CreateJob(context.Background(), "test-article-id", invalid)

			require.ErrorIs(t, err, domain.ErrInvalidSummarizeOrigin, "origin %q", invalid)
			assert.Empty(t, jobID)
			require.NoError(t, mock.ExpectationsWereMet())
		}
	})

	t.Run("writes explicit origin into summarize_job_queue", func(t *testing.T) {
		for _, origin := range []domain.SummarizeOrigin{domain.SummarizeOriginUser, domain.SummarizeOriginSystem} {
			repo, mock := newMockJobRepo(t)
			expectedJobID := uuid.New()

			mock.ExpectBegin()
			mock.ExpectExec(`SELECT pg_advisory_xact_lock\(hashtext\(\$1\)::bigint\)`).
				WithArgs("article-origin").
				WillReturnResult(pgxmock.NewResult("SELECT", 1))
			mock.ExpectQuery(`INSERT INTO summarize_job_queue \(article_id, status, origin\)\s+SELECT \$1, 'pending', \$2`).
				WithArgs("article-origin", string(origin)).
				WillReturnRows(pgxmock.NewRows([]string{"job_id"}).AddRow(expectedJobID))
			mock.ExpectCommit()

			jobID, err := repo.CreateJob(context.Background(), "article-origin", origin)

			require.NoError(t, err)
			assert.Equal(t, expectedJobID.String(), jobID)
			require.NoError(t, mock.ExpectationsWereMet())
		}
	})
}

func TestSummarizeJobRepository_CreateJob_ReaderTakesOverWaitingSystemJob(t *testing.T) {
	expectDuplicate := func(mock pgxmock.PgxPoolIface, origin domain.SummarizeOrigin) {
		mock.ExpectBegin()
		mock.ExpectExec(`SELECT pg_advisory_xact_lock`).WithArgs("article-1").WillReturnResult(pgxmock.NewResult("SELECT", 1))
		mock.ExpectQuery(`INSERT INTO summarize_job_queue`).WithArgs("article-1", string(origin)).WillReturnError(pgx.ErrNoRows)
	}

	t.Run("user request marks the waiting job as asked by the reader", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)
		expectDuplicate(mock, domain.SummarizeOriginUser)
		mock.ExpectExec(`UPDATE summarize_job_queue\s+SET origin = 'user'\s+WHERE article_id = \$1\s+AND status = 'pending'\s+AND origin = 'system'`).
			WithArgs("article-1").
			WillReturnResult(pgxmock.NewResult("UPDATE", 1))
		mock.ExpectCommit()

		jobID, err := repo.CreateJob(context.Background(), "article-1", domain.SummarizeOriginUser)

		require.NoError(t, err)
		assert.Empty(t, jobID)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("system request leaves the waiting job alone", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)
		expectDuplicate(mock, domain.SummarizeOriginSystem)
		mock.ExpectCommit()

		_, err := repo.CreateJob(context.Background(), "article-1", domain.SummarizeOriginSystem)

		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestSummarizeJobRepository_HasRecentSuccessfulJob(t *testing.T) {
	t.Run("should handle nil database gracefully", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		exists, err := repo.HasRecentSuccessfulJob(context.Background(), "test-article-id", time.Now().Add(-time.Hour))

		require.Error(t, err)
		assert.False(t, exists)
	})

	t.Run("should reject empty article ID", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		exists, err := repo.HasRecentSuccessfulJob(context.Background(), "", time.Now().Add(-time.Hour))

		require.Error(t, err)
		assert.Contains(t, err.Error(), "article ID cannot be empty")
		assert.False(t, exists)
	})
}

func TestSummarizeJobRepository_HasInFlightJob(t *testing.T) {
	t.Run("should handle nil database gracefully", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		exists, err := repo.HasInFlightJob(context.Background(), "test-article-id", time.Now().Add(-10*time.Minute))

		require.Error(t, err)
		assert.False(t, exists)
	})

	t.Run("should reject empty article ID", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		exists, err := repo.HasInFlightJob(context.Background(), "", time.Now().Add(-10*time.Minute))

		require.Error(t, err)
		assert.Contains(t, err.Error(), "article ID cannot be empty")
		assert.False(t, exists)
	})

	// Note: Integration tests should verify:
	// - Pending jobs within the window are reported as in-flight
	// - Running jobs within the window are reported as in-flight
	// - Jobs whose updated_at is older than the window are excluded (stale)
	// - Jobs for other article_ids are excluded
	// - Completed / failed / dead_letter jobs are excluded
}

func TestSummarizeJobRepository_HasDeadLetterJob(t *testing.T) {
	t.Run("should handle nil database gracefully", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		exists, err := repo.HasDeadLetterJob(context.Background(), "test-article-id")

		require.Error(t, err)
		assert.False(t, exists)
	})

	t.Run("should reject empty article ID", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		exists, err := repo.HasDeadLetterJob(context.Background(), "")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "article ID cannot be empty")
		assert.False(t, exists)
	})

	// hasDeadLetterJobQueryPattern pins the query shape that makes
	// HasDeadLetterJob look at the article's MOST RECENT job row rather than
	// "any row ever" (see the method's doc comment): a stale dead_letter row
	// from an earlier attempt must not out-vote a later row that shows the
	// article moved on (e.g. after InvalidateCompletedJobSummary). Losing the
	// ORDER BY ... LIMIT 1 shape silently reintroduces exactly that bug.
	const hasDeadLetterJobQueryPattern = `SELECT status FROM summarize_job_queue WHERE article_id = \$1 ORDER BY created_at DESC, id DESC LIMIT 1`

	t.Run("reports true when the most recent job row is dead_letter", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)

		mock.ExpectQuery(hasDeadLetterJobQueryPattern).
			WithArgs("article-dead").
			WillReturnRows(pgxmock.NewRows([]string{"status"}).AddRow(string(domain.SummarizeJobStatusDeadLetter)))

		exists, err := repo.HasDeadLetterJob(context.Background(), "article-dead")

		require.NoError(t, err)
		assert.True(t, exists)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("reports false when the most recent job row is a later, non-dead_letter status", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)

		// Simulates a stale dead_letter row existing in history while the
		// LATEST row (what the query returns) is 'completed' — e.g. quality
		// check invalidated its summary via InvalidateCompletedJobSummary.
		// The guard must not block re-enqueue in this case.
		mock.ExpectQuery(hasDeadLetterJobQueryPattern).
			WithArgs("article-recovered").
			WillReturnRows(pgxmock.NewRows([]string{"status"}).AddRow(string(domain.SummarizeJobStatusCompleted)))

		exists, err := repo.HasDeadLetterJob(context.Background(), "article-recovered")

		require.NoError(t, err)
		assert.False(t, exists)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("reports false without error when the article has no job rows", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)

		mock.ExpectQuery(hasDeadLetterJobQueryPattern).
			WithArgs("article-unseen").
			WillReturnRows(pgxmock.NewRows([]string{"status"}))

		exists, err := repo.HasDeadLetterJob(context.Background(), "article-unseen")

		require.NoError(t, err)
		assert.False(t, exists)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestSummarizeJobRepository_HasRecentFailedJob(t *testing.T) {
	t.Run("should handle nil database gracefully", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		exists, err := repo.HasRecentFailedJob(context.Background(), "test-article-id", time.Now().Add(-time.Hour))

		require.Error(t, err)
		assert.False(t, exists)
	})

	t.Run("should reject empty article ID", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		exists, err := repo.HasRecentFailedJob(context.Background(), "", time.Now().Add(-time.Hour))

		require.Error(t, err)
		assert.Contains(t, err.Error(), "article ID cannot be empty")
		assert.False(t, exists)
	})

	// hasRecentFailedJobQueryPattern pins that the predicate targets the
	// 'failed' status specifically. HasDeadLetterJob and HasRecentFailedJob
	// must classify jobs into disjoint buckets — dead_letter permanent,
	// failed time-bounded — so this predicate silently matching the wrong
	// status would either let a permanently-blocked article slip past (if
	// it matched dead_letter too) or block an article that never failed.
	const hasRecentFailedJobQueryPattern = `status = 'failed'\s+AND completed_at >= \$2`

	t.Run("reports true when a failed job within the window exists", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)
		since := time.Now().Add(-time.Hour)

		mock.ExpectQuery(hasRecentFailedJobQueryPattern).
			WithArgs("article-failed", since).
			WillReturnRows(pgxmock.NewRows([]string{"exists"}).AddRow(true))

		exists, err := repo.HasRecentFailedJob(context.Background(), "article-failed", since)

		require.NoError(t, err)
		assert.True(t, exists)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("reports false when no failed job is within the window", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)
		since := time.Now().Add(-time.Hour)

		mock.ExpectQuery(hasRecentFailedJobQueryPattern).
			WithArgs("article-clean", since).
			WillReturnRows(pgxmock.NewRows([]string{"exists"}).AddRow(false))

		exists, err := repo.HasRecentFailedJob(context.Background(), "article-clean", since)

		require.NoError(t, err)
		assert.False(t, exists)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestSummarizeJobRepository_GetJob(t *testing.T) {
	t.Run("should handle nil database gracefully", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		job, err := repo.GetJob(context.Background(), "test-job-id")

		require.Error(t, err)
		assert.Nil(t, job)
	})

	t.Run("should reject empty job ID", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		job, err := repo.GetJob(context.Background(), "")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "job ID cannot be empty")
		assert.Nil(t, job)
	})

	t.Run("should map pgx.ErrNoRows to domain.ErrJobNotFound", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)
		jobID := "missing-job-id"

		mock.ExpectQuery(`SELECT id, job_id, article_id, status, origin, summary, error_message`).
			WithArgs(jobID).
			WillReturnError(pgx.ErrNoRows)

		job, err := repo.GetJob(context.Background(), jobID)

		require.Error(t, err)
		assert.Nil(t, job)
		require.ErrorIs(t, err, domain.ErrJobNotFound, "expected err to satisfy errors.Is(err, domain.ErrJobNotFound), got: %v", err)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("populates Origin when reading job", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)
		jobUUID := uuid.New()
		now := time.Now().UTC()

		mock.ExpectQuery(`SELECT id, job_id, article_id, status, origin, summary, error_message`).
			WithArgs(jobUUID.String()).
			WillReturnRows(pgxmock.NewRows([]string{
				"id", "job_id", "article_id", "status", "origin", "summary", "error_message",
				"retry_count", "max_retries", "created_at", "started_at", "completed_at",
			}).AddRow(1, jobUUID, "article-1", domain.SummarizeJobStatusPending, domain.SummarizeOriginUser, nil, nil, 0, 3, now, nil, nil))

		job, err := repo.GetJob(context.Background(), jobUUID.String())

		require.NoError(t, err)
		require.NotNil(t, job)
		assert.Equal(t, domain.SummarizeOriginUser, job.Origin)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestSummarizeJobRepository_UpdateJobStatus(t *testing.T) {
	t.Run("should handle nil database gracefully", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		err := repo.UpdateJobStatus(context.Background(), dequeuedJob(), domain.SummarizeJobStatusCompleted, "", "")

		assert.Error(t, err)
	})

	t.Run("should reject empty job ID", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		err := repo.UpdateJobStatus(context.Background(), &domain.SummarizeJob{}, domain.SummarizeJobStatusCompleted, "", "")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "job ID cannot be empty")
	})

	t.Run("should handle dead_letter status with error message on nil database", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		err := repo.UpdateJobStatus(context.Background(), dequeuedJob(), domain.SummarizeJobStatusDeadLetter, "", "max retries exceeded")

		assert.Error(t, err)
	})

	// Retry exhaustion (status=Failed argument) must land on the 'failed'
	// terminal status, NOT 'dead_letter': dead_letter is reserved for the
	// explicit domain.ErrContentNotProcessable classification (the
	// SummarizeJobStatusDeadLetter case below), because it covers any error
	// including transient infrastructure failures — see HasRecentFailedJob's
	// bounded cooldown vs. HasDeadLetterJob's permanent block.
	t.Run("writes 'failed' (not dead_letter) when retries are exhausted for a generic error", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)
		job := dequeuedJob()

		mock.ExpectExec(`UPDATE summarize_job_queue\s+SET\s+status = CASE\s+WHEN retry_count \+ 1 >= max_retries THEN 'failed'\s+ELSE 'pending'\s+END`).
			WithArgs("boom", pgxmock.AnyArg(), job.JobID.String(), *job.StartedAt).
			WillReturnResult(pgxmock.NewResult("UPDATE", 1))

		err := repo.UpdateJobStatus(context.Background(), job, domain.SummarizeJobStatusFailed, "", "boom")

		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("releases running job back to pending without incrementing retry_count", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)
		job := dequeuedJob()

		mock.ExpectExec(`UPDATE summarize_job_queue\s+SET status = \$1, started_at = NULL\s+WHERE job_id = \$2 AND status = 'running' AND started_at = \$3`).
			WithArgs(string(domain.SummarizeJobStatusPending), job.JobID.String(), *job.StartedAt).
			WillReturnResult(pgxmock.NewResult("UPDATE", 1))

		err := repo.UpdateJobStatus(context.Background(), job, domain.SummarizeJobStatusPending, "", "")

		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("every way to end a lease matches the holder's started_at", func(t *testing.T) {
		anyArg := pgxmock.AnyArg()
		for status, setArgs := range map[domain.SummarizeJobStatus][]any{
			domain.SummarizeJobStatusPending:    {anyArg},
			domain.SummarizeJobStatusCompleted:  {anyArg, anyArg, anyArg},
			domain.SummarizeJobStatusFailed:     {anyArg, anyArg},
			domain.SummarizeJobStatusDeadLetter: {anyArg, anyArg, anyArg},
		} {
			repo, mock := newMockJobRepo(t)
			job := dequeuedJob()
			mock.ExpectExec(`UPDATE summarize_job_queue[\s\S]+WHERE job_id = \$\d AND status = 'running' AND started_at = \$\d\s*$`).
				WithArgs(append(setArgs, job.JobID.String(), *job.StartedAt)...).
				WillReturnResult(pgxmock.NewResult("UPDATE", 0))

			err := repo.UpdateJobStatus(context.Background(), job, status, "", "")

			require.ErrorIs(t, err, domain.ErrLeaseLost, "status %s", status)
			require.NoError(t, mock.ExpectationsWereMet())
		}
	})

	t.Run("rejects a status that does not end a lease", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)

		require.Error(t, repo.UpdateJobStatus(context.Background(), dequeuedJob(), domain.SummarizeJobStatusRunning, "", ""))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	// Note: The following integration tests should verify the dead_letter transition logic:
	// - domain.ErrContentNotProcessable moves a job straight to dead_letter, bypassing retry
	// - GetPendingJobs should not return dead_letter or failed jobs
}

func TestSummarizeJobRepository_GetPendingJobs(t *testing.T) {
	t.Run("should handle nil database gracefully", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		jobs, err := repo.GetPendingJobs(context.Background(), 10)

		require.Error(t, err)
		assert.Nil(t, jobs)
	})

	t.Run("should reject non-positive limit", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		jobs, err := repo.GetPendingJobs(context.Background(), 0)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "limit must be positive")
		assert.Nil(t, jobs)
	})

	t.Run("should query pending jobs oldest first", func(t *testing.T) {
		assert.Contains(t, getPendingJobsQuery, "ORDER BY created_at ASC",
			"pending jobs should be dequeued oldest-first to avoid backlog starvation")
	})

	t.Run("populates Origin when reading pending jobs", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)
		jobUUID := uuid.New()
		now := time.Now().UTC()

		mock.ExpectQuery(`SELECT id, job_id, article_id, status, origin, summary, error_message`).
			WithArgs(5).
			WillReturnRows(pgxmock.NewRows([]string{
				"id", "job_id", "article_id", "status", "origin", "summary", "error_message",
				"retry_count", "max_retries", "created_at", "started_at", "completed_at",
			}).AddRow(2, jobUUID, "article-2", domain.SummarizeJobStatusPending, domain.SummarizeOriginSystem, nil, nil, 0, 3, now, nil, nil))

		jobs, err := repo.GetPendingJobs(context.Background(), 5)

		require.NoError(t, err)
		require.Len(t, jobs, 1)
		assert.Equal(t, domain.SummarizeOriginSystem, jobs[0].Origin)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestSummarizeJobRepository_DequeueJobs(t *testing.T) {
	t.Run("should handle nil database gracefully", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		jobs, err := repo.DequeueJobs(context.Background(), 10)

		require.Error(t, err)
		assert.Nil(t, jobs)
	})

	t.Run("should reject non-positive limit", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		jobs, err := repo.DequeueJobs(context.Background(), 0)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "limit must be positive")
		assert.Nil(t, jobs)
	})

	t.Run("should reject negative limit", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		jobs, err := repo.DequeueJobs(context.Background(), -1)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "limit must be positive")
		assert.Nil(t, jobs)
	})

	t.Run("populates Origin when dequeuing jobs", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)
		jobUUID := uuid.New()
		now := time.Now().UTC()

		mock.ExpectQuery(`RETURNING id, job_id, article_id, status, origin, summary, error_message`).
			WithArgs(pgxmock.AnyArg(), 1).
			WillReturnRows(pgxmock.NewRows([]string{
				"id", "job_id", "article_id", "status", "origin", "summary", "error_message",
				"retry_count", "max_retries", "created_at", "started_at", "completed_at",
			}).AddRow(3, jobUUID, "article-3", domain.SummarizeJobStatusRunning, domain.SummarizeOriginUser, nil, nil, 0, 3, now, &now, nil))

		jobs, err := repo.DequeueJobs(context.Background(), 1)

		require.NoError(t, err)
		require.Len(t, jobs, 1)
		assert.Equal(t, domain.SummarizeOriginUser, jobs[0].Origin)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestSummarizeJobRepository_RecoverStuckJobs(t *testing.T) {
	t.Run("should handle nil database gracefully", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		recovered, err := repo.RecoverStuckJobs(context.Background())

		require.Error(t, err)
		assert.Equal(t, int64(0), recovered)
	})

}

func TestSummarizeJobRepository_InvalidateCompletedJobSummary(t *testing.T) {
	t.Run("should reject empty article ID", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		err := repo.InvalidateCompletedJobSummary(context.Background(), "")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "article ID cannot be empty")
	})

	t.Run("should handle nil database gracefully", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		err := repo.InvalidateCompletedJobSummary(context.Background(), "test-article-id")

		assert.Error(t, err)
	})

	// Note: Integration tests should verify:
	// - Completed jobs with non-empty summary get summary set to NULL
	// - Pending/running jobs are NOT affected
	// - Multiple completed jobs for same article all get summary NULLed
	// - No-op when article has no completed jobs (idempotent)
	// - After invalidation, HasRecentSuccessfulJob returns false
}

func TestSummarizeJobRepository_CountInvalidatedCompletedJobs(t *testing.T) {
	t.Run("should reject empty article ID", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		count, err := repo.CountInvalidatedCompletedJobs(context.Background(), "")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "article ID cannot be empty")
		assert.Equal(t, 0, count)
	})

	t.Run("should handle nil database gracefully", func(t *testing.T) {
		repo := NewSummarizeJobRepository(nil, testSummarizeJobLogger())

		count, err := repo.CountInvalidatedCompletedJobs(context.Background(), "test-article-id")

		require.Error(t, err)
		assert.Equal(t, 0, count)
	})

	const countInvalidatedQueryPattern = `SELECT COUNT\(\*\)\s+FROM summarize_job_queue\s+WHERE article_id = \$1\s+AND status = 'completed'\s+AND summary IS NULL`

	t.Run("counts completed jobs whose summary was invalidated", func(t *testing.T) {
		repo, mock := newMockJobRepo(t)

		mock.ExpectQuery(countInvalidatedQueryPattern).
			WithArgs("article-low-quality").
			WillReturnRows(pgxmock.NewRows([]string{"count"}).AddRow(3))

		count, err := repo.CountInvalidatedCompletedJobs(context.Background(), "article-low-quality")

		require.NoError(t, err)
		assert.Equal(t, 3, count)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestSummarizeJobRepository_CreateJob_Idempotent(t *testing.T) {
	// Note: Integration tests should verify:
	// - First insert for an article_id creates a new job
	// - Second insert for same article_id with existing pending job is skipped (returns "", nil)
	// - Second insert for same article_id with existing running job is skipped (returns "", nil)
	// - Insert succeeds if existing jobs are completed/failed/dead_letter
}
