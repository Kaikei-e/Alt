package reading_curation_usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/domain"
	"alt/orchestrator/port/reading_connection_port"
	"alt/orchestrator/port/reading_curation_port"
)

var connNow = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

type connFakeReads struct {
	reads []domain.ReadingSourceEntry
	calls int
	limit int32
}

func (f *connFakeReads) ListRecentReads(_ context.Context, _ uuid.UUID, _, _ time.Time, limit int32) ([]domain.ReadingSourceEntry, error) {
	f.calls++
	f.limit = limit
	return f.reads, nil
}

type connFakeSnapshot struct {
	snap  domain.ReadingConnectionsSnapshot
	calls int
	ver   int
}

func (f *connFakeSnapshot) ListReadingConnections(_ context.Context, _ uuid.UUID, _ []uuid.UUID, v int) (domain.ReadingConnectionsSnapshot, error) {
	f.calls++
	f.ver = v
	return f.snap, nil
}

type connFakeSimilarity struct {
	res        reading_connection_port.CandidateSimilarityResult
	err        error
	calls      int
	seed       string
	candidates []string
	repr       string
}

func (f *connFakeSimilarity) FindSimilarAmong(_ context.Context, _, seed string, candidates []string, repr string) (reading_connection_port.CandidateSimilarityResult, error) {
	f.calls++
	f.seed, f.candidates, f.repr = seed, candidates, repr
	return f.res, f.err
}

type connFakeAppend struct {
	events  []domain.KnowledgeEvent
	failOn  string
	failErr error
}

func (f *connFakeAppend) AppendKnowledgeEvent(_ context.Context, ev domain.KnowledgeEvent) (int64, error) {
	if f.failOn != "" && ev.EventType == f.failOn {
		return 0, f.failErr
	}
	f.events = append(f.events, ev)
	return int64(len(f.events)), nil
}

type connFakeTakeaways struct {
	rows []domain.ArticleAnnotation
	q    reading_curation_port.TakeawayQuery
}

func (f *connFakeTakeaways) ListTakeaways(_ context.Context, _ uuid.UUID, q reading_curation_port.TakeawayQuery) ([]domain.ArticleAnnotation, error) {
	f.q = q
	return f.rows, nil
}

type connFixture struct {
	reads     *connFakeReads
	snap      *connFakeSnapshot
	sim       *connFakeSimilarity
	appendP   *connFakeAppend
	takeaways *connFakeTakeaways
	lookup    *fakeLookup
	gate      ConnectionsGate
}

func newConnFixture() *connFixture {
	return &connFixture{
		reads:     &connFakeReads{},
		snap:      &connFakeSnapshot{},
		sim:       &connFakeSimilarity{res: reading_connection_port.CandidateSimilarityResult{SeedIndexed: true}},
		appendP:   &connFakeAppend{},
		takeaways: &connFakeTakeaways{},
		lookup:    &fakeLookup{titles: map[uuid.UUID]string{}},
		gate:      ConnectionsGate{Enabled: true, Representation: "first_chunk", MinSimilarity: 0.7, ThresholdVersion: 2},
	}
}

func (f *connFixture) deps() ConnectionsDeps {
	return ConnectionsDeps{
		Gate:        f.gate,
		Reads:       f.reads,
		Connections: f.snap,
		Similarity:  f.sim,
		Append:      f.appendP,
		Takeaways:   f.takeaways,
		Articles:    f.lookup,
		Now:         func() time.Time { return connNow },
	}
}

func (f *connFixture) list() *ListArticleConnectionsUsecase {
	return NewListArticleConnectionsUsecase(f.deps())
}

func readEntry(n int, ageHours int) domain.ReadingSourceEntry {
	return domain.ReadingSourceEntry{ArticleID: testUUID(n), FirstReadAt: connNow.Add(-time.Duration(ageHours) * time.Hour), ReadRuleVersion: 1}
}

func similar(n int, s float64) reading_connection_port.SimilarArticle {
	return reading_connection_port.SimilarArticle{ArticleID: testUUID(n).String(), Similarity: s}
}

var (
	connUser   = uuid.MustParse("22222222-2222-4222-8222-222222222222")
	connTenant = uuid.MustParse("11111111-1111-4111-8111-111111111111")
	connOrigin = testUUID(500)
)

func types(evs []domain.KnowledgeEvent) []string {
	out := make([]string, 0, len(evs))
	for _, e := range evs {
		out = append(out, e.EventType)
	}
	return out
}

