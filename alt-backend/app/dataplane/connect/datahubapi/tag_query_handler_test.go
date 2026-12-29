package datahubapi

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/timestamppb"

	"alt/dataplane/port/datahub_capability_port"
	"alt/dataplane/port/internal_tag_port"
	"alt/domain"
	datahubv1 "alt/gen/proto/services/datahub/v1"
	"alt/mocks"
)

// ── Tag catalog: ListUntaggedArticles RPC tests ──

func TestListUntaggedArticles_Success(t *testing.T) {
	now := time.Now()
	feedID := "feed-1"
	expected := []internal_tag_port.UntaggedArticle{
		{ID: "a1", Title: "Title 1", Content: "Content 1", UserID: "u1", FeedID: &feedID, CreatedAt: now},
		{ID: "a2", Title: "Title 2", Content: "Content 2", UserID: "u1", FeedID: &feedID, CreatedAt: now.Add(-time.Hour)},
	}
	fakeList := &stubListUntaggedForAI{articles: expected, nextAt: &now, nextID: "a2", total: 5}

	h := NewHandler(nil, nil, nil, nil, nil, &fakeSystemUser{}, &fakeRecentArticles{}, nil,
		WithListUntaggedForAIMaterial(fakeList),
		WithSourceUse(&fakeSourceUseUsecase{hosts: []string{"example.com"}}))

	req := connect.NewRequest(&datahubv1.ListUntaggedArticlesRequest{Limit: 200})
	resp, err := h.ListUntaggedArticles(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Msg.GetArticles()) != 2 {
		t.Fatalf("expected 2 articles, got %d", len(resp.Msg.GetArticles()))
	}
	if resp.Msg.GetArticles()[0].GetId() != "a1" {
		t.Errorf("expected first article ID a1, got %s", resp.Msg.GetArticles()[0].GetId())
	}
	if resp.Msg.GetArticles()[0].GetCreatedAt() == nil {
		t.Error("expected created_at to be set on article")
	}
	if resp.Msg.GetNextId() != "a2" {
		t.Errorf("expected next_id a2, got %s", resp.Msg.GetNextId())
	}
	if resp.Msg.GetNextCreatedAt() == nil {
		t.Fatal("expected next_created_at to be set")
	}
	if resp.Msg.GetTotalCount() != 5 {
		t.Errorf("expected total_count 5, got %d", resp.Msg.GetTotalCount())
	}
}

func TestListUntaggedArticles_WithCursor(t *testing.T) {
	fakeList := &stubListUntaggedForAI{}
	h := NewHandler(nil, nil, nil, nil, nil, &fakeSystemUser{}, &fakeRecentArticles{}, nil,
		WithListUntaggedForAIMaterial(fakeList),
		WithSourceUse(&fakeSourceUseUsecase{hosts: []string{"example.com"}}))

	cursorTime := time.Date(2026, 3, 17, 12, 0, 0, 0, time.UTC)

	req := connect.NewRequest(&datahubv1.ListUntaggedArticlesRequest{
		LastCreatedAt: timestamppb.New(cursorTime),
		LastId:        "prev-id",
		Limit:         100,
	})

	resp, err := h.ListUntaggedArticles(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Msg.GetArticles()) != 0 {
		t.Fatalf("expected 0 articles, got %d", len(resp.Msg.GetArticles()))
	}
	if fakeList.gotLastID != "prev-id" || fakeList.gotLimit != 100 {
		t.Fatalf("unexpected cursor/limit: %q %d", fakeList.gotLastID, fakeList.gotLimit)
	}
}

type stubListUntaggedForAI struct {
	articles  []internal_tag_port.UntaggedArticle
	nextAt    *time.Time
	nextID    string
	total     int32
	gotLastID string
	gotLimit  int
}

func (s *stubListUntaggedForAI) ListUntaggedArticlesForAIMaterial(_ context.Context, _ *time.Time, lastID string, limit int, _ []string) ([]internal_tag_port.UntaggedArticle, *time.Time, string, int32, error) {
	s.gotLastID = lastID
	s.gotLimit = limit
	return s.articles, s.nextAt, s.nextID, s.total, nil
}

func TestListUntaggedArticles_Unimplemented(t *testing.T) {
	h := NewHandler(nil, nil, nil, nil, nil, &fakeSystemUser{}, &fakeRecentArticles{}, nil)

	req := connect.NewRequest(&datahubv1.ListUntaggedArticlesRequest{Limit: 10})
	_, err := h.ListUntaggedArticles(context.Background(), req)
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Errorf("expected CodeUnimplemented, got %v", connect.CodeOf(err))
	}
}

