package reading

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/domain"
	readingv1 "alt/gen/proto/alt/reading/v1"
	"alt/orchestrator/port/reading_curation_port"
	"alt/orchestrator/usecase/reading_curation_usecase"
)

type fakeTakeawayStore struct {
	rows []domain.ArticleAnnotation
}

func (f *fakeTakeawayStore) ListTakeaways(_ context.Context, _ uuid.UUID, q reading_curation_port.TakeawayQuery) ([]domain.ArticleAnnotation, error) {
	if int64(len(f.rows)) > int64(q.Limit) {
		return f.rows[:q.Limit], nil
	}
	return f.rows, nil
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

func (f *fakeTakeawayStore) ListThemeIDsForArticles(_ context.Context, _ uuid.UUID, ids []uuid.UUID) (map[uuid.UUID][]string, error) {
	out := map[uuid.UUID][]string{}
	for _, id := range ids {
		out[id] = []string{"theme-a"}
	}
	return out, nil
}

type fakeTitleLookup struct{}

func (fakeTitleLookup) LookupArticleSource(_ context.Context, articleID string, _ uuid.UUID) (domain.ArticleSource, error) {
	return domain.ArticleSource{Title: "Title " + articleID[:4], URL: "https://example.com/" + articleID}, nil
}

var takeawayNow = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func newTakeawayTestHandler(t *testing.T, store *fakeTakeawayStore) (*Handler, *fakeAppendPort) {
	t.Helper()
	appendPort := &fakeAppendPort{}
	clock := func() time.Time { return takeawayNow }
	h := newThemeTestHandler(appendPort, &fakeListThemesPort{}, &fakeGetThemePort{}).WithTakeawayUsecases(
		reading_curation_usecase.NewListRevisitTakeawaysUsecase(reading_curation_usecase.RevisitDeps{
			Takeaways: store, Themes: store, Articles: fakeTitleLookup{}, Now: clock,
		}),
		reading_curation_usecase.NewListTakeawaysUsecase(store, store, fakeTitleLookup{}),
		reading_curation_usecase.NewHideTakeawayUsecase(appendPort, store, clock),
		reading_curation_usecase.NewResolveTakeawayQuestionUsecase(appendPort, store, clock),
	)
	return h, appendPort
}

func takeawayRow(n int, stance domain.AnnotationStance, ageDays int) domain.ArticleAnnotation {
	return domain.ArticleAnnotation{
		AnnotationID: uuid.MustParse("00000000-0000-4000-8000-" + padN(n)),
		ArticleID:    uuid.MustParse("00000000-0000-4000-9000-" + padN(n)),
		Stance:       stance,
		Note:         "note",
		CreatedAt:    takeawayNow.AddDate(0, 0, -ageDays),
	}
}

func padN(n int) string {
	s := "000000000000"
	d := []byte(s)
	for i := len(d) - 1; n > 0 && i >= 0; i-- {
		d[i] = byte('0' + n%10)
		n /= 10
	}
	return string(d)
}

func TestSurfaceFromProto_AcceptsNewSurfaces(t *testing.T) {
	cases := map[readingv1.ReadingSurface]domain.ReadingSurface{
		readingv1.ReadingSurface_READING_SURFACE_TODAY_REVISIT:  domain.ReadingSurfaceTodayRevisit,
		readingv1.ReadingSurface_READING_SURFACE_TODAY_QUEUE:    domain.ReadingSurfaceTodayQueue,
		readingv1.ReadingSurface_READING_SURFACE_THEME_PAGE:     domain.ReadingSurfaceThemePage,
		readingv1.ReadingSurface_READING_SURFACE_TAKEAWAY_INDEX: domain.ReadingSurfaceTakeawayIndex,
	}
	for in, want := range cases {
		got := surfaceFromProto(in)
		assert.Equal(t, want, got)
		assert.True(t, got.IsValid())
	}
}

func TestHandler_TakeawayRPCs_RequireAuth(t *testing.T) {
	h, _ := newTakeawayTestHandler(t, &fakeTakeawayStore{})
	ctx := context.Background()

	_, err := h.ListRevisitTakeaways(ctx, connect.NewRequest(&readingv1.ListRevisitTakeawaysRequest{LocalDate: "2026-11-28"}))
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	_, err = h.ListTakeaways(ctx, connect.NewRequest(&readingv1.ListTakeawaysRequest{}))
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	_, err = h.HideTakeawayFromRevisit(ctx, connect.NewRequest(&readingv1.HideTakeawayFromRevisitRequest{}))
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	_, err = h.ResolveTakeawayQuestion(ctx, connect.NewRequest(&readingv1.ResolveTakeawayQuestionRequest{}))
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

func TestHandler_ListRevisitTakeaways_MapsItems(t *testing.T) {
	var rows []domain.ArticleAnnotation
	for i := 1; i <= 6; i++ {
		rows = append(rows, takeawayRow(i, domain.StanceInsight, 100+i))
	}
	rows = append(rows, takeawayRow(9, domain.StanceQuestion, 5))
	h, _ := newTakeawayTestHandler(t, &fakeTakeawayStore{rows: rows})

	resp, err := h.ListRevisitTakeaways(authenticatedContext(t), connect.NewRequest(&readingv1.ListRevisitTakeawaysRequest{LocalDate: "2026-11-28"}))
	require.NoError(t, err)
	assert.Equal(t, int32(1), resp.Msg.GetSelectorVersion())
	assert.Equal(t, int32(7), resp.Msg.GetTotalCount())
	assert.False(t, resp.Msg.GetTotalCountCapped())
	require.NotEmpty(t, resp.Msg.GetItems())
	first := resp.Msg.GetItems()[0]
	assert.Equal(t, readingv1.RevisitReason_REVISIT_REASON_OPEN_QUESTION, first.GetReason())
	assert.Equal(t, int32(5), first.GetDaysSinceSaved())
	assert.NotEmpty(t, first.GetTakeaway().GetArticleTitle())
	assert.NotEmpty(t, first.GetTakeaway().GetArticleUrl())
	assert.Equal(t, []string{"theme-a"}, first.GetTakeaway().GetThemeIds())
	assert.Equal(t, rows[len(rows)-1].AnnotationID.String(), first.GetTakeaway().GetAnnotation().GetAnnotationId())
}

func TestHandler_ListRevisitTakeaways_BadDateIsInvalidArgument(t *testing.T) {
	h, _ := newTakeawayTestHandler(t, &fakeTakeawayStore{})
	for _, bad := range []string{"", "yesterday", "2026-11-20", "2026-12-25"} {
		_, err := h.ListRevisitTakeaways(authenticatedContext(t), connect.NewRequest(&readingv1.ListRevisitTakeawaysRequest{LocalDate: bad}))
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), bad)
	}
}

