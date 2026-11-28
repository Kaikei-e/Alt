package reading_projector

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"knowledge-sovereign/driver/sovereign_db"
)

type connFixture struct {
	tenantID, userID, annID, artID, origin, target uuid.UUID
	t0                                             time.Time
}

func newConnFixture() connFixture {
	return connFixture{
		tenantID: uuid.New(), userID: uuid.New(), annID: uuid.New(), artID: uuid.New(),
		origin: uuid.New(), target: uuid.New(),
		t0: time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC),
	}
}

func (f connFixture) created(t *testing.T, seq int64) sovereign_db.KnowledgeEvent {
	return readingEvt(t, seq, "reading.annotation_created.v1", f.t0, f.tenantID, f.userID, "annotation:"+f.annID.String(), map[string]any{
		"annotation_id": f.annID.String(), "article_id": f.artID.String(), "stance": "question",
		"excerpt": "q", "note": "n", "created_at": f.t0.Format(time.RFC3339),
	})
}

func (f connFixture) hidden(t *testing.T, seq int64, at time.Time) sovereign_db.KnowledgeEvent {
	return readingEvt(t, seq, "reading.annotation_hidden.v1", at, f.tenantID, f.userID, "annotation:"+f.annID.String(), map[string]any{
		"annotation_id": f.annID.String(), "hidden_at": at.Format(time.RFC3339Nano),
	})
}

func (f connFixture) resolved(t *testing.T, seq int64, at time.Time, note string) sovereign_db.KnowledgeEvent {
	return readingEvt(t, seq, "reading.annotation_resolved.v1", at, f.tenantID, f.userID, "annotation:"+f.annID.String(), map[string]any{
		"annotation_id": f.annID.String(), "resolved_at": at.Format(time.RFC3339Nano), "resolution_note": note,
	})
}

func (f connFixture) proposed(t *testing.T, seq int64, rank int, sim float64) sovereign_db.KnowledgeEvent {
	return readingEvt(t, seq, "reading.connection_proposed.v1", f.t0, f.tenantID, f.userID, "connection:"+f.origin.String(), map[string]any{
		"origin_article_id": f.origin.String(), "target_article_id": f.target.String(), "threshold_version": 1,
		"similarity": sim, "representation": "first_chunk", "rank": rank, "proposed_at": f.t0.Format(time.RFC3339Nano),
	})
}

func (f connFixture) judged(t *testing.T, seq int64, judgment string, at time.Time) sovereign_db.KnowledgeEvent {
	return readingEvt(t, seq, "reading.connection_judged.v1", at, f.tenantID, f.userID, "connection:"+f.origin.String(), map[string]any{
		"origin_article_id": f.origin.String(), "target_article_id": f.target.String(), "threshold_version": 1,
		"judgment": judgment, "judged_at": at.Format(time.RFC3339Nano),
	})
}

func (f connFixture) evaluated(t *testing.T, seq int64) sovereign_db.KnowledgeEvent {
	return readingEvt(t, seq, "reading.connections_evaluated.v1", f.t0, f.tenantID, f.userID, "connection:"+f.origin.String(), map[string]any{
		"origin_article_id": f.origin.String(), "threshold_version": 1, "representation": "first_chunk",
		"min_similarity": 0.8, "candidate_count": 7, "truncated": true, "proposed_count": 3,
		"candidates_without_embedding": 2, "target_article_ids": []string{f.target.String()},
		"evaluated_at": f.t0.Format(time.RFC3339Nano),
	})
}

func run(t *testing.T, events []sovereign_db.KnowledgeEvent) *fakeReadingRepo {
	t.Helper()
	repo := newFakeReadingRepo(events)
	require.NoError(t, NewProjector(repo, nil, Config{}).RunBatch(context.Background()))
	return repo
}

func (f connFixture) annotation(r *fakeReadingRepo) sovereign_db.ReadingAnnotation {
	return r.annotations[annotationKey{userID: f.userID, annotationID: f.annID}]
}

func (f connFixture) connection(r *fakeReadingRepo) sovereign_db.ReadingConnection {
	return r.connections[connectionKey{f.userID, f.origin, f.target, 1}]
}

func TestFold_AnnotationHidden_FirstWins(t *testing.T) {
	f := newConnFixture()
	h1, h2 := f.t0.Add(time.Hour), f.t0.Add(2*time.Hour)
	repo := run(t, []sovereign_db.KnowledgeEvent{f.created(t, 1), f.hidden(t, 2, h1), f.hidden(t, 3, h2)})
	require.NotNil(t, f.annotation(repo).HiddenAt)
	assert.True(t, h1.Equal(*f.annotation(repo).HiddenAt))
}

func TestFold_AnnotationResolved_FirstWinsAndNoteOnlyWithFirst(t *testing.T) {
	f := newConnFixture()
	r1, r2 := f.t0.Add(time.Hour), f.t0.Add(2*time.Hour)
	repo := run(t, []sovereign_db.KnowledgeEvent{f.created(t, 1), f.resolved(t, 2, r1, "first"), f.resolved(t, 3, r2, "second")})
	ann := f.annotation(repo)
	require.NotNil(t, ann.ResolvedAt)
	assert.True(t, r1.Equal(*ann.ResolvedAt))
	assert.Equal(t, "first", ann.ResolutionNote)
}

