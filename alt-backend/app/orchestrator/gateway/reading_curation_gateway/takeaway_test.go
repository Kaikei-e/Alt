package reading_curation_gateway

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/orchestrator/port/reading_curation_port"
	"alt/shared/driver/sovereign_client"
)

type fakeClient struct {
	rows      []sovereign_client.ReadingAnnotationRow
	lastQuery sovereign_client.ReadingAnnotationsQuery
	themes    map[uuid.UUID][]string
}

func (f *fakeClient) ListReadingAnnotations(context.Context, uuid.UUID, []uuid.UUID, int32) ([]sovereign_client.ReadingAnnotationRow, error) {
	return f.rows, nil
}

func (f *fakeClient) QueryReadingAnnotations(_ context.Context, _ uuid.UUID, q sovereign_client.ReadingAnnotationsQuery) ([]sovereign_client.ReadingAnnotationRow, error) {
	f.lastQuery = q
	return f.rows, nil
}

func (f *fakeClient) ListReadingThemeCurations(context.Context, uuid.UUID, uuid.UUID, int32) ([]sovereign_client.ReadingThemeCurationRow, error) {
	return nil, nil
}

func (f *fakeClient) ListReadingThemeIDsForArticles(context.Context, uuid.UUID, []uuid.UUID) (map[uuid.UUID][]string, error) {
	return f.themes, nil
}

func TestGateway_ListTakeaways_MapsCursorAndHiddenResolved(t *testing.T) {
	annID, artID := uuid.New(), uuid.New()
	created := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	hidden := created.Add(time.Hour)
	f := &fakeClient{rows: []sovereign_client.ReadingAnnotationRow{{
		AnnotationID: annID, ArticleID: artID, Stance: "question", CreatedAt: created,
		HiddenAt: &hidden, ResolutionNote: "n",
	}}}
	g := NewGateway(f)

	cursorID := uuid.New()
	got, err := g.ListTakeaways(context.Background(), uuid.New(), reading_curation_port.TakeawayQuery{
		Limit: 31, CursorCreatedAt: &created, CursorAnnotationID: cursorID,
	})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, &hidden, got[0].HiddenAt)
	assert.Nil(t, got[0].ResolvedAt)
	assert.Equal(t, "n", got[0].ResolutionNote)
	assert.Equal(t, int32(31), f.lastQuery.Limit)
	assert.Equal(t, cursorID.String(), f.lastQuery.CursorAnnotationID)
	assert.Equal(t, &created, f.lastQuery.CursorCreatedAt)
}

func TestGateway_ListTakeaways_NoCursorSendsNone(t *testing.T) {
	f := &fakeClient{}
	g := NewGateway(f)
	_, err := g.ListTakeaways(context.Background(), uuid.New(), reading_curation_port.TakeawayQuery{Limit: 500})
	require.NoError(t, err)
	assert.Nil(t, f.lastQuery.CursorCreatedAt)
	assert.Empty(t, f.lastQuery.CursorAnnotationID)
}

func TestGateway_GetAnnotationsByIDs_FiltersByIDs(t *testing.T) {
	id := uuid.New()
	f := &fakeClient{rows: []sovereign_client.ReadingAnnotationRow{{AnnotationID: id, ArticleID: uuid.New(), Stance: "insight"}}}
	g := NewGateway(f)
	got, err := g.GetAnnotationsByIDs(context.Background(), uuid.New(), []uuid.UUID{id})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, []uuid.UUID{id}, f.lastQuery.AnnotationIDs)
}

func TestGateway_GetAnnotationsByIDs_EmptyInputSkipsClient(t *testing.T) {
	f := &fakeClient{rows: []sovereign_client.ReadingAnnotationRow{{AnnotationID: uuid.New(), ArticleID: uuid.New()}}}
	g := NewGateway(f)
	got, err := g.GetAnnotationsByIDs(context.Background(), uuid.New(), nil)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestGateway_ListThemeIDsForArticles(t *testing.T) {
	a := uuid.New()
	f := &fakeClient{themes: map[uuid.UUID][]string{a: {"t1"}}}
	g := NewGateway(f)
	got, err := g.ListThemeIDsForArticles(context.Background(), uuid.New(), []uuid.UUID{a})
	require.NoError(t, err)
	assert.Equal(t, []string{"t1"}, got[a])
}

func TestGateway_ListTakeaways_PassesArticleIDFilter(t *testing.T) {
	f := &fakeClient{}
	g := NewGateway(f)
	a, b := uuid.New(), uuid.New()
	_, err := g.ListTakeaways(context.Background(), uuid.New(), reading_curation_port.TakeawayQuery{ArticleIDs: []uuid.UUID{a, b}, Limit: 50})
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{a, b}, f.lastQuery.ArticleIDs)
}
