package sovereign_client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	sovereignv1 "alt/gen/proto/services/sovereign/v1"
	"alt/gen/proto/services/sovereign/v1/sovereignv1connect"
)

type fakeTakeawaySovereign struct {
	sovereignv1connect.UnimplementedKnowledgeSovereignServiceHandler
	annotations []*sovereignv1.ReadingAnnotationEntry
	themeIDs    []*sovereignv1.ArticleThemeIds
	conns       *sovereignv1.ListReadingConnectionsResponse

	lastAnnReq     *sovereignv1.ListReadingAnnotationsRequest
	lastSourcesReq *sovereignv1.ListReadingSourcesInWindowRequest
	lastConnReq    *sovereignv1.ListReadingConnectionsRequest
}

func (f *fakeTakeawaySovereign) ListReadingAnnotations(_ context.Context, r *connect.Request[sovereignv1.ListReadingAnnotationsRequest]) (*connect.Response[sovereignv1.ListReadingAnnotationsResponse], error) {
	f.lastAnnReq = r.Msg
	return connect.NewResponse(&sovereignv1.ListReadingAnnotationsResponse{Annotations: f.annotations}), nil
}

func (f *fakeTakeawaySovereign) ListReadingSourcesInWindow(_ context.Context, r *connect.Request[sovereignv1.ListReadingSourcesInWindowRequest]) (*connect.Response[sovereignv1.ListReadingSourcesInWindowResponse], error) {
	f.lastSourcesReq = r.Msg
	return connect.NewResponse(&sovereignv1.ListReadingSourcesInWindowResponse{}), nil
}

func (f *fakeTakeawaySovereign) ListReadingThemeIdsForArticles(_ context.Context, _ *connect.Request[sovereignv1.ListReadingThemeIdsForArticlesRequest]) (*connect.Response[sovereignv1.ListReadingThemeIdsForArticlesResponse], error) {
	return connect.NewResponse(&sovereignv1.ListReadingThemeIdsForArticlesResponse{Entries: f.themeIDs}), nil
}

func (f *fakeTakeawaySovereign) ListReadingConnections(_ context.Context, r *connect.Request[sovereignv1.ListReadingConnectionsRequest]) (*connect.Response[sovereignv1.ListReadingConnectionsResponse], error) {
	f.lastConnReq = r.Msg
	return connect.NewResponse(f.conns), nil
}

func newTakeawayClient(t *testing.T, srv *fakeTakeawaySovereign) *Client {
	t.Helper()
	mux := http.NewServeMux()
	path, handler := sovereignv1connect.NewKnowledgeSovereignServiceHandler(srv)
	mux.Handle(path, handler)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return NewClient(ts.URL, true)
}

func TestClient_QueryReadingAnnotations_MapsCursorFiltersAndStatus(t *testing.T) {
	annID, artID := uuid.New(), uuid.New()
	created := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	hidden := created.Add(time.Hour)
	srv := &fakeTakeawaySovereign{annotations: []*sovereignv1.ReadingAnnotationEntry{{
		AnnotationId:   annID.String(),
		ArticleId:      artID.String(),
		Stance:         "question",
		CreatedAt:      timestamppb.New(created),
		HiddenAt:       timestamppb.New(hidden),
		ResolutionNote: "answered",
	}}}
	c := newTakeawayClient(t, srv)

	cursorID := uuid.New()
	rows, err := c.QueryReadingAnnotations(context.Background(), uuid.New(), ReadingAnnotationsQuery{
		Limit:              31,
		CursorCreatedAt:    &created,
		CursorAnnotationID: cursorID.String(),
		AnnotationIDs:      []uuid.UUID{annID},
	})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.NotNil(t, rows[0].HiddenAt)
	assert.Equal(t, hidden, *rows[0].HiddenAt)
	assert.Nil(t, rows[0].ResolvedAt)
	assert.Equal(t, "answered", rows[0].ResolutionNote)

	assert.Equal(t, int32(31), srv.lastAnnReq.GetLimit())
	assert.Equal(t, created, srv.lastAnnReq.GetCursorCreatedAt().AsTime())
	assert.Equal(t, cursorID.String(), srv.lastAnnReq.GetCursorAnnotationId())
	assert.Equal(t, []string{annID.String()}, srv.lastAnnReq.GetAnnotationIds())
}

