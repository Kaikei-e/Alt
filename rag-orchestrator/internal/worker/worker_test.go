package worker

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/indextest"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- stubs ---

type stubJobRepo struct {
	mu   sync.Mutex
	jobs []*domain.RagJob // jobs to return from AcquireNextJob (consumed FIFO)
	err  error
}

func (s *stubJobRepo) Enqueue(ctx context.Context, job *domain.RagJob) error { return nil }

func (s *stubJobRepo) AcquireNextJob(ctx context.Context) (*domain.RagJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	if len(s.jobs) == 0 {
		return nil, nil
	}
	job := s.jobs[0]
	s.jobs = s.jobs[1:]
	return job, nil
}

func (s *stubJobRepo) UpdateStatus(ctx context.Context, id uuid.UUID, status string, errorMessage *string) error {
	return nil
}

type stubIndexUsecase struct {
	mu          sync.Mutex
	capturedCtx context.Context
	returnErr   error
}

func (s *stubIndexUsecase) Upsert(ctx context.Context, articleID, userID, title, url, body string, savedAt *time.Time) (usecase.UpsertOutcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.capturedCtx = ctx
	return usecase.UpsertIndexed, s.returnErr
}

func (s *stubIndexUsecase) Delete(ctx context.Context, articleID string) error {
	return nil
}

func (s *stubIndexUsecase) BackfillOwners(ctx context.Context, items []usecase.OwnerBackfillItem) (usecase.OwnerBackfillResult, error) {
	return usecase.OwnerBackfillResult{}, nil
}

func makeJob() *domain.RagJob {
	return &domain.RagJob{
		ID:      uuid.New(),
		JobType: "backfill_article",
		Payload: map[string]interface{}{
			"article_id": "art-1",
			"user_id":    uuid.NewString(),
			"title":      "Test",
			"body":       "Body",
			"url":        "https://example.com",
		},
		Status: "processing",
	}
}

func testLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

// --- tests ---

func TestProcessNextJob_ContextHasTimeout(t *testing.T) {
	uc := &stubIndexUsecase{}
	repo := &stubJobRepo{jobs: []*domain.RagJob{makeJob()}}

	w := NewJobWorker(repo, uc, testLogger())
	w.processNextJob()

	uc.mu.Lock()
	defer uc.mu.Unlock()

	assert.NotNil(t, uc.capturedCtx, "Upsert should have been called")
	deadline, ok := uc.capturedCtx.Deadline()
	assert.True(t, ok, "context passed to Upsert must have a deadline")
	assert.WithinDuration(t, time.Now().Add(jobTimeout), deadline, 5*time.Second)
}

func TestJobWorker_BacksOffOnConsecutiveFailures(t *testing.T) {
	repo := &stubJobRepo{
		jobs: []*domain.RagJob{makeJob(), makeJob(), makeJob()},
	}
	uc := &stubIndexUsecase{returnErr: errors.New("embedder unreachable")}

	w := NewJobWorker(repo, uc, testLogger())

	// First failure: backoff should be initialBackoff (1s)
	w.processNextJob()
	assert.Equal(t, initialBackoff, w.backoff)

	// Second failure: backoff doubles to 2s
	w.processNextJob()
	assert.Equal(t, 2*time.Second, w.backoff)

	// Third failure: backoff doubles to 4s
	w.processNextJob()
	assert.Equal(t, 4*time.Second, w.backoff)
}

func TestJobWorker_BackoffResetsOnSuccess(t *testing.T) {
	repo := &stubJobRepo{
		jobs: []*domain.RagJob{makeJob(), makeJob()},
	}
	uc := &stubIndexUsecase{returnErr: errors.New("fail")}

	w := NewJobWorker(repo, uc, testLogger())

	// Failure sets backoff
	w.processNextJob()
	assert.Equal(t, initialBackoff, w.backoff)

	// Now succeed
	uc.mu.Lock()
	uc.returnErr = nil
	uc.mu.Unlock()

	w.processNextJob()
	assert.Equal(t, time.Duration(0), w.backoff, "backoff should reset on success")
}

func TestJobWorker_BackoffCapsAtMax(t *testing.T) {
	w := NewJobWorker(nil, nil, testLogger())

	bo := time.Duration(0)
	for i := 0; i < 20; i++ {
		bo = w.nextBackoff(bo)
	}
	assert.Equal(t, maxBackoff, bo, "backoff must cap at maxBackoff")
	assert.LessOrEqual(t, bo, maxBackoff)
}