func TestHandler_ListRevisitTakeaways_UTCOffsetOutOfRangeIsInvalidArgument(t *testing.T) {
	h, _ := newTakeawayTestHandler(t, &fakeTakeawayStore{})
	for _, bad := range []int32{-841, 841} {
		_, err := h.ListRevisitTakeaways(authenticatedContext(t), connect.NewRequest(&readingv1.ListRevisitTakeawaysRequest{LocalDate: "2026-11-28", UtcOffsetMinutes: bad}))
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), bad)
	}
	_, err := h.ListRevisitTakeaways(authenticatedContext(t), connect.NewRequest(&readingv1.ListRevisitTakeawaysRequest{LocalDate: "2026-11-28", UtcOffsetMinutes: 540}))
	assert.NoError(t, err)
}

func TestHandler_ListTakeaways_PagesAndMapsHiddenResolved(t *testing.T) {
	hidden := takeawayNow
	rows := []domain.ArticleAnnotation{takeawayRow(1, domain.StanceInsight, 1), takeawayRow(2, domain.StanceQuestion, 2), takeawayRow(3, domain.StanceInsight, 3)}
	rows[1].HiddenAt = &hidden
	rows[1].ResolvedAt = &hidden
	rows[1].ResolutionNote = "done"
	h, _ := newTakeawayTestHandler(t, &fakeTakeawayStore{rows: rows})

	resp, err := h.ListTakeaways(authenticatedContext(t), connect.NewRequest(&readingv1.ListTakeawaysRequest{PageSize: 2}))
	require.NoError(t, err)
	require.Len(t, resp.Msg.GetItems(), 2)
	assert.NotEmpty(t, resp.Msg.GetNextPageToken())
	second := resp.Msg.GetItems()[1]
	assert.NotNil(t, second.GetHiddenAt())
	assert.NotNil(t, second.GetResolvedAt())
	assert.Equal(t, "done", second.GetResolutionNote())

	_, err = h.ListTakeaways(authenticatedContext(t), connect.NewRequest(&readingv1.ListTakeawaysRequest{PageToken: "garbage!"}))
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestHandler_HideTakeaway_CodesAndEvent(t *testing.T) {
	row := takeawayRow(1, domain.StanceInsight, 1)
	h, appendPort := newTakeawayTestHandler(t, &fakeTakeawayStore{rows: []domain.ArticleAnnotation{row}})

	_, err := h.HideTakeawayFromRevisit(authenticatedContext(t), connect.NewRequest(&readingv1.HideTakeawayFromRevisitRequest{
		AnnotationId: uuid.NewString(), ClientEventId: uuid.NewString(),
	}))
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err), "not owned or missing")

	_, err = h.HideTakeawayFromRevisit(authenticatedContext(t), connect.NewRequest(&readingv1.HideTakeawayFromRevisitRequest{
		AnnotationId: "bad", ClientEventId: uuid.NewString(),
	}))
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	assert.Empty(t, appendPort.events)

	_, err = h.HideTakeawayFromRevisit(authenticatedContext(t), connect.NewRequest(&readingv1.HideTakeawayFromRevisitRequest{
		AnnotationId: row.AnnotationID.String(), ClientEventId: uuid.NewString(),
	}))
	require.NoError(t, err)
	require.Len(t, appendPort.events, 1)
	assert.Equal(t, domain.EventReadingAnnotationHidden, appendPort.events[0].EventType)
}

