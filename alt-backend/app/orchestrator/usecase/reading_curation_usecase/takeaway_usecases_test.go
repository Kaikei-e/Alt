package reading_curation_usecase

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/domain"
	"alt/orchestrator/port/reading_curation_port"
)

type fakeTakeawayStore struct {
	rows       []domain.ArticleAnnotation // created_at DESC
	themes     map[uuid.UUID][]string
	lastQuery  reading_curation_port.TakeawayQuery
	queryCalls int
}

func (f *fakeTakeawayStore) ListTakeaways(_ context.Context, _ uuid.UUID, q reading_curation_port.TakeawayQuery) ([]domain.ArticleAnnotation, error) {
	f.lastQuery = q
	f.queryCalls++
	var out []domain.ArticleAnnotation
	for _, r := range f.rows {
		if q.CursorCreatedAt != nil {
			if r.CreatedAt.After(*q.CursorCreatedAt) {
				continue
			}
			if r.CreatedAt.Equal(*q.CursorCreatedAt) && r.AnnotationID.String() <= q.CursorAnnotationID.String() {
				continue
			}
		}
		out = append(out, r)
		if int64(len(out)) >= int64(q.Limit) {
			break
		}
	}
	return out, nil
}

func (f *fakeTakeawayStore) GetAnnotationsByIDs(_ context.Context, _ uuid.UUID, ids []uuid.UUID) ([]domain.ArticleAnnotation, error) {
	var out []domain.ArticleAnnotation
	for _, r := range f.rows {
		for _, id := range ids {
			if r.AnnotationID == id {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

func (f *fakeTakeawayStore) ListThemeIDsForArticles(_ context.Context, _ uuid.UUID, _ []uuid.UUID) (map[uuid.UUID][]string, error) {
	return f.themes, nil
}

type fakeLookup struct {
	titles map[uuid.UUID]string
}

func (f *fakeLookup) LookupArticleSource(_ context.Context, articleID string, _ uuid.UUID) (domain.ArticleSource, error) {
	id := uuid.MustParse(articleID)
	if t, ok := f.titles[id]; ok {
		return domain.ArticleSource{Title: t, URL: "https://example.com/" + articleID}, nil
	}
	return domain.ArticleSource{}, nil
}

type fakeConnReads struct {
	reads     []domain.ReadingSourceEntry
	snapshot  domain.ReadingConnectionsSnapshot
	lastFrom  time.Time
	lastTo    time.Time
	lastLimit int32
	lastVer   int
	readCalls int
	connCalls int
}

func (f *fakeConnReads) ListRecentReads(_ context.Context, _ uuid.UUID, from, to time.Time, limit int32) ([]domain.ReadingSourceEntry, error) {
	f.readCalls++
	f.lastFrom, f.lastTo, f.lastLimit = from, to, limit
	return f.reads, nil
}

func (f *fakeConnReads) ListReadingConnections(_ context.Context, _ uuid.UUID, _ []uuid.UUID, v int) (domain.ReadingConnectionsSnapshot, error) {
	f.connCalls++
	f.lastVer = v
	return f.snapshot, nil
}

var revisitNow = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func ann(n, article int, ageDays int, stance domain.AnnotationStance) domain.ArticleAnnotation {
	return domain.ArticleAnnotation{
		AnnotationID: testUUID(n),
		ArticleID:    testUUID(1000 + article),
		Stance:       stance,
		Note:         "note",
		CreatedAt:    revisitNow.AddDate(0, 0, -ageDays),
	}
}

func newRevisitUC(t *testing.T, store *fakeTakeawayStore, lookup *fakeLookup, lane RevisitLaneConfig, conn *fakeConnReads) *ListRevisitTakeawaysUsecase {
	t.Helper()
	deps := RevisitDeps{
		Takeaways: store,
		Themes:    store,
		Articles:  lookup,
		Now:       func() time.Time { return revisitNow },
		Lane:      lane,
	}
	if conn != nil {
		deps.Connections = conn
		deps.Reads = conn
	}
	return NewListRevisitTakeawaysUsecase(deps)
}

func TestListRevisit_RejectsBadLocalDate(t *testing.T) {
	uc := newRevisitUC(t, &fakeTakeawayStore{}, &fakeLookup{}, RevisitLaneConfig{}, nil)
	for _, bad := range []string{"", "2026-1-5", "20261128", "2026-11-28T00:00:00Z", "not-a-date", "2026-13-01"} {
		_, err := uc.Execute(context.Background(), uuid.New(), bad, 0)
		require.ErrorIs(t, err, domain.ErrInvalidAnnotationInput, bad)
	}
}

func TestListRevisit_RejectsDatesMoreThanOneDayFromClock(t *testing.T) {
	uc := newRevisitUC(t, &fakeTakeawayStore{}, &fakeLookup{}, RevisitLaneConfig{}, nil)
	for _, bad := range []string{"2026-11-26", "2026-11-30", "2027-01-01"} {
		_, err := uc.Execute(context.Background(), uuid.New(), bad, 0)
		require.ErrorIs(t, err, domain.ErrInvalidAnnotationInput, bad)
	}
	for _, ok := range []string{"2026-11-27", "2026-11-28", "2026-11-29"} {
		_, err := uc.Execute(context.Background(), uuid.New(), ok, 0)
		assert.NoError(t, err, ok)
	}
}

func TestListRevisit_RejectsOutOfRangeUTCOffset(t *testing.T) {
	uc := newRevisitUC(t, &fakeTakeawayStore{}, &fakeLookup{}, RevisitLaneConfig{}, nil)
	for _, bad := range []int32{-841, 841, 100000} {
		_, err := uc.Execute(context.Background(), uuid.New(), "2026-11-28", bad)
		require.ErrorIs(t, err, domain.ErrInvalidAnnotationInput, bad)
	}
	for _, ok := range []int32{-840, 0, 540, 840} {
		_, err := uc.Execute(context.Background(), uuid.New(), "2026-11-28", ok)
		assert.NoError(t, err, ok)
	}
}

// local_date is checked against the clock shifted by the client's offset, not
// against the UTC date.
func TestListRevisit_LocalDateIsCheckedAgainstOffsetShiftedClock(t *testing.T) {
	uc := newRevisitUC(t, &fakeTakeawayStore{}, &fakeLookup{}, RevisitLaneConfig{}, nil)
	_, err := uc.Execute(context.Background(), uuid.New(), "2026-11-30", 840)
	require.NoError(t, err)
	_, err = uc.Execute(context.Background(), uuid.New(), "2026-11-30", 0)
	require.ErrorIs(t, err, domain.ErrInvalidAnnotationInput)
	_, err = uc.Execute(context.Background(), uuid.New(), "2026-11-26", -840)
	require.NoError(t, err)
	_, err = uc.Execute(context.Background(), uuid.New(), "2026-11-26", 0)
	require.ErrorIs(t, err, domain.ErrInvalidAnnotationInput)
}

func TestListRevisit_EnrichesAndReportsCounts(t *testing.T) {
	var rows []domain.ArticleAnnotation
	for i := 1; i <= 10; i++ {
		rows = append(rows, ann(i, i, 100+i, domain.StanceInsight))
	}
	titles := map[uuid.UUID]string{}
	for i := 1; i <= 10; i++ {
		titles[testUUID(1000+i)] = "Title"
	}
	store := &fakeTakeawayStore{rows: rows, themes: map[uuid.UUID][]string{}}
	for _, r := range rows {
		store.themes[r.ArticleID] = []string{"theme-1"}
	}
	uc := newRevisitUC(t, store, &fakeLookup{titles: titles}, RevisitLaneConfig{}, nil)

	res, err := uc.Execute(context.Background(), uuid.New(), "2026-11-28", 0)
	require.NoError(t, err)
	assert.Equal(t, RevisitSelectorVersion, res.SelectorVersion)
	assert.Equal(t, 10, res.TotalCount)
	assert.False(t, res.TotalCountCapped)
	assert.Equal(t, int32(500), store.lastQuery.Limit)
	require.Len(t, res.Items, MaxRevisitItems)
	for _, it := range res.Items {
		assert.Equal(t, ReasonSavedDaysAgo, it.Reason)
		assert.Equal(t, "Title", it.Takeaway.ArticleTitle)
		assert.NotEmpty(t, it.Takeaway.ArticleURL)
		assert.Equal(t, []string{"theme-1"}, it.Takeaway.ThemeIDs)
		assert.Greater(t, it.DaysSinceSaved, 60)
	}
}

func TestListRevisit_CapFlagAtFiveHundred(t *testing.T) {
	var rows []domain.ArticleAnnotation
	for i := 1; i <= 500; i++ {
		rows = append(rows, ann(i, i, 100, domain.StanceInsight))
	}
	uc := newRevisitUC(t, &fakeTakeawayStore{rows: rows}, &fakeLookup{}, RevisitLaneConfig{}, nil)
	res, err := uc.Execute(context.Background(), uuid.New(), "2026-11-28", 0)
	require.NoError(t, err)
	assert.Equal(t, 500, res.TotalCount)
	assert.True(t, res.TotalCountCapped)
}

func TestListRevisit_HiddenCountedButNotSelected(t *testing.T) {
	hidden := revisitNow
	a := ann(1, 1, 100, domain.StanceInsight)
	a.HiddenAt = &hidden
	uc := newRevisitUC(t, &fakeTakeawayStore{rows: []domain.ArticleAnnotation{a}}, &fakeLookup{}, RevisitLaneConfig{}, nil)
	res, err := uc.Execute(context.Background(), uuid.New(), "2026-11-28", 0)
	require.NoError(t, err)
	assert.Empty(t, res.Items)
	assert.Equal(t, 1, res.TotalCount)
}

func TestListRevisit_LaneOffDoesNotTouchConnections(t *testing.T) {
	conn := &fakeConnReads{}
	uc := newRevisitUC(t, &fakeTakeawayStore{rows: []domain.ArticleAnnotation{ann(1, 1, 100, domain.StanceInsight)}}, &fakeLookup{}, RevisitLaneConfig{}, conn)
	_, err := uc.Execute(context.Background(), uuid.New(), "2026-11-28", 0)
	require.NoError(t, err)
	assert.Zero(t, conn.readCalls)
	assert.Zero(t, conn.connCalls)
}

func TestListRevisit_LaneOnSelectsRelatedRecentRead(t *testing.T) {
	origin := testUUID(2001)
	target := testUUID(1001)
	notConnectedTarget := testUUID(1002)
	rows := []domain.ArticleAnnotation{
		ann(1, 1, 40, domain.StanceInsight),
		ann(2, 2, 41, domain.StanceInsight),
	}
	conn := &fakeConnReads{
		reads: []domain.ReadingSourceEntry{{ArticleID: origin, FirstReadAt: revisitNow.Add(-time.Hour)}},
		snapshot: domain.ReadingConnectionsSnapshot{Connections: []domain.ReadingConnection{
			{OriginArticleID: origin, TargetArticleID: notConnectedTarget, Rank: 1, Judgment: domain.ConnectionJudgmentNotConnected},
			{OriginArticleID: origin, TargetArticleID: target, Rank: 2, Judgment: domain.ConnectionJudgmentConnected},
		}},
	}
	lookup := &fakeLookup{titles: map[uuid.UUID]string{origin: "Origin Title", target: "Target Title"}}
	uc := newRevisitUC(t, &fakeTakeawayStore{rows: rows}, lookup, RevisitLaneConfig{Enabled: true, ThresholdVersion: 3}, conn)

	res, err := uc.Execute(context.Background(), uuid.New(), "2026-11-28", 0)
	require.NoError(t, err)
	assert.Equal(t, 3, conn.lastVer)
	assert.Equal(t, revisitNow.Add(-48*time.Hour), conn.lastFrom)
	assert.Equal(t, revisitNow, conn.lastTo)
	require.NotEmpty(t, res.Items)
	var related []RevisitItem
	for _, it := range res.Items {
		if it.Reason == ReasonRelatedRecentRead {
			related = append(related, it)
		}
	}
	require.Len(t, related, 1)
	assert.Equal(t, testUUID(1), related[0].Takeaway.Annotation.AnnotationID)
	assert.Equal(t, origin, related[0].RelatedArticleID)
	assert.Equal(t, "Origin Title", related[0].RelatedArticleTitle)
}

func TestListRevisit_LaneEnabledWithoutPortsPanics(t *testing.T) {
	assert.Panics(t, func() {
		NewListRevisitTakeawaysUsecase(RevisitDeps{
			Takeaways: &fakeTakeawayStore{}, Themes: &fakeTakeawayStore{}, Articles: &fakeLookup{},
			Now: func() time.Time { return revisitNow }, Lane: RevisitLaneConfig{Enabled: true, ThresholdVersion: 1},
		})
	})
}

func TestListTakeaways_PaginatesWithOpaqueToken(t *testing.T) {
	var rows []domain.ArticleAnnotation
	for i := 1; i <= 7; i++ {
		rows = append(rows, ann(i, i, i, domain.StanceInsight))
	}
	store := &fakeTakeawayStore{rows: rows}
	uc := NewListTakeawaysUsecase(store, store, &fakeLookup{})

	p1, err := uc.Execute(context.Background(), uuid.New(), 3, "")
	require.NoError(t, err)
	require.Len(t, p1.Items, 3)
	assert.Equal(t, int32(4), store.lastQuery.Limit, "asks for one extra row to detect another page")
	require.NotEmpty(t, p1.NextPageToken)

	p2, err := uc.Execute(context.Background(), uuid.New(), 3, p1.NextPageToken)
	require.NoError(t, err)
	require.Len(t, p2.Items, 3)
	p3, err := uc.Execute(context.Background(), uuid.New(), 3, p2.NextPageToken)
	require.NoError(t, err)
	require.Len(t, p3.Items, 1)
	assert.Empty(t, p3.NextPageToken)

	var got []uuid.UUID
	for _, p := range []*TakeawayPage{p1, p2, p3} {
		for _, it := range p.Items {
			got = append(got, it.Annotation.AnnotationID)
		}
	}
	require.Len(t, got, 7)
	want := make([]uuid.UUID, 0, 7)
	for _, r := range rows {
		want = append(want, r.AnnotationID)
	}
	assert.Equal(t, want, got)
}

func TestListTakeaways_PageSizeDefaultsAndClamps(t *testing.T) {
	store := &fakeTakeawayStore{}
	uc := NewListTakeawaysUsecase(store, store, &fakeLookup{})
	_, err := uc.Execute(context.Background(), uuid.New(), 0, "")
	require.NoError(t, err)
	assert.Equal(t, int32(31), store.lastQuery.Limit)
	_, err = uc.Execute(context.Background(), uuid.New(), 500, "")
	require.NoError(t, err)
	assert.Equal(t, int32(51), store.lastQuery.Limit)
	_, err = uc.Execute(context.Background(), uuid.New(), -3, "")
	require.NoError(t, err)
	assert.Equal(t, int32(31), store.lastQuery.Limit)
}

func TestListTakeaways_IncludesHiddenAndRejectsBadToken(t *testing.T) {
	hidden := revisitNow
	a := ann(1, 1, 1, domain.StanceInsight)
	a.HiddenAt = &hidden
	store := &fakeTakeawayStore{rows: []domain.ArticleAnnotation{a}}
	uc := NewListTakeawaysUsecase(store, store, &fakeLookup{})
	p, err := uc.Execute(context.Background(), uuid.New(), 30, "")
	require.NoError(t, err)
	require.Len(t, p.Items, 1)
	assert.NotNil(t, p.Items[0].Annotation.HiddenAt)

	for _, bad := range []string{"%%%", "e30", "bm90LWpzb24"} {
		_, err := uc.Execute(context.Background(), uuid.New(), 30, bad)
		require.ErrorIs(t, err, domain.ErrInvalidAnnotationInput, bad)
	}
}

func TestHideTakeaway_AppendsEventForOwnedAnnotation(t *testing.T) {
	a := ann(1, 1, 5, domain.StanceInsight)
	store := &fakeTakeawayStore{rows: []domain.ArticleAnnotation{a}}
	port := &fakeAppendPort{}
	uc := NewHideTakeawayUsecase(port, store, func() time.Time { return revisitNow })

	user, tenant := uuid.New(), uuid.New()
	err := uc.Execute(context.Background(), user, tenant, a.AnnotationID.String(), uuid.New().String())
	require.NoError(t, err)
	require.Len(t, port.events, 1)
	ev := port.events[0]
	assert.Equal(t, domain.EventReadingAnnotationHidden, ev.EventType)
	assert.Equal(t, domain.AggregateReadingAnnotation, ev.AggregateType)
	assert.Equal(t, a.AnnotationID.String(), ev.AggregateID)
	assert.Equal(t, "reading.annotation_hidden:"+a.AnnotationID.String(), ev.DedupeKey)
	assert.Equal(t, revisitNow, ev.OccurredAt)
	assert.Equal(t, tenant, ev.TenantID)
	var payload map[string]string
	require.NoError(t, json.Unmarshal(ev.Payload, &payload))
	assert.Equal(t, a.AnnotationID.String(), payload["annotation_id"])
	assert.Equal(t, revisitNow.Format(time.RFC3339Nano), payload["hidden_at"])
}

func TestHideTakeaway_UnownedOrMissingIsNotFound(t *testing.T) {
	port := &fakeAppendPort{}
	uc := NewHideTakeawayUsecase(port, &fakeTakeawayStore{}, func() time.Time { return revisitNow })
	err := uc.Execute(context.Background(), uuid.New(), uuid.New(), uuid.NewString(), uuid.NewString())
	require.ErrorIs(t, err, domain.ErrTakeawayNotFound)
	assert.Empty(t, port.events)
}

func TestHideTakeaway_ValidatesIDs(t *testing.T) {
	uc := NewHideTakeawayUsecase(&fakeAppendPort{}, &fakeTakeawayStore{}, func() time.Time { return revisitNow })
	require.ErrorIs(t, uc.Execute(context.Background(), uuid.New(), uuid.New(), "nope", uuid.NewString()), domain.ErrInvalidAnnotationInput)
	require.ErrorIs(t, uc.Execute(context.Background(), uuid.New(), uuid.New(), uuid.NewString(), "nope"), domain.ErrInvalidAnnotationInput)
	require.ErrorIs(t, uc.Execute(context.Background(), uuid.Nil, uuid.New(), uuid.NewString(), uuid.NewString()), domain.ErrInvalidAnnotationInput)
}

func TestResolveQuestion_AppendsEventWithSanitizedNote(t *testing.T) {
	a := ann(1, 1, 5, domain.StanceQuestion)
	store := &fakeTakeawayStore{rows: []domain.ArticleAnnotation{a}}
	port := &fakeAppendPort{}
	uc := NewResolveTakeawayQuestionUsecase(port, store, func() time.Time { return revisitNow })

	err := uc.Execute(context.Background(), uuid.New(), uuid.New(), a.AnnotationID.String(), "  answered\x00 here ", uuid.NewString())
	require.NoError(t, err)
	require.Len(t, port.events, 1)
	ev := port.events[0]
	assert.Equal(t, domain.EventReadingAnnotationResolved, ev.EventType)
	assert.Equal(t, "reading.annotation_resolved:"+a.AnnotationID.String(), ev.DedupeKey)
	var payload map[string]string
	require.NoError(t, json.Unmarshal(ev.Payload, &payload))
	assert.Equal(t, "answered here", payload["resolution_note"])
	assert.Equal(t, revisitNow.Format(time.RFC3339Nano), payload["resolved_at"])
}

func TestResolveQuestion_RejectsNonQuestionAndLongNoteAndUnowned(t *testing.T) {
	insight := ann(1, 1, 5, domain.StanceInsight)
	question := ann(2, 2, 5, domain.StanceQuestion)
	store := &fakeTakeawayStore{rows: []domain.ArticleAnnotation{insight, question}}
	port := &fakeAppendPort{}
	uc := NewResolveTakeawayQuestionUsecase(port, store, func() time.Time { return revisitNow })

	err := uc.Execute(context.Background(), uuid.New(), uuid.New(), insight.AnnotationID.String(), "", uuid.NewString())
	require.ErrorIs(t, err, domain.ErrInvalidAnnotationInput)

	long := make([]rune, domain.MaxCurationTextRunes+1)
	for i := range long {
		long[i] = 'a'
	}
	err = uc.Execute(context.Background(), uuid.New(), uuid.New(), question.AnnotationID.String(), string(long), uuid.NewString())
	require.ErrorIs(t, err, domain.ErrInvalidAnnotationInput)

	err = uc.Execute(context.Background(), uuid.New(), uuid.New(), uuid.NewString(), "", uuid.NewString())
	require.ErrorIs(t, err, domain.ErrTakeawayNotFound)

	assert.Empty(t, port.events)
}