func TestListConnections_DisabledReturnsEmptyWithoutAnyCall(t *testing.T) {
	f := newConnFixture()
	f.gate = ConnectionsGate{}
	got, err := f.list().Execute(context.Background(), connUser, connTenant, connOrigin.String())
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Zero(t, f.sim.calls)
	assert.Zero(t, f.snap.calls)
	assert.Zero(t, f.reads.calls)
	assert.Empty(t, f.appendP.events)
}

func TestListConnections_RejectsBadInput(t *testing.T) {
	f := newConnFixture()
	_, err := f.list().Execute(context.Background(), connUser, connTenant, "not-a-uuid")
	require.ErrorIs(t, err, domain.ErrInvalidAnnotationInput)
	_, err = f.list().Execute(context.Background(), uuid.Nil, connTenant, connOrigin.String())
	require.ErrorIs(t, err, domain.ErrInvalidAnnotationInput)
}

func TestListConnections_ServesEvaluatedOriginFromReadModel(t *testing.T) {
	f := newConnFixture()
	f.snap.snap = domain.ReadingConnectionsSnapshot{
		EvaluatedOriginArticleIDs: []uuid.UUID{connOrigin},
		Connections: []domain.ReadingConnection{
			{OriginArticleID: connOrigin, TargetArticleID: testUUID(3), Rank: 3},
			{OriginArticleID: connOrigin, TargetArticleID: testUUID(1), Rank: 1, Judgment: domain.ConnectionJudgmentConnected},
			{OriginArticleID: connOrigin, TargetArticleID: testUUID(2), Rank: 2},
			{OriginArticleID: connOrigin, TargetArticleID: testUUID(4), Rank: 4},
		},
	}
	f.reads.reads = []domain.ReadingSourceEntry{readEntry(1, 48), readEntry(2, 72), readEntry(3, 96)}
	f.lookup.titles = map[uuid.UUID]string{testUUID(1): "One", testUUID(2): "Two", testUUID(3): "Three"}

	got, err := f.list().Execute(context.Background(), connUser, connTenant, connOrigin.String())
	require.NoError(t, err)
	require.Len(t, got, 3)
	assert.Equal(t, []uuid.UUID{testUUID(1), testUUID(2), testUUID(3)}, []uuid.UUID{got[0].TargetArticleID, got[1].TargetArticleID, got[2].TargetArticleID})
	assert.Equal(t, "One", got[0].Title)
	assert.Equal(t, domain.ConnectionJudgmentConnected, got[0].Judgment)
	require.NotNil(t, got[0].ReadAt)
	assert.Equal(t, connNow.Add(-48*time.Hour), *got[0].ReadAt)
	assert.Equal(t, 2, f.snap.ver)
	assert.Zero(t, f.sim.calls, "no similarity call once evaluated")
	assert.Empty(t, f.appendP.events)
}

func TestListConnections_EvaluatedWithZeroConnectionsSkipsReadsAndSimilarity(t *testing.T) {
	f := newConnFixture()
	f.snap.snap = domain.ReadingConnectionsSnapshot{EvaluatedOriginArticleIDs: []uuid.UUID{connOrigin}}
	got, err := f.list().Execute(context.Background(), connUser, connTenant, connOrigin.String())
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Zero(t, f.sim.calls)
	assert.Zero(t, f.reads.calls)
}

