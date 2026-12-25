package worker

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
)

const (
	defaultPollInterval = 100 * time.Millisecond
	idlePollInterval    = 2 * time.Second
	jobTimeout          = 60 * time.Second
	initialBackoff      = 1 * time.Second
	maxBackoff          = 5 * time.Minute
)

type JobWorker struct {
	jobRepo      domain.RagJobRepository
	indexUsecase usecase.IndexArticleUsecase
	logger       *slog.Logger
	stopChan     chan struct{}
	wg           sync.WaitGroup
	backoff      time.Duration
}

func NewJobWorker(
	jobRepo domain.RagJobRepository,
	indexUsecase usecase.IndexArticleUsecase,
	logger *slog.Logger,
) *JobWorker {
	return &JobWorker{
		jobRepo:      jobRepo,
		indexUsecase: indexUsecase,
		logger:       logger,
		stopChan:     make(chan struct{}),
	}
}

func (w *JobWorker) Start() {
	w.logger.Info("Starting JobWorker")
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		w.run()
	}()
}

func (w *JobWorker) Stop() {
	w.logger.Info("Stopping JobWorker")
	close(w.stopChan)
	w.wg.Wait()
}

func (w *JobWorker) run() {
	ticker := time.NewTicker(defaultPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-w.stopChan:
			return
		case <-ticker.C:
			processed := w.processNextJob()
			if w.backoff > 0 {
				ticker.Reset(w.backoff)
			} else if processed {
				ticker.Reset(defaultPollInterval)
			} else {
				ticker.Reset(idlePollInterval)
			}
		}
	}
}

func (w *JobWorker) processNextJob() bool {
	ctx, cancel := context.WithTimeout(context.Background(), jobTimeout)
	defer cancel()

	job, err := w.jobRepo.AcquireNextJob(ctx)
	if err != nil {
		w.logger.Error("Failed to acquire next job", "error", err)
		return false
	}
	if job == nil {
		return false // No jobs
	}

	w.logger.Info("Processing job", "job_id", job.ID, "type", job.JobType)

	var (
		outcome    usecase.UpsertOutcome
		processErr error
	)

	switch job.JobType {
	case "backfill_article":
		outcome, processErr = w.processBackfillArticle(ctx, job)
	default:
		processErr = fmt.Errorf("unknown job type: %s", job.JobType)
	}

	status := "completed"
	var errMsg *string
	if processErr != nil {
		status = "failed"
		msg := processErr.Error()
		errMsg = &msg
		w.backoff = w.nextBackoff(w.backoff)
		w.logger.Warn("Worker backing off", "job_id", job.ID, "backoff", w.backoff, "error", processErr)
	} else {
		w.backoff = 0
		w.logger.Info("Job completed", "job_id", job.ID, "outcome", outcome)
	}

	// UpdateStatus uses a fresh, short-lived context detached from the job's
	// processing ctx: if the job runs close to jobTimeout, the shared ctx is
	// already near-expired here and the status write itself would fail,
	// leaving the job stuck at 'processing' forever (AcquireNextJob's stale
	// reclaim below is the other half of this fix).
	updateCtx, updateCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer updateCancel()
	if err := w.jobRepo.UpdateStatus(updateCtx, job.ID, status, errMsg); err != nil {
		w.logger.Error("Failed to update job status", "job_id", job.ID, "error", err)
	}
	return true
}

func (w *JobWorker) nextBackoff(current time.Duration) time.Duration {
	if current == 0 {
		return initialBackoff
	}
	next := current * 2
	if next > maxBackoff {
		return maxBackoff
	}
	return next
}

func (w *JobWorker) processBackfillArticle(ctx context.Context, job *domain.RagJob) (usecase.UpsertOutcome, error) {
	payload := job.Payload
	articleID, ok := payload["article_id"].(string)
	if !ok {
		return "", fmt.Errorf("missing or invalid article_id")
	}
	title, ok := payload["title"].(string)
	if !ok {
		return "", fmt.Errorf("missing or invalid title")
	}
	body, ok := payload["body"].(string)
	if !ok {
		return "", fmt.Errorf("missing or invalid body")
	}
	url, ok := payload["url"].(string) // Optional for existing jobs, but encouraged
	if !ok {
		url = "" // Default if missing
	}
	rawUserID, ok := payload["user_id"].(string)
	trimmedUserID := strings.TrimSpace(rawUserID)
	if !ok || trimmedUserID == "" {
		return "", fmt.Errorf("missing or invalid user_id")
	}
	parsedUserID, err := uuid.Parse(trimmedUserID)
	if err != nil || parsedUserID == uuid.Nil {
		return "", fmt.Errorf("invalid user_id: %w", err)
	}

	savedAt, err := job.TextSavedAt()
	if err != nil {
		return "", err
	}

	// Throttling could be implemented here (e.g., token bucket or simple sleep)
	// For now, let's keep it simple as relying on the poll interval acts as a basic rate limiter (1 job/sec/worker)

	return w.indexUsecase.Upsert(ctx, articleID, parsedUserID.String(), title, url, body, savedAt)
}