func TestFold_AnnotationCreatedReplayAfterHiddenKeepsHiddenAndResolved(t *testing.T) {
	f := newConnFixture()
	h, r := f.t0.Add(time.Hour), f.t0.Add(2*time.Hour)
	repo := run(t, []sovereign_db.KnowledgeEvent{f.created(t, 1), f.hidden(t, 2, h), f.resolved(t, 3, r, "done")})

	// Replay the created event (same seq) after the hidden/resolved folds.
	require.NoError(t, repo.UpsertReadingAnnotation(context.Background(), sovereign_db.ReadingAnnotation{
		UserID: f.userID, TenantID: f.tenantID, AnnotationID: f.annID, ArticleID: f.artID,
		Stance: "question", Excerpt: "q", Note: "n", CreatedAt: f.t0, LastEventSeq: 1,
	}))
	ann := f.annotation(repo)
	require.NotNil(t, ann.HiddenAt)
	assert.True(t, h.Equal(*ann.HiddenAt))
	require.NotNil(t, ann.ResolvedAt)
	assert.Equal(t, "done", ann.ResolutionNote)
}

func TestFold_ConnectionProposed_DoesNotClobberJudgment(t *testing.T) {
	f := newConnFixture()
	j := f.t0.Add(time.Hour)
	repo := run(t, []sovereign_db.KnowledgeEvent{f.proposed(t, 1, 1, 0.9), f.judged(t, 2, "connected", j)})
	// Replay of the proposal after the judgment.
	repo.insertEventSorted(f.proposed(t, 3, 2, 0.91))
	require.NoError(t, NewProjector(repo, nil, Config{}).RunBatch(context.Background()))

	c := f.connection(repo)
	assert.Equal(t, "connected", c.Judgment)
	require.NotNil(t, c.JudgedAt)
	assert.True(t, j.Equal(*c.JudgedAt))
	assert.Equal(t, int64(2), c.LastEventSeq)
	assert.Equal(t, 2, c.Rank)
	assert.True(t, c.Proposed)
}

func TestFold_ConnectionJudgedBeforeProposed_KeepsJudgmentAndFillsProposal(t *testing.T) {
	f := newConnFixture()
	j := f.t0.Add(time.Hour)
	// Judged has the lower seq: it creates the row; the later proposal keeps it.
	repo := run(t, []sovereign_db.KnowledgeEvent{f.judged(t, 1, "not_connected", j), f.proposed(t, 2, 1, 0.88)})
	c := f.connection(repo)
	assert.Equal(t, "not_connected", c.Judgment)
	assert.True(t, c.Proposed)
	assert.InDelta(t, 0.88, c.Similarity, 1e-9)
	assert.Equal(t, "first_chunk", c.Representation)
}

func TestFold_ConnectionJudged_LastJudgmentBySeqWins(t *testing.T) {
	f := newConnFixture()
	repo := run(t, []sovereign_db.KnowledgeEvent{
		f.proposed(t, 1, 1, 0.9),
		f.judged(t, 2, "connected", f.t0.Add(time.Hour)),
		f.judged(t, 3, "not_connected", f.t0.Add(2*time.Hour)),
	})
	assert.Equal(t, "not_connected", f.connection(repo).Judgment)

	// A lower-seq judgment folded afterwards (reordering) must not override.
	require.NoError(t, repo.UpsertReadingConnectionJudged(context.Background(), sovereign_db.ReadingConnection{
		UserID: f.userID, TenantID: f.tenantID, OriginArticleID: f.origin, TargetArticleID: f.target,
		ThresholdVersion: 1, Judgment: "connected", LastEventSeq: 2,
	}))
	assert.Equal(t, "not_connected", f.connection(repo).Judgment)
}

func TestFold_ConnectionsEvaluated_Idempotent(t *testing.T) {
	f := newConnFixture()
	repo := run(t, []sovereign_db.KnowledgeEvent{f.evaluated(t, 1)})
	first := repo.evaluations[evaluationKey{f.userID, f.origin, 1}]
	assert.Equal(t, 7, first.CandidateCount)
	assert.True(t, first.Truncated)
	assert.Equal(t, 3, first.ProposedCount)
	assert.Equal(t, 2, first.CandidatesWithoutEmbedding)
	assert.Equal(t, []uuid.UUID{f.target}, first.TargetArticleIDs)
	assert.InDelta(t, 0.8, first.MinSimilarity, 1e-9)

	require.NoError(t, repo.UpsertReadingConnectionEvaluation(context.Background(), first))
	assert.Len(t, repo.evaluations, 1)
	assert.Equal(t, first, repo.evaluations[evaluationKey{f.userID, f.origin, 1}])
}

func TestFold_ReadingConnectionsAndTakeaways_ReprojectEqualsIncremental(t *testing.T) {
	f := newConnFixture()
	events := []sovereign_db.KnowledgeEvent{
		f.created(t, 1),
		f.proposed(t, 2, 1, 0.9),
		f.hidden(t, 3, f.t0.Add(time.Hour)),
		f.judged(t, 4, "connected", f.t0.Add(2*time.Hour)),
		f.resolved(t, 5, f.t0.Add(3*time.Hour), "answered"),
		f.evaluated(t, 6),
		f.judged(t, 7, "not_connected", f.t0.Add(4*time.Hour)),
	}

	full := run(t, events)

	incremental := newFakeReadingRepo(nil)
	p := NewProjector(incremental, nil, Config{})
	for _, ev := range events {
		incremental.insertEventSorted(ev)
		require.NoError(t, p.RunBatch(context.Background()))
	}

	assert.Equal(t, full.annotations, incremental.annotations)
	assert.Equal(t, full.connections, incremental.connections)
	assert.Equal(t, full.evaluations, incremental.evaluations)
}