func TestListConnections_ComputesOnceAndAppendsProposedThenEvaluatedLast(t *testing.T) {
	f := newConnFixture()
	f.reads.reads = []domain.ReadingSourceEntry{readEntry(500, 1), readEntry(1, 10), readEntry(2, 20), readEntry(3, 30), readEntry(4, 40), readEntry(5, 50)}
	f.sim.res = reading_connection_port.CandidateSimilarityResult{
		SeedIndexed: true,
		Results:     []reading_connection_port.SimilarArticle{similar(4, 0.75), similar(2, 0.90), similar(1, 0.90), similar(3, 0.69), similar(5, 0.71)},
	}
	f.lookup.titles = map[uuid.UUID]string{testUUID(1): "One", testUUID(2): "Two", testUUID(4): "Four", testUUID(5): "Five"}
	f.takeaways.rows = []domain.ArticleAnnotation{
		{AnnotationID: testUUID(901), ArticleID: testUUID(1), Note: "n1", CreatedAt: connNow.Add(-1 * time.Hour)},
		{AnnotationID: testUUID(902), ArticleID: testUUID(1), Note: "n2", CreatedAt: connNow.Add(-2 * time.Hour)},
		{AnnotationID: testUUID(903), ArticleID: testUUID(1), Note: "n3", CreatedAt: connNow.Add(-3 * time.Hour)},
		{AnnotationID: testUUID(904), ArticleID: testUUID(1), Note: "hidden", CreatedAt: connNow, HiddenAt: &connNow},
	}

	got, err := f.list().Execute(context.Background(), connUser, connTenant, connOrigin.String())
	require.NoError(t, err)

	assert.Equal(t, int32(reading_connection_port.MaxCandidates+1), f.reads.limit)
	assert.Equal(t, connOrigin.String(), f.sim.seed)
	assert.Equal(t, "first_chunk", f.sim.repr)
	assert.NotContains(t, f.sim.candidates, connOrigin.String(), "origin must not be its own candidate")
	assert.Len(t, f.sim.candidates, 5)

	// Ties broken by article id ascending; 0.69 filtered; top 3.
	require.Len(t, got, 3)
	assert.Equal(t, []uuid.UUID{testUUID(1), testUUID(2), testUUID(4)}, []uuid.UUID{got[0].TargetArticleID, got[1].TargetArticleID, got[2].TargetArticleID})
	assert.Equal(t, "One", got[0].Title)
	require.NotNil(t, got[0].ReadAt)
	assert.Equal(t, connNow.Add(-10*time.Hour), *got[0].ReadAt)
	require.Len(t, got[0].Takeaways, 2, "max 2 non-hidden takeaways per target, newest first")
	assert.Equal(t, testUUID(901), got[0].Takeaways[0].AnnotationID)
	assert.Equal(t, testUUID(902), got[0].Takeaways[1].AnnotationID)
	assert.Equal(t, []uuid.UUID{testUUID(1), testUUID(2), testUUID(4)}, f.takeaways.q.ArticleIDs)

	assert.Equal(t, []string{
		domain.EventReadingConnectionProposed, domain.EventReadingConnectionProposed, domain.EventReadingConnectionProposed,
		domain.EventReadingConnectionsEvaluated,
	}, types(f.appendP.events))

	for i, ev := range f.appendP.events[:3] {
		var p connectionProposedPayload
		require.NoError(t, json.Unmarshal(ev.Payload, &p))
		assert.Equal(t, i+1, p.Rank)
		assert.Equal(t, connOrigin.String(), p.OriginArticleID)
		assert.Equal(t, 2, p.ThresholdVersion)
		assert.Equal(t, "first_chunk", p.Representation)
		assert.Equal(t, connNow.Format(time.RFC3339Nano), p.ProposedAt)
		assert.Equal(t, fmt.Sprintf("reading.connection_proposed:%s:%s:%s:2", connUser, connOrigin, p.TargetArticleID), ev.DedupeKey)
		assert.Equal(t, domain.AggregateReadingConnection, ev.AggregateType)
		assert.Equal(t, connOrigin.String(), ev.AggregateID)
		assert.Equal(t, connTenant, ev.TenantID)
		require.NotNil(t, ev.UserID)
		assert.Equal(t, connUser, *ev.UserID)
		assert.Equal(t, connNow, ev.OccurredAt)
	}
	var ev connectionsEvaluatedPayload
	last := f.appendP.events[3]
	require.NoError(t, json.Unmarshal(last.Payload, &ev))
	assert.Equal(t, 5, ev.CandidateCount)
	assert.False(t, ev.Truncated)
	assert.Equal(t, 3, ev.ProposedCount)
	assert.InDelta(t, 0.7, ev.MinSimilarity, 1e-9)
	assert.Equal(t, "reading.connections_evaluated:"+connUser.String()+":"+connOrigin.String()+":2", last.DedupeKey)
	assert.Equal(t, []string{testUUID(1).String(), testUUID(2).String(), testUUID(4).String()}, ev.TargetArticleIDs, "adopted targets in rank order")
	assert.Equal(t, 0, ev.CandidatesWithoutEmbedding)
}

func TestListConnections_EmptyCandidatesWritesNothing(t *testing.T) {
	f := newConnFixture()
	f.reads.reads = []domain.ReadingSourceEntry{readEntry(500, 1)} // only the origin itself
	got, err := f.list().Execute(context.Background(), connUser, connTenant, connOrigin.String())
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Zero(t, f.sim.calls, "no similarity call without candidates")
	assert.Empty(t, f.appendP.events, "first read must stay cheap to recompute later")
}