func TestClient_QueryReadingAnnotations_OmitsCursorWhenAbsent(t *testing.T) {
	srv := &fakeTakeawaySovereign{}
	c := newTakeawayClient(t, srv)
	_, err := c.QueryReadingAnnotations(context.Background(), uuid.New(), ReadingAnnotationsQuery{Limit: 500})
	require.NoError(t, err)
	assert.Nil(t, srv.lastAnnReq.GetCursorCreatedAt())
	assert.Empty(t, srv.lastAnnReq.GetCursorAnnotationId())
}

func TestClient_ListRecentReadingSources_PassesLimitAndOrder(t *testing.T) {
	srv := &fakeTakeawaySovereign{}
	c := newTakeawayClient(t, srv)
	from := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	_, err := c.ListRecentReadingSources(context.Background(), uuid.New(), from, from.Add(48*time.Hour), 50, true)
	require.NoError(t, err)
	assert.Equal(t, int32(50), srv.lastSourcesReq.GetLimit())
	assert.True(t, srv.lastSourcesReq.GetNewestFirst())
}

func TestClient_ListReadingThemeIDsForArticles(t *testing.T) {
	a, th := uuid.New(), uuid.New()
	srv := &fakeTakeawaySovereign{themeIDs: []*sovereignv1.ArticleThemeIds{{ArticleId: a.String(), ThemeIds: []string{th.String()}}}}
	c := newTakeawayClient(t, srv)
	got, err := c.ListReadingThemeIDsForArticles(context.Background(), uuid.New(), []uuid.UUID{a})
	require.NoError(t, err)
	assert.Equal(t, map[uuid.UUID][]string{a: {th.String()}}, got)
}

func TestClient_ListReadingThemeIDsForArticles_EmptyInputSkipsRPC(t *testing.T) {
	srv := &fakeTakeawaySovereign{}
	c := newTakeawayClient(t, srv)
	got, err := c.ListReadingThemeIDsForArticles(context.Background(), uuid.New(), nil)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestClient_ListReadingConnections(t *testing.T) {
	origin, target := uuid.New(), uuid.New()
	proposed := time.Date(2026, 11, 27, 8, 0, 0, 0, time.UTC)
	judged := proposed.Add(time.Hour)
	srv := &fakeTakeawaySovereign{conns: &sovereignv1.ListReadingConnectionsResponse{
		Connections: []*sovereignv1.ReadingConnectionEntry{{
			OriginArticleId:  origin.String(),
			TargetArticleId:  target.String(),
			ThresholdVersion: 2,
			Similarity:       0.81,
			Representation:   "first_chunk",
			Rank:             1,
			ProposedAt:       timestamppb.New(proposed),
			Judgment:         "connected",
			JudgedAt:         timestamppb.New(judged),
		}},
		EvaluatedOriginArticleIds: []string{origin.String()},
	}}
	c := newTakeawayClient(t, srv)

	res, err := c.ListReadingConnections(context.Background(), uuid.New(), []uuid.UUID{origin}, 2)
	require.NoError(t, err)
	require.Len(t, res.Connections, 1)
	got := res.Connections[0]
	assert.Equal(t, origin, got.OriginArticleID)
	assert.Equal(t, target, got.TargetArticleID)
	assert.Equal(t, 2, got.ThresholdVersion)
	assert.InDelta(t, 0.81, got.Similarity, 1e-9)
	assert.Equal(t, "connected", got.Judgment)
	require.NotNil(t, got.JudgedAt)
	assert.Equal(t, judged, *got.JudgedAt)
	assert.Equal(t, []uuid.UUID{origin}, res.EvaluatedOriginArticleIDs)
	assert.Equal(t, int32(2), srv.lastConnReq.GetThresholdVersion())
}

func TestClient_TakeawayCalls_DisabledClientErrors(t *testing.T) {
	c := NewClient("", false)
	_, err := c.QueryReadingAnnotations(context.Background(), uuid.New(), ReadingAnnotationsQuery{})
	require.ErrorIs(t, err, ErrSovereignDisabled)
	_, err = c.ListReadingConnections(context.Background(), uuid.New(), nil, 1)
	require.ErrorIs(t, err, ErrSovereignDisabled)
}
