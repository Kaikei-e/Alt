package handler

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"knowledge-sovereign/driver/sovereign_db"
	sovereignv1 "knowledge-sovereign/gen/proto/services/sovereign/v1"
)

func TestListReadingAnnotations_MapsExtendedFieldsAndForwardsCursor(t *testing.T) {
	userID, annID, artID, cursorID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	created := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	hidden := created.Add(time.Hour)
	resolved := created.Add(2 * time.Hour)

	repo := &mockRepo{readingAnnotations: []sovereign_db.ReadingAnnotation{{
		UserID: userID, AnnotationID: annID, ArticleID: artID, Stance: "question", CreatedAt: created,
		HiddenAt: &hidden, ResolvedAt: &resolved, ResolutionNote: "answered in the RFC",
	}}}
	client, cleanup := setupTestServer(repo)
	defer cleanup()

	resp, err := client.ListReadingAnnotations(context.Background(), connect.NewRequest(&sovereignv1.ListReadingAnnotationsRequest{
		UserId:             userID.String(),
		AnnotationIds:      []string{annID.String()},
		CursorCreatedAt:    timestamppb.New(created),
		CursorAnnotationId: cursorID.String(),
		Limit:              10,
	}))
	require.NoError(t, err)
	got := resp.Msg.GetAnnotations()[0]
	assert.True(t, hidden.Equal(got.GetHiddenAt().AsTime()))
	assert.True(t, resolved.Equal(got.GetResolvedAt().AsTime()))
	assert.Equal(t, "answered in the RFC", got.GetResolutionNote())

	assert.Equal(t, []uuid.UUID{annID}, repo.gotAnnotationParams.AnnotationIDs)
	require.NotNil(t, repo.gotAnnotationParams.CursorCreatedAt)
	assert.True(t, created.Equal(*repo.gotAnnotationParams.CursorCreatedAt))
	require.NotNil(t, repo.gotAnnotationParams.CursorAnnotationID)
	assert.Equal(t, cursorID, *repo.gotAnnotationParams.CursorAnnotationID)
}

func TestListReadingAnnotations_OmitsUnsetHiddenAndResolved(t *testing.T) {
	userID := uuid.New()
	repo := &mockRepo{readingAnnotations: []sovereign_db.ReadingAnnotation{{
		UserID: userID, AnnotationID: uuid.New(), ArticleID: uuid.New(), Stance: "insight", CreatedAt: time.Now(),
	}}}
	client, cleanup := setupTestServer(repo)
	defer cleanup()

	resp, err := client.ListReadingAnnotations(context.Background(), connect.NewRequest(&sovereignv1.ListReadingAnnotationsRequest{UserId: userID.String()}))
	require.NoError(t, err)
	got := resp.Msg.GetAnnotations()[0]
	assert.Nil(t, got.GetHiddenAt())
	assert.Nil(t, got.GetResolvedAt())
}

func TestListReadingAnnotations_RejectsHalfSetOrMalformedCursor(t *testing.T) {
	userID := uuid.New()
	client, cleanup := setupTestServer(&mockRepo{})
	defer cleanup()

	cases := map[string]*sovereignv1.ListReadingAnnotationsRequest{
		"time without id": {UserId: userID.String(), CursorCreatedAt: timestamppb.Now()},
		"id without time": {UserId: userID.String(), CursorAnnotationId: uuid.NewString()},
		"bad cursor id":   {UserId: userID.String(), CursorCreatedAt: timestamppb.Now(), CursorAnnotationId: "nope"},
		"bad annotation":  {UserId: userID.String(), AnnotationIds: []string{"nope"}},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := client.ListReadingAnnotations(context.Background(), connect.NewRequest(req))
			require.Error(t, err)
			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		})
	}
}

func TestListReadingSourcesInWindow_ForwardsLimitAndNewestFirst(t *testing.T) {
	userID := uuid.New()
	repo := &mockRepo{}
	h := NewSovereignHandler(repo)
	from := time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC)

	_, err := h.ListReadingSourcesInWindow(context.Background(), connect.NewRequest(&sovereignv1.ListReadingSourcesInWindowRequest{
		UserId: userID.String(), From: timestamppb.New(from), To: timestamppb.New(from.Add(time.Hour)),
		Limit: 5, NewestFirst: true,
	}))
	require.NoError(t, err)
	assert.Equal(t, 5, repo.gotSourcesLimit)
	assert.True(t, repo.gotSourcesNewestFirst)
}

