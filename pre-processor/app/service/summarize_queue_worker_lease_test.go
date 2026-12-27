package service_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"pre-processor/domain"
	"pre-processor/service"
	"pre-processor/test/mocks"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

type leaseRig struct {
	jobs      *mocks.MockSummarizeJobRepository
	api       *mocks.MockExternalAPIRepository
	summaries *mocks.MockSummaryRepository
	worker    *service.SummarizeQueueWorker
	logged    *bytes.Buffer
	job       *domain.SummarizeJob
}

func newLeaseRig(t *testing.T, origin domain.SummarizeOrigin) *leaseRig {
	t.Helper()
	ctrl := gomock.NewController(t)
	rig := &leaseRig{
		jobs:      mocks.NewMockSummarizeJobRepository(ctrl),
		api:       mocks.NewMockExternalAPIRepository(ctrl),
		summaries: mocks.NewMockSummaryRepository(ctrl),
		logged:    &bytes.Buffer{},
		job:       &domain.SummarizeJob{JobID: uuid.New(), ArticleID: "article-1", Origin: origin, MaxRetries: 3},
	}
	articles := mocks.NewMockArticleRepository(ctrl)
	articles.EXPECT().FindByID(gomock.Any(), rig.job.ArticleID).
		Return(&domain.Article{ID: rig.job.ArticleID, UserID: "user-1", Title: "Example title", Content: "Example content"}, nil)
	rig.jobs.EXPECT().RecoverStuckJobs(gomock.Any()).Return(int64(0), nil)
	gomock.InOrder(
		rig.jobs.EXPECT().DequeueJobs(gomock.Any(), 1).Return([]*domain.SummarizeJob{rig.job}, nil),
		rig.jobs.EXPECT().DequeueJobs(gomock.Any(), 1).Return(nil, nil).AnyTimes(),
	)
	rig.worker = service.NewSummarizeQueueWorker(rig.jobs, articles, rig.api, rig.summaries,
		slog.New(slog.NewTextHandler(rig.logged, nil)))
	return rig
}

func (r *leaseRig) processQueue() error {
	return r.worker.ProcessQueue(context.Background(), func(context.Context) (bool, error) { return false, nil })
}

func (r *leaseRig) summarizes(summary string, err error) {
	r.api.EXPECT().SummarizeArticle(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&domain.SummarizedContent{SummaryJapanese: summary}, err)
}

func (r *leaseRig) assertLeaseLost(t *testing.T) {
	t.Helper()
	assert.Contains(t, r.logged.String(), `level=WARN msg="summarize job lease lost`)
	assert.NotContains(t, r.logged.String(), "completed successfully")
	assert.NotContains(t, r.logged.String(), "failed to update job status")
}

func TestSummarizeQueueWorker_SavesNothingOnceTheLeaseIsLost(t *testing.T) {
	for name, summarizeErr := range map[string]error{
		"summary":   nil,
		"too short": domain.ErrContentTooShort,
		"too long":  domain.ErrContentTooLong,
	} {
		t.Run(name, func(t *testing.T) {
			rig := newLeaseRig(t, domain.SummarizeOriginUser)
			rig.summarizes("late summary", summarizeErr)
			rig.jobs.EXPECT().HoldsLease(gomock.Any(), rig.job).Return(false, nil)

			require.NoError(t, rig.processQueue())

			rig.assertLeaseLost(t)
		})
	}
}

func TestSummarizeQueueWorker_SavesNothingWhenTheLeaseCannotBeConfirmed(t *testing.T) {
	rig := newLeaseRig(t, domain.SummarizeOriginSystem)
	rig.summarizes("summary", nil)
	rig.jobs.EXPECT().HoldsLease(gomock.Any(), rig.job).Return(false, errors.New("connection refused"))

	require.NoError(t, rig.processQueue())

	assert.Contains(t, rig.logged.String(), "connection refused")
	assert.NotContains(t, rig.logged.String(), "completed successfully")
}

func TestSummarizeQueueWorker_LeaseLostAtCompletionIsNotASuccess(t *testing.T) {
	lost := fmt.Errorf("complete: %w", domain.ErrLeaseLost)
	for _, origin := range []domain.SummarizeOrigin{domain.SummarizeOriginUser, domain.SummarizeOriginSystem} {
		t.Run(string(origin), func(t *testing.T) {
			rig := newLeaseRig(t, origin)
			rig.summarizes("summary", nil)
			rig.jobs.EXPECT().HoldsLease(gomock.Any(), rig.job).Return(true, nil)
			rig.summaries.EXPECT().Create(gomock.Any(), gomock.Any()).Return(nil)
			if origin == domain.SummarizeOriginUser {
				rig.jobs.EXPECT().CompleteJobWithNotification(gomock.Any(), rig.job, "summary", "user-1").Return(lost)
			} else {
				rig.jobs.EXPECT().UpdateJobStatus(gomock.Any(), rig.job, domain.SummarizeJobStatusCompleted, "summary", "").Return(lost)
			}

			require.NoError(t, rig.processQueue())

			rig.assertLeaseLost(t)
		})
	}
}

func TestSummarizeQueueWorker_LateFailureStillReportsABusyModel(t *testing.T) {
	rig := newLeaseRig(t, domain.SummarizeOriginSystem)
	rig.summarizes("", domain.ErrUpstreamBusy)
	rig.jobs.EXPECT().UpdateJobStatus(gomock.Any(), rig.job, domain.SummarizeJobStatusFailed, "", gomock.Any()).
		Return(domain.ErrLeaseLost)

	require.ErrorIs(t, rig.processQueue(), domain.ErrServiceOverloaded,
		"the queue must still back off from a busy model")
	rig.assertLeaseLost(t)
}