func TestHandler_ResolveTakeawayQuestion_CodesAndEvent(t *testing.T) {
	q := takeawayRow(1, domain.StanceQuestion, 1)
	ins := takeawayRow(2, domain.StanceInsight, 1)
	h, appendPort := newTakeawayTestHandler(t, &fakeTakeawayStore{rows: []domain.ArticleAnnotation{q, ins}})

	_, err := h.ResolveTakeawayQuestion(authenticatedContext(t), connect.NewRequest(&readingv1.ResolveTakeawayQuestionRequest{
		AnnotationId: ins.AnnotationID.String(), ClientEventId: uuid.NewString(),
	}))
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "non-question")

	_, err = h.ResolveTakeawayQuestion(authenticatedContext(t), connect.NewRequest(&readingv1.ResolveTakeawayQuestionRequest{
		AnnotationId: uuid.NewString(), ClientEventId: uuid.NewString(),
	}))
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))

	_, err = h.ResolveTakeawayQuestion(authenticatedContext(t), connect.NewRequest(&readingv1.ResolveTakeawayQuestionRequest{
		AnnotationId: q.AnnotationID.String(), ResolutionNote: "answered", ClientEventId: uuid.NewString(),
	}))
	require.NoError(t, err)
	require.Len(t, appendPort.events, 1)
	assert.Equal(t, domain.EventReadingAnnotationResolved, appendPort.events[0].EventType)
}

func TestHandler_TakeawayRPCs_PanicWhenUnwired(t *testing.T) {
	h := newThemeTestHandler(&fakeAppendPort{}, &fakeListThemesPort{}, &fakeGetThemePort{})
	assert.Panics(t, func() {
		_, _ = h.ListRevisitTakeaways(authenticatedContext(t), connect.NewRequest(&readingv1.ListRevisitTakeawaysRequest{LocalDate: "2026-11-18"}))
	})
}