// ── BatchGetTagsByArticleIDs ──

func TestBatchGetTagsByArticleIDs_Success(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockPort := mocks.NewMockBatchGetTagsByArticleIDsPort(ctrl)

	h := NewHandler(nil, nil, nil, nil, nil, &fakeSystemUser{}, &fakeRecentArticles{}, nil,
		WithBatchGetTagsPort(mockPort))

	updatedAt := time.Date(2026, 3, 26, 0, 0, 0, 0, time.UTC)
	mockPort.EXPECT().
		BatchGetTagsByArticleIDs(gomock.Any(), []string{"a1", "a2"}).
		Return([]internal_tag_port.ArticleTagsByID{
			{
				ArticleID: "a1",
				Tags: []internal_tag_port.ArticleTagEntry{
					{TagName: "go", Confidence: 0.9, UpdatedAt: updatedAt},
					{TagName: "rust", Confidence: 0.7, UpdatedAt: updatedAt},
				},
			},
			{
				ArticleID: "a2",
				Tags: []internal_tag_port.ArticleTagEntry{
					{TagName: "python", Confidence: 0.6, UpdatedAt: updatedAt},
				},
			},
		}, nil)

	req := connect.NewRequest(&datahubv1.BatchGetTagsByArticleIDsRequest{
		ArticleIds: []string{"a1", "a2"},
	})
	resp, err := h.BatchGetTagsByArticleIDs(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := len(resp.Msg.GetItems()); got != 2 {
		t.Fatalf("expected 2 items, got %d", got)
	}
	if resp.Msg.GetItems()[0].GetArticleId() != "a1" {
		t.Errorf("expected first article_id=a1, got %s", resp.Msg.GetItems()[0].GetArticleId())
	}
	if got := len(resp.Msg.GetItems()[0].GetTags()); got != 2 {
		t.Errorf("expected 2 tags on a1, got %d", got)
	}
	if resp.Msg.GetItems()[0].GetTags()[0].GetTagName() != "go" || resp.Msg.GetItems()[0].GetTags()[0].GetConfidence() < 0.89 {
		t.Errorf("unexpected first tag on a1: %+v", resp.Msg.GetItems()[0].GetTags()[0])
	}
	if resp.Msg.GetItems()[0].GetTags()[0].GetUpdatedAt() == nil || !resp.Msg.GetItems()[0].GetTags()[0].GetUpdatedAt().AsTime().Equal(updatedAt) {
		t.Errorf("expected updated_at passthrough, got %+v", resp.Msg.GetItems()[0].GetTags()[0].GetUpdatedAt())
	}
}

func TestBatchGetTagsByArticleIDs_EmptyRequestReturnsEmpty(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockPort := mocks.NewMockBatchGetTagsByArticleIDsPort(ctrl)

	h := NewHandler(nil, nil, nil, nil, nil, &fakeSystemUser{}, &fakeRecentArticles{}, nil,
		WithBatchGetTagsPort(mockPort))

	// Port should not be called for empty input.
	req := connect.NewRequest(&datahubv1.BatchGetTagsByArticleIDsRequest{ArticleIds: nil})
	resp, err := h.BatchGetTagsByArticleIDs(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Msg.GetItems()) != 0 {
		t.Errorf("expected empty items, got %d", len(resp.Msg.GetItems()))
	}
}

func TestBatchGetTagsByArticleIDs_RejectsOverCap(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockPort := mocks.NewMockBatchGetTagsByArticleIDsPort(ctrl)
	h := NewHandler(nil, nil, nil, nil, nil, &fakeSystemUser{}, &fakeRecentArticles{}, nil,
		WithBatchGetTagsPort(mockPort))

	ids := make([]string, maxBatchGetTagsArticleIDs+1)
	for i := range ids {
		ids[i] = "id"
	}
	req := connect.NewRequest(&datahubv1.BatchGetTagsByArticleIDsRequest{ArticleIds: ids})
	_, err := h.BatchGetTagsByArticleIDs(context.Background(), req)
	if err == nil {
		t.Fatal("expected error")
	}
	if code := connect.CodeOf(err); code != connect.CodeInvalidArgument {
		t.Errorf("expected CodeInvalidArgument, got %v", code)
	}
}

func TestBatchGetTagsByArticleIDs_PortErrorMapsToInternal(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockPort := mocks.NewMockBatchGetTagsByArticleIDsPort(ctrl)
	h := NewHandler(nil, nil, nil, nil, nil, &fakeSystemUser{}, &fakeRecentArticles{}, nil,
		WithBatchGetTagsPort(mockPort))

	mockPort.EXPECT().
		BatchGetTagsByArticleIDs(gomock.Any(), []string{"a1"}).
		Return(nil, errors.New("boom"))

	req := connect.NewRequest(&datahubv1.BatchGetTagsByArticleIDsRequest{ArticleIds: []string{"a1"}})
	_, err := h.BatchGetTagsByArticleIDs(context.Background(), req)
	if err == nil {
		t.Fatal("expected error")
	}
	if code := connect.CodeOf(err); code != connect.CodeInternal {
		t.Errorf("expected CodeInternal, got %v", code)
	}
}

func TestBatchGetTagsByArticleIDs_Unimplemented(t *testing.T) {
	h := NewHandler(nil, nil, nil, nil, nil, &fakeSystemUser{}, &fakeRecentArticles{}, nil)
	req := connect.NewRequest(&datahubv1.BatchGetTagsByArticleIDsRequest{ArticleIds: []string{"a1"}})
	_, err := h.BatchGetTagsByArticleIDs(context.Background(), req)
	if err == nil {
		t.Fatal("expected error")
	}
	if code := connect.CodeOf(err); code != connect.CodeUnimplemented {
		t.Errorf("expected CodeUnimplemented, got %v", code)
	}
}

// ---------------------------------------------------------------------------
// Fakes for Tag Trail & Article Ref capabilities
// ---------------------------------------------------------------------------

type fakeTagTrailPort struct {
	articles []*domain.TagTrailArticle
	err      error

	sawTagID   string
	sawTagName string
	sawUserID  *uuid.UUID
	sawCursor  *time.Time
	sawLimit   int
}

func (f *fakeTagTrailPort) ArticlesByTagID(_ context.Context, tagID string, userID *uuid.UUID, cursor *time.Time, limit int) ([]*domain.TagTrailArticle, error) {
	f.sawTagID = tagID
	f.sawUserID = userID
	f.sawCursor = cursor
	f.sawLimit = limit
	return f.articles, f.err
}

func (f *fakeTagTrailPort) ArticlesByTagName(_ context.Context, tagName string, userID *uuid.UUID, cursor *time.Time, limit int) ([]*domain.TagTrailArticle, error) {
	f.sawTagName = tagName
	f.sawUserID = userID
	f.sawCursor = cursor
	f.sawLimit = limit
	return f.articles, f.err
}

type fakeArticleRefPort struct {
	ref *domain.ArticleRef
	err error

	sawArticleID string
}

func (f *fakeArticleRefPort) ArticleRef(_ context.Context, articleID string) (*domain.ArticleRef, error) {
	f.sawArticleID = articleID
	return f.ref, f.err
}

func tagTrailHandler(t *testing.T, trail *fakeTagTrailPort, ref *fakeArticleRefPort) *Handler {
	t.Helper()
	if trail == nil {
		trail = &fakeTagTrailPort{}
	}
	if ref == nil {
		ref = &fakeArticleRefPort{}
	}
	return NewHandler(nil, nil, nil, nil, nil, &fakeSystemUser{}, &fakeRecentArticles{}, slog.Default(),
		WithTagTrailCapabilities(trail, ref))
}

const (
	testTrailTagID   = "44444444-dddd-4ddd-8ddd-dddddddddddd"
	testTrailFeedID  = "55555555-eeee-4eee-8eee-eeeeeeeeeeee"
	testTrailArticle = "66666666-ffff-4fff-8fff-ffffffffffff"
	testTrailUserID  = "11111111-1111-4111-8111-111111111111"
)

// ---------------------------------------------------------------------------
// Wiring
// ---------------------------------------------------------------------------

// TestWithTagTrailCapabilitiesRefusesNil is the rule-8 test for this capability.
//
// Both ports here are the *only* route their caller has left. A nil tag-trail
// port makes every tag look like it has no articles, which the Tag Trail
// renders as an empty but successful page; a nil article-ref port makes the
// recall rail silently drop the items whose projection has not caught up —
// exactly the case the fallback exists to cover. Neither failure raises an
// error anywhere, which is why construction refuses instead.
func TestWithTagTrailCapabilitiesRefusesNil(t *testing.T) {
	tests := []struct {
		name  string
		trail datahub_capability_port.TagTrailPort
		ref   datahub_capability_port.ArticleRefPort
	}{
		{name: "nil tag trail port", ref: &fakeArticleRefPort{}},
		{name: "nil article ref port", trail: &fakeTagTrailPort{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Panics(t, func() {
				WithTagTrailCapabilities(tt.trail, tt.ref)
			})
		})
	}
}

// ---------------------------------------------------------------------------
// §2.J Tag Trail paging
// ---------------------------------------------------------------------------

func TestListArticlesByTagID(t *testing.T) {
	published := time.Date(2026, 7, 30, 8, 0, 0, 0, time.UTC)
	cursor := time.Date(2026, 7, 31, 12, 0, 0, 0, time.UTC)

	trail := &fakeTagTrailPort{articles: []*domain.TagTrailArticle{{
		ID:          testTrailArticle,
		Title:       "Tagged article",
		Link:        "https://example.com/tagged",
		PublishedAt: published,
		FeedID:      testTrailFeedID,
		FeedTitle:   "Example Feed",
	}}}
	h := tagTrailHandler(t, trail, nil)

	resp, err := h.ListArticlesByTagID(context.Background(), connect.NewRequest(&datahubv1.ListArticlesByTagIDRequest{
		TagId:  testTrailTagID,
		Cursor: timestamppb.New(cursor),
		Limit:  25,
		UserId: testTrailUserID,
	}))
	require.NoError(t, err)

	assert.Equal(t, testTrailTagID, trail.sawTagID)
	require.NotNil(t, trail.sawUserID)
	assert.Equal(t, uuid.MustParse(testTrailUserID), *trail.sawUserID)
	require.NotNil(t, trail.sawCursor)
	assert.Equal(t, cursor, trail.sawCursor.UTC())
	assert.Equal(t, 25, trail.sawLimit)

	require.Len(t, resp.Msg.GetArticles(), 1)
	got := resp.Msg.GetArticles()[0]
	assert.Equal(t, testTrailArticle, got.GetId())
	assert.Equal(t, "Tagged article", got.GetTitle())
	assert.Equal(t, "https://example.com/tagged", got.GetUrl())
	assert.Equal(t, published, got.GetPublishedAt().AsTime())
	assert.Equal(t, testTrailFeedID, got.GetFeedId())
	assert.Equal(t, "Example Feed", got.GetFeedTitle())
}

// TestListArticlesByTagIDFirstPage pins that an unset cursor reaches the port
// as nil rather than as the zero time. The two produce different SQL — no
// WHERE clause versus `created_at < '0001-01-01'` — and the second returns
// nothing at all.
func TestListArticlesByTagIDFirstPage(t *testing.T) {
	trail := &fakeTagTrailPort{}
	h := tagTrailHandler(t, trail, nil)

	_, err := h.ListArticlesByTagID(context.Background(), connect.NewRequest(&datahubv1.ListArticlesByTagIDRequest{
		TagId:  testTrailTagID,
		UserId: testTrailUserID,
	}))
	require.NoError(t, err)
	assert.Nil(t, trail.sawCursor)
	assert.Equal(t, defaultTagLimit, trail.sawLimit)
}

func TestListArticlesByTagIDRejectsEmptyTagID(t *testing.T) {
	h := tagTrailHandler(t, nil, nil)

	_, err := h.ListArticlesByTagID(context.Background(), connect.NewRequest(&datahubv1.ListArticlesByTagIDRequest{
		UserId: testTrailUserID,
	}))
	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestListArticlesByTagIDRejectsInvalidUserID(t *testing.T) {
	for _, userID := range []string{"", "not-a-uuid", uuid.Nil.String()} {
		trail := &fakeTagTrailPort{}
		h := tagTrailHandler(t, trail, nil)

		_, err := h.ListArticlesByTagID(context.Background(), connect.NewRequest(&datahubv1.ListArticlesByTagIDRequest{
			TagId:  testTrailTagID,
			UserId: userID,
		}))
		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.Empty(t, trail.sawTagID)
	}
}

func TestListArticlesByTagIDClampsLimit(t *testing.T) {
	trail := &fakeTagTrailPort{}
	h := tagTrailHandler(t, trail, nil)

	_, err := h.ListArticlesByTagID(context.Background(), connect.NewRequest(&datahubv1.ListArticlesByTagIDRequest{
		TagId:  testTrailTagID,
		Limit:  maxTagLimit + 1,
		UserId: testTrailUserID,
	}))
	require.NoError(t, err)
	assert.Equal(t, maxTagLimit, trail.sawLimit)
}

func TestListArticlesByTagIDPortFailure(t *testing.T) {
	h := tagTrailHandler(t, &fakeTagTrailPort{err: errors.New("boom")}, nil)

	_, err := h.ListArticlesByTagID(context.Background(), connect.NewRequest(&datahubv1.ListArticlesByTagIDRequest{
		TagId:  testTrailTagID,
		UserId: testTrailUserID,
	}))
	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestListArticlesByTagName(t *testing.T) {
	cursor := time.Date(2026, 7, 31, 12, 0, 0, 0, time.UTC)
	trail := &fakeTagTrailPort{articles: []*domain.TagTrailArticle{{
		ID:          testTrailArticle,
		Title:       "Cross-feed article",
		Link:        "https://example.com/cross",
		PublishedAt: cursor.Add(-time.Hour),
	}}}
	h := tagTrailHandler(t, trail, nil)

	resp, err := h.ListArticlesByTagName(context.Background(), connect.NewRequest(&datahubv1.ListArticlesByTagNameRequest{
		TagName: "golang",
		Cursor:  timestamppb.New(cursor),
		Limit:   10,
		UserId:  testTrailUserID,
	}))
	require.NoError(t, err)

	assert.Equal(t, "golang", trail.sawTagName)
	require.NotNil(t, trail.sawUserID)
	assert.Equal(t, uuid.MustParse(testTrailUserID), *trail.sawUserID)
	require.NotNil(t, trail.sawCursor)
	assert.Equal(t, cursor, trail.sawCursor.UTC())
	assert.Equal(t, 10, trail.sawLimit)
	require.Len(t, resp.Msg.GetArticles(), 1)
	// A feedless row keeps its empty strings rather than becoming a nil entry:
	// the cross-feed query does not always resolve a feed title.
	assert.Empty(t, resp.Msg.GetArticles()[0].GetFeedId())
}

func TestListArticlesByTagNameRejectsEmptyName(t *testing.T) {
	h := tagTrailHandler(t, nil, nil)

	_, err := h.ListArticlesByTagName(context.Background(), connect.NewRequest(&datahubv1.ListArticlesByTagNameRequest{
		UserId: testTrailUserID,
	}))
	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestListArticlesByTagNameRejectsInvalidUserID(t *testing.T) {
	for _, userID := range []string{"", "not-a-uuid", uuid.Nil.String()} {
		trail := &fakeTagTrailPort{}
		h := tagTrailHandler(t, trail, nil)

		_, err := h.ListArticlesByTagName(context.Background(), connect.NewRequest(&datahubv1.ListArticlesByTagNameRequest{
			TagName: "golang",
			UserId:  userID,
		}))
		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.Empty(t, trail.sawTagName)
	}
}

// ---------------------------------------------------------------------------
// §2.C Article reference for the recall rail
// ---------------------------------------------------------------------------

func TestGetArticleTitleAndLink(t *testing.T) {
	published := time.Date(2026, 6, 1, 7, 30, 0, 0, time.UTC)
	ref := &fakeArticleRefPort{ref: &domain.ArticleRef{
		Title:       "Recalled",
		Link:        "https://example.com/recalled",
		PublishedAt: &published,
	}}
	h := tagTrailHandler(t, nil, ref)

	resp, err := h.GetArticleTitleAndLink(context.Background(), connect.NewRequest(&datahubv1.GetArticleTitleAndLinkRequest{
		ArticleId: testTrailArticle,
	}))
	require.NoError(t, err)

	assert.Equal(t, testTrailArticle, ref.sawArticleID)
	assert.True(t, resp.Msg.GetFound())
	assert.Equal(t, "Recalled", resp.Msg.GetTitle())
	assert.Equal(t, "https://example.com/recalled", resp.Msg.GetUrl())
	require.NotNil(t, resp.Msg.GetPublishedAt())
	assert.Equal(t, published, resp.Msg.GetPublishedAt().AsTime())
}

// TestGetArticleTitleAndLinkNotFound pins the whole reason `found` is a field.
//
// A missing article is not an error — the recall rail asks about candidates
// whose projection may legitimately have been pruned — and over the wire an
// unset title and an empty title are the same bytes. Without this flag the
// caller cannot tell the two apart, and NotFound as a Connect code would make
// a routine cache miss look like a fault.
func TestGetArticleTitleAndLinkNotFound(t *testing.T) {
	h := tagTrailHandler(t, nil, &fakeArticleRefPort{ref: nil})

	resp, err := h.GetArticleTitleAndLink(context.Background(), connect.NewRequest(&datahubv1.GetArticleTitleAndLinkRequest{
		ArticleId: testTrailArticle,
	}))
	require.NoError(t, err)
	assert.False(t, resp.Msg.GetFound())
	assert.Empty(t, resp.Msg.GetTitle())
	assert.Nil(t, resp.Msg.GetPublishedAt())
}

// TestGetArticleTitleAndLinkNullPublishedAt pins that an article with no date
// stays dateless rather than becoming the zero time, which would sort it to
// the bottom of every rail forever.
func TestGetArticleTitleAndLinkNullPublishedAt(t *testing.T) {
	h := tagTrailHandler(t, nil, &fakeArticleRefPort{ref: &domain.ArticleRef{
		Title: "Undated",
		Link:  "https://example.com/undated",
	}})

	resp, err := h.GetArticleTitleAndLink(context.Background(), connect.NewRequest(&datahubv1.GetArticleTitleAndLinkRequest{
		ArticleId: testTrailArticle,
	}))
	require.NoError(t, err)
	assert.True(t, resp.Msg.GetFound())
	assert.Nil(t, resp.Msg.GetPublishedAt())
}

func TestGetArticleTitleAndLinkRejectsEmptyID(t *testing.T) {
	h := tagTrailHandler(t, nil, nil)

	_, err := h.GetArticleTitleAndLink(context.Background(), connect.NewRequest(&datahubv1.GetArticleTitleAndLinkRequest{}))
	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestGetArticleTitleAndLinkPortFailure(t *testing.T) {
	h := tagTrailHandler(t, nil, &fakeArticleRefPort{err: errors.New("boom")})

	_, err := h.GetArticleTitleAndLink(context.Background(), connect.NewRequest(&datahubv1.GetArticleTitleAndLinkRequest{
		ArticleId: testTrailArticle,
	}))
	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

type fakeFetchTagCloudPort struct {
	items       []*domain.TagCloudItem
	err         error
	sawLimit    int
	instanceHit int
}

func (f *fakeFetchTagCloudPort) ExecuteCountsOnly(_ context.Context, limit int) ([]*domain.TagCloudItem, error) {
	f.instanceHit++
	f.sawLimit = limit
	return f.items, f.err
}

func tagCloudHandler(instance *fakeFetchTagCloudPort, tagRead *fakeTagReadPort) *Handler {
	return NewHandler(nil, nil, nil, nil, nil, &fakeSystemUser{}, &fakeRecentArticles{}, slog.Default(),
		WithRAGToolPorts(instance, nil),
		WithReadStateAndTagCapabilities(&fakeReadStatePort{}, tagRead))
}

func TestFetchTagCloud_WithUserIDIsScopedToThatUser(t *testing.T) {
	instance := &fakeFetchTagCloudPort{}
	tagRead := &fakeTagReadPort{cloud: []*domain.TagCloudItem{{TagName: "golang", ArticleCount: 2}}}
	h := tagCloudHandler(instance, tagRead)
	userID := testTrailUserID

	resp, err := h.FetchTagCloud(context.Background(), connect.NewRequest(&datahubv1.FetchTagCloudRequest{
		Limit:  50,
		UserId: &userID,
	}))
	require.NoError(t, err)
	assert.Equal(t, uuid.MustParse(testTrailUserID), tagRead.gotUserID)
	assert.Equal(t, 50, tagRead.gotLimit)
	assert.Zero(t, instance.instanceHit, "a scoped request must never fall through to the instance-wide query")
	require.Len(t, resp.Msg.GetTags(), 1)
	assert.Equal(t, "golang", resp.Msg.GetTags()[0].GetTagName())
}

func TestFetchTagCloud_PresentButInvalidUserIDIsRejected(t *testing.T) {
	for _, bad := range []string{"", "not-a-uuid", uuid.Nil.String()} {
		instance := &fakeFetchTagCloudPort{}
		tagRead := &fakeTagReadPort{}
		h := tagCloudHandler(instance, tagRead)
		userID := bad

		_, err := h.FetchTagCloud(context.Background(), connect.NewRequest(&datahubv1.FetchTagCloudRequest{
			Limit:  50,
			UserId: &userID,
		}))
		require.Error(t, err, "user_id %q", bad)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.Zero(t, tagRead.calls+instance.instanceHit, "an invalid scope must not widen to the instance-wide query")
	}
}

func TestFetchTagCloud_UsesExecuteCountsOnly(t *testing.T) {
	fake := &fakeFetchTagCloudPort{
		items: []*domain.TagCloudItem{
			{TagName: "golang", ArticleCount: 42},
			{TagName: "rust", ArticleCount: 21},
		},
	}
	h := NewHandler(nil, nil, nil, nil, nil, &fakeSystemUser{}, &fakeRecentArticles{}, slog.Default(),
		WithRAGToolPorts(fake, nil))

	resp, err := h.FetchTagCloud(context.Background(), connect.NewRequest(&datahubv1.FetchTagCloudRequest{
		Limit: 150,
	}))
	require.NoError(t, err)
	assert.Equal(t, 150, fake.sawLimit)
	require.Len(t, resp.Msg.GetTags(), 2)
	assert.Equal(t, "golang", resp.Msg.GetTags()[0].GetTagName())
	assert.Equal(t, int32(42), resp.Msg.GetTags()[0].GetArticleCount())
}

type fakeFetchArticlesByTagPort struct {
	articles   []*domain.TagTrailArticle
	err        error
	sawTagName string
	sawLimit   int
	sawUser    *uuid.UUID
	sawHosts   []string
}

func (f *fakeFetchArticlesByTagPort) FetchArticlesByTagNameForAIMaterial(_ context.Context, tagName string, userID *uuid.UUID, _ *time.Time, limit int, hosts []string) ([]*domain.TagTrailArticle, error) {
	f.sawTagName = tagName
	f.sawLimit = limit
	f.sawUser = userID
	f.sawHosts = hosts
	return f.articles, f.err
}

func TestFetchArticlesByTag_ScopesByUserAndRejectsInvalidUserID(t *testing.T) {
	published := time.Date(2026, 7, 30, 8, 0, 0, 0, time.UTC)
	fake := &fakeFetchArticlesByTagPort{
		articles: []*domain.TagTrailArticle{{
			ID:          testTrailArticle,
			Title:       "RAG tagged article",
			Link:        "https://example.com/rag-tagged",
			PublishedAt: published,
		}},
	}
	h := NewHandler(nil, nil, nil, nil, nil, &fakeSystemUser{}, &fakeRecentArticles{}, slog.Default(),
		WithFetchArticlesByTagForAIMaterialPort(fake),
		WithSourceUse(&fakeSourceUseUsecase{hosts: []string{"example.com"}}))

	resp, err := h.FetchArticlesByTag(context.Background(), connect.NewRequest(&datahubv1.FetchArticlesByTagRequest{
		TagName: "ai",
		Limit:   10,
		UserId:  testTrailUserID,
	}))
	require.NoError(t, err)
	assert.Equal(t, "ai", fake.sawTagName)
	assert.Equal(t, 10, fake.sawLimit)
	require.NotNil(t, fake.sawUser, "FetchArticlesByTag must pass user_id to the port")
	assert.Equal(t, uuid.MustParse(testTrailUserID), *fake.sawUser)
	assert.Equal(t, []string{"example.com"}, fake.sawHosts)
	require.Len(t, resp.Msg.GetArticles(), 1)
	assert.Equal(t, testTrailArticle, resp.Msg.GetArticles()[0].GetId())

	for _, badUserID := range []string{"", "not-a-uuid", uuid.Nil.String()} {
		port := &fakeFetchArticlesByTagPort{}
		handler := NewHandler(nil, nil, nil, nil, nil, &fakeSystemUser{}, &fakeRecentArticles{}, slog.Default(),
			WithFetchArticlesByTagForAIMaterialPort(port),
			WithSourceUse(&fakeSourceUseUsecase{hosts: []string{"example.com"}}))
		_, err := handler.FetchArticlesByTag(context.Background(), connect.NewRequest(&datahubv1.FetchArticlesByTagRequest{
			TagName: "ai",
			Limit:   10,
			UserId:  badUserID,
		}))
		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.Empty(t, port.sawTagName)
	}
}
