package reading_projector

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"knowledge-sovereign/driver/sovereign_db"
)

type failingReadingRepo struct {
	*fakeReadingRepo
	sourceErr   error
	frontierErr error
}

func (r *failingReadingRepo) UpsertReadingSource(ctx context.Context, src sovereign_db.ReadingSource) error {
	if r.sourceErr != nil {
		return r.sourceErr
	}
	return r.fakeReadingRepo.UpsertReadingSource(ctx, src)
}

func (r *failingReadingRepo) ReadSequenceGapFrontier(ctx context.Context, firstSeq, lastSeq int64) (sovereign_db.SequenceGapFrontier, error) {
	if r.frontierErr != nil {
		return sovereign_db.SequenceGapFrontier{}, r.frontierErr
	}
	return r.fakeReadingRepo.ReadSequenceGapFrontier(ctx, firstSeq, lastSeq)
}

func TestRunBatch_ReadingThatCannotBeSavedIsRetried(t *testing.T) {
	tenantID, userID, articleID := uuid.New(), uuid.New(), uuid.New()
	key := queueKey{userID: userID, articleID: articleID}
	t0 := time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)
	repo := &failingReadingRepo{
		fakeReadingRepo: newFakeReadingRepo([]sovereign_db.KnowledgeEvent{
			queuedReadingEvt(t, 1, t0, tenantID, userID, articleID),
			readingEvt(t, 2, eventSessionEnded, t0.Add(time.Hour), tenantID, userID, "article:"+articleID.String(), map[string]any{
				"article_id":        articleID.String(),
				"active_dwell_ms":   60_000,
				"body_length_chars": 1500,
				"reached_end":       true,
			}),
		}),
		sourceErr: errors.New("database unavailable"),
	}
	projector := NewProjector(repo, nil, Config{})

	require.ErrorIs(t, projector.RunBatch(context.Background()), repo.sourceErr)
	assert.Equal(t, int64(1), repo.checkpoint.LastEventSeq, "the failed event must stay ahead of the checkpoint")
	assert.Nil(t, repo.queue[key].removedAt, "an unsaved reading must not empty the queue")

	repo.sourceErr = nil
	require.NoError(t, projector.RunBatch(context.Background()))
	assert.Contains(t, repo.sources, key)
	assert.NotNil(t, repo.queue[key].removedAt)
}

func TestRunBatch_UnreadableGapFrontierIsAnError(t *testing.T) {
	tenantID, userID := uuid.New(), uuid.New()
	t0 := time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)
	repo := &failingReadingRepo{
		fakeReadingRepo: newFakeReadingRepo([]sovereign_db.KnowledgeEvent{
			queuedReadingEvt(t, 1, t0, tenantID, userID, uuid.New()),
			queuedReadingEvt(t, 3, t0, tenantID, userID, uuid.New()),
		}),
		frontierErr: errors.New("database unavailable"),
	}

	require.ErrorIs(t, NewProjector(repo, nil, Config{}).RunBatch(context.Background()), repo.frontierErr)
	assert.Equal(t, int64(1), repo.checkpoint.LastEventSeq)
}

func TestRunBatch_AnnotationWithUnreadableTimeStopsBeforeTheCheckpoint(t *testing.T) {
	f := newConnFixture()
	for eventType, field := range map[string]string{
		eventReadingAnnotationHidden:   "hidden_at",
		eventReadingAnnotationResolved: "resolved_at",
	} {
		t.Run(eventType, func(t *testing.T) {
			repo := newFakeReadingRepo([]sovereign_db.KnowledgeEvent{
				f.created(t, 1),
				readingEvt(t, 2, eventType, f.t0, f.tenantID, f.userID, "annotation:"+f.annID.String(), map[string]any{
					"annotation_id": f.annID.String(), field: "yesterday",
				}),
			})

			require.ErrorContains(t, NewProjector(repo, nil, Config{}).RunBatch(context.Background()), field)
			assert.Equal(t, int64(1), repo.checkpoint.LastEventSeq)
			assert.Nil(t, f.annotation(repo).HiddenAt)
			assert.Nil(t, f.annotation(repo).ResolvedAt)
		})
	}
}