func TestJobWorker_FailsOnMissingUserID(t *testing.T) {
	job := makeJob()
	delete(job.Payload, "user_id")
	repo := &stubJobRepo{jobs: []*domain.RagJob{job}}
	uc := &stubIndexUsecase{}

	w := NewJobWorker(repo, uc, testLogger())
	w.processNextJob()

	uc.mu.Lock()
	defer uc.mu.Unlock()
	assert.Nil(t, uc.capturedCtx, "Upsert should not have been called without user_id")
}

func TestJobWorker_FailsOnEmptyUserID(t *testing.T) {
	job := makeJob()
	job.Payload["user_id"] = "   "
	repo := &stubJobRepo{jobs: []*domain.RagJob{job}}
	uc := &stubIndexUsecase{}

	w := NewJobWorker(repo, uc, testLogger())
	w.processNextJob()

	uc.mu.Lock()
	defer uc.mu.Unlock()
	assert.Nil(t, uc.capturedCtx, "Upsert should not have been called with empty user_id")
}

func TestJobWorker_FailsOnInvalidUUID(t *testing.T) {
	job := makeJob()
	job.Payload["user_id"] = "not-a-valid-uuid"
	repo := &stubJobRepo{jobs: []*domain.RagJob{job}}
	uc := &stubIndexUsecase{}

	w := NewJobWorker(repo, uc, testLogger())
	w.processNextJob()

	uc.mu.Lock()
	defer uc.mu.Unlock()
	assert.Nil(t, uc.capturedCtx, "Upsert should not have been called with invalid UUID user_id")
}

func TestJobWorker_FailsOnNilUUID(t *testing.T) {
	job := makeJob()
	job.Payload["user_id"] = "00000000-0000-0000-0000-000000000000"
	repo := &stubJobRepo{jobs: []*domain.RagJob{job}}
	uc := &stubIndexUsecase{}

	w := NewJobWorker(repo, uc, testLogger())
	w.processNextJob()

	uc.mu.Lock()
	defer uc.mu.Unlock()
	assert.Nil(t, uc.capturedCtx, "Upsert should not have been called with nil UUID user_id")
}

func TestProcessNextJob_ReturnsTrueWhenJobProcessedAndFalseWhenIdle(t *testing.T) {
	repo := &stubJobRepo{jobs: []*domain.RagJob{makeJob()}}
	uc := &stubIndexUsecase{}

	w := NewJobWorker(repo, uc, testLogger())
	assert.True(t, w.processNextJob(), "processNextJob must return true when a job is processed")
	assert.False(t, w.processNextJob(), "processNextJob must return false when queue is empty")
}

func TestProcessNextJob_QueuedCopyReplacesOnlyAnOlderText(t *testing.T) {
	const held = "The text the index already holds, long enough to be one chunk of its own."
	indexedAt := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	tests := map[string]struct {
		savedAt string
		want    string
		logged  string
	}{
		"saved before the held text was indexed": {"2026-03-02T11:59:59.999999Z", held, "dropped"},
		"saved after the held text was indexed":  {"2026-03-02T12:00:00.000001Z", "Body", "indexed"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			job := makeJob()
			job.Payload["updated_at"] = tt.savedAt
			index := &indextest.Index{}
			owner := uuid.MustParse(job.Payload["user_id"].(string))
			index.Seed(owner, "Test", "https://example.com", held, domain.NewChunker().Version(), indexedAt)

			var log bytes.Buffer
			repo := &stubJobRepo{jobs: []*domain.RagJob{job}}
			w := NewJobWorker(repo, index.Usecase(nil, testLogger()), slog.New(slog.NewTextHandler(&log, nil)))
			require.True(t, w.processNextJob())
			assert.Equal(t, tt.want, index.Text())
			assert.Contains(t, log.String(), `msg="Job completed" job_id=`+job.ID.String()+" outcome="+tt.logged)
		})
	}
}

func TestProcessNextJob_RejectsAnUnreadableSaveTime(t *testing.T) {
	for name, savedAt := range map[string]any{"not a time": "yesterday", "not a string": 1.0} {
		t.Run(name, func(t *testing.T) {
			job := makeJob()
			job.Payload["updated_at"] = savedAt
			w := NewJobWorker(&stubJobRepo{}, (&indextest.Index{}).Usecase(nil, testLogger()), testLogger())
			_, err := w.processBackfillArticle(t.Context(), job)
			require.ErrorContains(t, err, "updated_at")
		})
	}
}