func TestListReadingThemeIdsForArticles(t *testing.T) {
	userID, artID, themeA, themeB := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	repo := &mockRepo{readingArticleThemes: []sovereign_db.ReadingArticleThemes{{ArticleID: artID, ThemeIDs: []uuid.UUID{themeA, themeB}}}}
	h := NewSovereignHandler(repo)

	resp, err := h.ListReadingThemeIdsForArticles(context.Background(), connect.NewRequest(&sovereignv1.ListReadingThemeIdsForArticlesRequest{
		UserId: userID.String(), ArticleIds: []string{artID.String()},
	}))
	require.NoError(t, err)
	require.Len(t, resp.Msg.GetEntries(), 1)
	assert.Equal(t, artID.String(), resp.Msg.GetEntries()[0].GetArticleId())
	assert.Equal(t, []string{themeA.String(), themeB.String()}, resp.Msg.GetEntries()[0].GetThemeIds())
	assert.Equal(t, []uuid.UUID{artID}, repo.gotThemeArticleIDs)

	for name, req := range map[string]*sovereignv1.ListReadingThemeIdsForArticlesRequest{
		"bad user":    {UserId: "x"},
		"bad article": {UserId: userID.String(), ArticleIds: []string{"x"}},
	} {
		_, err := h.ListReadingThemeIdsForArticles(context.Background(), connect.NewRequest(req))
		require.Error(t, err, name)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), name)
	}
}

func TestListReadingConnections(t *testing.T) {
	userID, origin, target := uuid.New(), uuid.New(), uuid.New()
	proposed := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	judged := proposed.Add(time.Hour)
	repo := &mockRepo{
		readingConnections: []sovereign_db.ReadingConnection{{
			OriginArticleID: origin, TargetArticleID: target, ThresholdVersion: 2, Similarity: 0.91,
			Representation: "first_chunk", Rank: 1, Proposed: true, ProposedAt: &proposed,
			Judgment: "connected", JudgedAt: &judged,
		}},
		evaluatedOrigins: []uuid.UUID{origin},
	}
	h := NewSovereignHandler(repo)

	resp, err := h.ListReadingConnections(context.Background(), connect.NewRequest(&sovereignv1.ListReadingConnectionsRequest{
		UserId: userID.String(), OriginArticleIds: []string{origin.String()}, ThresholdVersion: 2,
	}))
	require.NoError(t, err)
	require.Len(t, resp.Msg.GetConnections(), 1)
	c := resp.Msg.GetConnections()[0]
	assert.Equal(t, origin.String(), c.GetOriginArticleId())
	assert.Equal(t, target.String(), c.GetTargetArticleId())
	assert.Equal(t, int32(2), c.GetThresholdVersion())
	assert.InDelta(t, 0.91, c.GetSimilarity(), 1e-9)
	assert.Equal(t, "connected", c.GetJudgment())
	assert.True(t, judged.Equal(c.GetJudgedAt().AsTime()))
	assert.Equal(t, []string{origin.String()}, resp.Msg.GetEvaluatedOriginArticleIds())
	assert.Equal(t, 2, repo.gotConnectionVersion)

	for name, req := range map[string]*sovereignv1.ListReadingConnectionsRequest{
		"bad user":           {UserId: "x", ThresholdVersion: 1},
		"bad origin":         {UserId: userID.String(), OriginArticleIds: []string{"x"}, ThresholdVersion: 1},
		"missing threshold":  {UserId: userID.String()},
		"negative threshold": {UserId: userID.String(), ThresholdVersion: -1},
	} {
		_, err := h.ListReadingConnections(context.Background(), connect.NewRequest(req))
		require.Error(t, err, name)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), name)
	}
}

func TestListReadingConnections_UnjudgedHasNoJudgedAt(t *testing.T) {
	proposed := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	repo := &mockRepo{readingConnections: []sovereign_db.ReadingConnection{{
		OriginArticleID: uuid.New(), TargetArticleID: uuid.New(), ThresholdVersion: 1, ProposedAt: &proposed,
	}}}
	h := NewSovereignHandler(repo)
	resp, err := h.ListReadingConnections(context.Background(), connect.NewRequest(&sovereignv1.ListReadingConnectionsRequest{
		UserId: uuid.NewString(), ThresholdVersion: 1,
	}))
	require.NoError(t, err)
	assert.Empty(t, resp.Msg.GetConnections()[0].GetJudgment())
	assert.Nil(t, resp.Msg.GetConnections()[0].GetJudgedAt())
}