func TestListConnections_RecordsCandidatesWithoutEmbedding(t *testing.T) {
	f := newConnFixture()
	f.reads.reads = []domain.ReadingSourceEntry{readEntry(1, 10), readEntry(2, 20)}
	f.sim.res = reading_connection_port.CandidateSimilarityResult{SeedIndexed: true, CandidatesWithoutEmbedding: 1}
	_, err := f.list().Execute(context.Background(), connUser, connTenant, connOrigin.String())
	require.NoError(t, err)
	require.Len(t, f.appendP.events, 1)
	var p connectionsEvaluatedPayload
	require.NoError(t, json.Unmarshal(f.appendP.events[0].Payload, &p))
	assert.Equal(t, 1, p.CandidatesWithoutEmbedding)
	assert.Empty(t, p.TargetArticleIDs)
	assert.NotNil(t, p.TargetArticleIDs, "empty target list serialises as [] not null")
}

func TestListConnections_SeedNotIndexedWritesNothing(t *testing.T) {
	f := newConnFixture()
	f.reads.reads = []domain.ReadingSourceEntry{readEntry(1, 10)}
	f.sim.res = reading_connection_port.CandidateSimilarityResult{SeedIndexed: false}
	got, err := f.list().Execute(context.Background(), connUser, connTenant, connOrigin.String())
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Equal(t, 1, f.sim.calls)
	assert.Empty(t, f.appendP.events, "seed not indexed must leave no evaluated record")
}

func TestListConnections_NoneAboveThresholdStillRecordsEvaluation(t *testing.T) {
	f := newConnFixture()
	f.reads.reads = []domain.ReadingSourceEntry{readEntry(1, 10)}
	f.sim.res = reading_connection_port.CandidateSimilarityResult{SeedIndexed: true, Results: []reading_connection_port.SimilarArticle{similar(1, 0.5)}}
	got, err := f.list().Execute(context.Background(), connUser, connTenant, connOrigin.String())
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Equal(t, []string{domain.EventReadingConnectionsEvaluated}, types(f.appendP.events))
}

func TestListConnections_TruncatesCandidatesAt2000AndRecordsIt(t *testing.T) {
	f := newConnFixture()
	for i := 0; i < reading_connection_port.MaxCandidates+1; i++ {
		f.reads.reads = append(f.reads.reads, readEntry(10000+i, i))
	}
	f.sim.res = reading_connection_port.CandidateSimilarityResult{SeedIndexed: true}
	_, err := f.list().Execute(context.Background(), connUser, connTenant, connOrigin.String())
	require.NoError(t, err)
	assert.Len(t, f.sim.candidates, reading_connection_port.MaxCandidates)
	require.Len(t, f.appendP.events, 1)
	var p connectionsEvaluatedPayload
	require.NoError(t, json.Unmarshal(f.appendP.events[0].Payload, &p))
	assert.Equal(t, reading_connection_port.MaxCandidates, p.CandidateCount)
	assert.True(t, p.Truncated)
}

func TestListConnections_AppendFailureNeverWritesEvaluated(t *testing.T) {
	f := newConnFixture()
	f.reads.reads = []domain.ReadingSourceEntry{readEntry(1, 10), readEntry(2, 20)}
	f.sim.res = reading_connection_port.CandidateSimilarityResult{SeedIndexed: true, Results: []reading_connection_port.SimilarArticle{similar(1, 0.9), similar(2, 0.8)}}
	boom := errors.New("sovereign down")
	f.appendP.failOn = domain.EventReadingConnectionProposed
	f.appendP.failErr = boom
	_, err := f.list().Execute(context.Background(), connUser, connTenant, connOrigin.String())
	require.ErrorIs(t, err, boom)
	assert.NotContains(t, types(f.appendP.events), domain.EventReadingConnectionsEvaluated)
}

func TestListConnections_SimilarityErrorPropagates(t *testing.T) {
	f := newConnFixture()
	f.reads.reads = []domain.ReadingSourceEntry{readEntry(1, 10)}
	f.sim.err = reading_connection_port.ErrUnavailable
	_, err := f.list().Execute(context.Background(), connUser, connTenant, connOrigin.String())
	require.ErrorIs(t, err, reading_connection_port.ErrUnavailable)
	assert.Empty(t, f.appendP.events)
}

func TestNewListArticleConnections_EnabledWithMissingDependencyPanics(t *testing.T) {
	f := newConnFixture()
	d := f.deps()
	d.Similarity = nil
	assert.Panics(t, func() { NewListArticleConnectionsUsecase(d) })

	f.gate = ConnectionsGate{}
	d = f.deps()
	d.Similarity = nil
	assert.NotPanics(t, func() { NewListArticleConnectionsUsecase(d) }, "disabled gate needs no similarity port")
}

// --- Judge ---------------------------------------------------------------

func (f *connFixture) judge() *JudgeArticleConnectionUsecase {
	return NewJudgeArticleConnectionUsecase(f.deps())
}

func TestJudgeConnection_AppendsJudgedEvent(t *testing.T) {
	f := newConnFixture()
	f.snap.snap = domain.ReadingConnectionsSnapshot{Connections: []domain.ReadingConnection{{OriginArticleID: connOrigin, TargetArticleID: testUUID(1), Rank: 1}}}
	clientEventID := uuid.NewString()
	err := f.judge().Execute(context.Background(), connUser, connTenant, connOrigin.String(), testUUID(1).String(), domain.ConnectionJudgmentNotConnected, clientEventID)
	require.NoError(t, err)
	require.Len(t, f.appendP.events, 1)
	ev := f.appendP.events[0]
	assert.Equal(t, domain.EventReadingConnectionJudged, ev.EventType)
	assert.Equal(t, "reading.connection_judged:"+clientEventID, ev.DedupeKey)
	assert.Equal(t, domain.AggregateReadingConnection, ev.AggregateType)
	assert.Equal(t, connOrigin.String(), ev.AggregateID)
	assert.Equal(t, connNow, ev.OccurredAt)
	var p connectionJudgedPayload
	require.NoError(t, json.Unmarshal(ev.Payload, &p))
	assert.Equal(t, "not_connected", p.Judgment)
	assert.Equal(t, 2, p.ThresholdVersion)
	assert.Equal(t, testUUID(1).String(), p.TargetArticleID)
	assert.Equal(t, connNow.Format(time.RFC3339Nano), p.JudgedAt)
}

func TestJudgeConnection_Disabled(t *testing.T) {
	f := newConnFixture()
	f.gate = ConnectionsGate{}
	err := f.judge().Execute(context.Background(), connUser, connTenant, connOrigin.String(), testUUID(1).String(), domain.ConnectionJudgmentConnected, uuid.NewString())
	require.ErrorIs(t, err, domain.ErrReadingConnectionsDisabled)
	assert.Zero(t, f.snap.calls)
}

func TestJudgeConnection_InvalidInput(t *testing.T) {
	f := newConnFixture()
	f.snap.snap = domain.ReadingConnectionsSnapshot{Connections: []domain.ReadingConnection{{OriginArticleID: connOrigin, TargetArticleID: testUUID(1)}}}
	o, tg, ce := connOrigin.String(), testUUID(1).String(), uuid.NewString()
	cases := map[string][]string{
		"bad origin":    {"x", tg, domain.ConnectionJudgmentConnected, ce},
		"bad target":    {o, "x", domain.ConnectionJudgmentConnected, ce},
		"empty verdict": {o, tg, "", ce},
		"odd verdict":   {o, tg, "maybe", ce},
		"bad client id": {o, tg, domain.ConnectionJudgmentConnected, "nope"},
	}
	for name, c := range cases {
		err := f.judge().Execute(context.Background(), connUser, connTenant, c[0], c[1], c[2], c[3])
		require.ErrorIs(t, err, domain.ErrInvalidAnnotationInput, name)
	}
	assert.Empty(t, f.appendP.events)
}

func TestJudgeConnection_ImmediatelyAfterFirstComputeSucceeds(t *testing.T) {
	f := newConnFixture()
	f.reads.reads = []domain.ReadingSourceEntry{readEntry(1, 10)}
	f.sim.res = reading_connection_port.CandidateSimilarityResult{SeedIndexed: true, Results: []reading_connection_port.SimilarArticle{similar(1, 0.9)}}
	got, err := f.list().Execute(context.Background(), connUser, connTenant, connOrigin.String())
	require.NoError(t, err)
	require.Len(t, got, 1)

	// The read model is still empty (projector lag) when the judgment arrives.
	before := f.snap.calls
	err = f.judge().Execute(context.Background(), connUser, connTenant, connOrigin.String(), testUUID(1).String(), domain.ConnectionJudgmentConnected, uuid.NewString())
	require.NoError(t, err)
	assert.Equal(t, before, f.snap.calls, "judge must not consult the read model")
	assert.Equal(t, domain.EventReadingConnectionJudged, f.appendP.events[len(f.appendP.events)-1].EventType)
}
