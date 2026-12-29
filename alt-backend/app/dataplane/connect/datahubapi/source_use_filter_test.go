package datahubapi

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"alt/dataplane/port/internal_article_port"
	"alt/dataplane/port/internal_tag_port"
	"alt/dataplane/usecase/feeds_in_window_usecase"
	"alt/dataplane/usecase/recap_articles_usecase"
	"alt/domain"
	datahubv1 "alt/gen/proto/services/datahub/v1"
	"alt/middleware"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setPeer[T any](req *connect.Request[T], peer string) *connect.Request[T] {
	if peer != "" {
		req.Header().Set(middleware.PeerIdentityHeader, peer)
	}
	return req
}

type fakeGetArticleContentPort struct {
	content *internal_article_port.ArticleContent
	err     error
}

func (f *fakeGetArticleContentPort) GetArticleContent(context.Context, string) (*internal_article_port.ArticleContent, error) {
	return f.content, f.err
}

type fakeListUnsummarizedForAI struct {
	gotHosts []string
	called   bool
}

func (f *fakeListUnsummarizedForAI) ListUnsummarizedArticlesForAIMaterial(_ context.Context, _ *time.Time, _ string, _ int, hosts []string) ([]*internal_article_port.UnsummarizedArticle, *time.Time, string, error) {
	f.called = true
	f.gotHosts = hosts
	return nil, nil, "", nil
}

type fakeHasUnsummarizedForAI struct {
	gotHosts []string
	called   bool
}

func (f *fakeHasUnsummarizedForAI) HasUnsummarizedArticlesForAIMaterial(_ context.Context, hosts []string) (bool, error) {
	f.called = true
	f.gotHosts = hosts
	return false, nil
}

type fakeFindSummariesForAI struct {
	gotHosts []string
	called   bool
}

func (f *fakeFindSummariesForAI) FindArticlesWithSummariesForAIMaterial(_ context.Context, _ *time.Time, _ string, _ int, hosts []string) ([]*internal_article_port.ArticleWithSummaryResult, *time.Time, string, error) {
	f.called = true
	f.gotHosts = hosts
	return nil, nil, "", nil
}

type fakeListUntaggedForAI struct {
	gotHosts []string
	called   bool
}

func (f *fakeListUntaggedForAI) ListUntaggedArticlesForAIMaterial(_ context.Context, _ *time.Time, _ string, _ int, hosts []string) ([]internal_tag_port.UntaggedArticle, *time.Time, string, int32, error) {
	f.called = true
	f.gotHosts = hosts
	return nil, nil, "", 0, nil
}

type fakeRecapForAI struct {
	gotHosts []string
	called   bool
}

func (f *fakeRecapForAI) ExecuteForAIMaterial(_ context.Context, input recap_articles_usecase.Input, hosts []string) (*domain.RecapArticlesPage, error) {
	f.called = true
	f.gotHosts = hosts
	return &domain.RecapArticlesPage{Page: input.Page, PageSize: input.PageSize}, nil
}

type fakeFeedsInWindowForAI struct {
	gotHosts []string
	called   bool
}

func (f *fakeFeedsInWindowForAI) ExecuteForAIMaterial(_ context.Context, input feeds_in_window_usecase.Input, hosts []string) (*domain.FeedsInWindowPage, error) {
	f.called = true
	f.gotHosts = hosts
	return &domain.FeedsInWindowPage{Page: input.Page, PageSize: input.PageSize}, nil
}

type fakeRecentForAI struct {
	gotHosts []string
	gotLimit int
	called   bool
}

func (f *fakeRecentForAI) FetchRecentArticlesForAIMaterial(_ context.Context, _ time.Time, limit int, hosts []string) ([]*domain.Article, error) {
	f.called = true
	f.gotLimit = limit
	f.gotHosts = hosts
	return nil, nil
}

type fakeFetchByTagForAI struct {
	gotHosts []string
	gotUser  *uuid.UUID
	called   bool
}

func (f *fakeFetchByTagForAI) FetchArticlesByTagNameForAIMaterial(_ context.Context, _ string, userID *uuid.UUID, _ *time.Time, _ int, hosts []string) ([]*domain.TagTrailArticle, error) {
	f.called = true
	f.gotUser = userID
	f.gotHosts = hosts
	return nil, nil
}

func newFilterTestHandler(opts ...HandlerOption) *Handler {
	return NewHandler(nil, nil, nil, nil, nil, &fakeSystemUser{}, &fakeRecentArticles{}, slog.New(slog.DiscardHandler), opts...)
}

func TestExtractArticleHost(t *testing.T) {
	cases := []struct {
		url  string
		want string
	}{
		{"https://allowed.example.com/path", "allowed.example.com"},
		{"http://user:pass@ALLOWED.EXAMPLE.COM:8080/p?a=1#frag", "allowed.example.com"},
		{"HTTP://Example.COM", "example.com"},
		{"", ""},
		{"not-a-url", ""},
		{"/relative/path", ""},
		{"https://:8080/no-host", ""},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, extractArticleHost(tc.url), "url=%q", tc.url)
	}
}

func TestListProcedures_PassHostsAndFailClosedOnError(t *testing.T) {
	hosts := []string{"allowed.example.com"}
	hostErr := errors.New("db down")
	userID := "11111111-1111-4111-8111-111111111111"

	t.Run("ListUnsummarizedArticles", func(t *testing.T) {
		p := &fakeListUnsummarizedForAI{}
		h := newFilterTestHandler(WithSummarizationForAIMaterialPorts(p, nil), WithSourceUse(&fakeSourceUseUsecase{hosts: hosts}))
		_, err := h.ListUnsummarizedArticles(t.Context(), connect.NewRequest(&datahubv1.ListUnsummarizedArticlesRequest{Limit: 10}))
		require.NoError(t, err)
		assert.True(t, p.called)
		assert.Equal(t, hosts, p.gotHosts)

		p2 := &fakeListUnsummarizedForAI{}
		h2 := newFilterTestHandler(WithSummarizationForAIMaterialPorts(p2, nil), WithSourceUse(&fakeSourceUseUsecase{err: hostErr}))
		_, err = h2.ListUnsummarizedArticles(t.Context(), connect.NewRequest(&datahubv1.ListUnsummarizedArticlesRequest{Limit: 10}))
		assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		assert.False(t, p2.called)
	})

	t.Run("HasUnsummarizedArticles", func(t *testing.T) {
		p := &fakeHasUnsummarizedForAI{}
		h := newFilterTestHandler(WithSummarizationForAIMaterialPorts(nil, p), WithSourceUse(&fakeSourceUseUsecase{hosts: []string{}}))
		_, err := h.HasUnsummarizedArticles(t.Context(), connect.NewRequest(&datahubv1.HasUnsummarizedArticlesRequest{}))
		require.NoError(t, err)
		assert.True(t, p.called)
		assert.Empty(t, p.gotHosts)

		p2 := &fakeHasUnsummarizedForAI{}
		h2 := newFilterTestHandler(WithSummarizationForAIMaterialPorts(nil, p2), WithSourceUse(&fakeSourceUseUsecase{err: hostErr}))
		_, err = h2.HasUnsummarizedArticles(t.Context(), connect.NewRequest(&datahubv1.HasUnsummarizedArticlesRequest{}))
		assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		assert.False(t, p2.called)
	})

	t.Run("ListUntaggedArticles", func(t *testing.T) {
		p := &fakeListUntaggedForAI{}
		h := newFilterTestHandler(WithListUntaggedForAIMaterial(p), WithSourceUse(&fakeSourceUseUsecase{hosts: hosts}))
		_, err := h.ListUntaggedArticles(t.Context(), connect.NewRequest(&datahubv1.ListUntaggedArticlesRequest{Limit: 10}))
		require.NoError(t, err)
		assert.Equal(t, hosts, p.gotHosts)

		p2 := &fakeListUntaggedForAI{}
		h2 := newFilterTestHandler(WithListUntaggedForAIMaterial(p2), WithSourceUse(&fakeSourceUseUsecase{err: hostErr}))
		_, err = h2.ListUntaggedArticles(t.Context(), connect.NewRequest(&datahubv1.ListUntaggedArticlesRequest{Limit: 10}))
		assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		assert.False(t, p2.called)
	})

	t.Run("FindArticlesWithSummaries", func(t *testing.T) {
		p := &fakeFindSummariesForAI{}
		h := newFilterTestHandler(WithFindArticlesWithSummariesForAIMaterial(p), WithSourceUse(&fakeSourceUseUsecase{hosts: hosts}))
		_, err := h.FindArticlesWithSummaries(t.Context(), connect.NewRequest(&datahubv1.FindArticlesWithSummariesRequest{Limit: 10}))
		require.NoError(t, err)
		assert.Equal(t, hosts, p.gotHosts)

		p2 := &fakeFindSummariesForAI{}
		h2 := newFilterTestHandler(WithFindArticlesWithSummariesForAIMaterial(p2), WithSourceUse(&fakeSourceUseUsecase{err: hostErr}))
		_, err = h2.FindArticlesWithSummaries(t.Context(), connect.NewRequest(&datahubv1.FindArticlesWithSummariesRequest{Limit: 10}))
		assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		assert.False(t, p2.called)
	})

	t.Run("ListRecapArticles", func(t *testing.T) {
		p := &fakeRecapForAI{}
		h := newFilterTestHandler(WithRecapArticlesForAIMaterialUsecase(p), WithSourceUse(&fakeSourceUseUsecase{hosts: hosts}))
		_, err := h.ListRecapArticles(t.Context(), connect.NewRequest(&datahubv1.ListRecapArticlesRequest{
			From: "2026-06-01T00:00:00Z", To: "2026-06-02T00:00:00Z",
		}))
		require.NoError(t, err)
		assert.Equal(t, hosts, p.gotHosts)

		p2 := &fakeRecapForAI{}
		h2 := newFilterTestHandler(WithRecapArticlesForAIMaterialUsecase(p2), WithSourceUse(&fakeSourceUseUsecase{err: hostErr}))
		_, err = h2.ListRecapArticles(t.Context(), connect.NewRequest(&datahubv1.ListRecapArticlesRequest{
			From: "2026-06-01T00:00:00Z", To: "2026-06-02T00:00:00Z",
		}))
		assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		assert.False(t, p2.called)
	})

	t.Run("ListFeedsInWindow", func(t *testing.T) {
		p := &fakeFeedsInWindowForAI{}
		h := newFilterTestHandler(WithFeedsInWindowForAIMaterialUsecase(p), WithSourceUse(&fakeSourceUseUsecase{hosts: hosts}))
		_, err := h.ListFeedsInWindow(t.Context(), connect.NewRequest(&datahubv1.ListFeedsInWindowRequest{
			From: "2026-06-01T00:00:00Z", To: "2026-06-02T00:00:00Z",
		}))
		require.NoError(t, err)
		assert.Equal(t, hosts, p.gotHosts)

		p2 := &fakeFeedsInWindowForAI{}
		h2 := newFilterTestHandler(WithFeedsInWindowForAIMaterialUsecase(p2), WithSourceUse(&fakeSourceUseUsecase{err: hostErr}))
		_, err = h2.ListFeedsInWindow(t.Context(), connect.NewRequest(&datahubv1.ListFeedsInWindowRequest{
			From: "2026-06-01T00:00:00Z", To: "2026-06-02T00:00:00Z",
		}))
		assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		assert.False(t, p2.called)
	})

	t.Run("ListRecentArticles", func(t *testing.T) {
		p := &fakeRecentForAI{}
		h := newFilterTestHandler(WithRecentArticlesForAIMaterialPort(p), WithSourceUse(&fakeSourceUseUsecase{hosts: hosts}))
		_, err := h.ListRecentArticles(t.Context(), connect.NewRequest(&datahubv1.ListRecentArticlesRequest{}))
		require.NoError(t, err)
		assert.Equal(t, hosts, p.gotHosts)
		assert.Equal(t, defaultRecentLimit, p.gotLimit)

		p2 := &fakeRecentForAI{}
		h2 := newFilterTestHandler(WithRecentArticlesForAIMaterialPort(p2), WithSourceUse(&fakeSourceUseUsecase{err: hostErr}))
		_, err = h2.ListRecentArticles(t.Context(), connect.NewRequest(&datahubv1.ListRecentArticlesRequest{}))
		assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		assert.False(t, p2.called)
	})

	t.Run("FetchArticlesByTag", func(t *testing.T) {
		p := &fakeFetchByTagForAI{}
		h := newFilterTestHandler(WithFetchArticlesByTagForAIMaterialPort(p), WithSourceUse(&fakeSourceUseUsecase{hosts: hosts}))
		_, err := h.FetchArticlesByTag(t.Context(), connect.NewRequest(&datahubv1.FetchArticlesByTagRequest{
			TagName: "ai", Limit: 10, UserId: userID,
		}))
		require.NoError(t, err)
		assert.Equal(t, hosts, p.gotHosts)
		require.NotNil(t, p.gotUser)
		assert.Equal(t, uuid.MustParse(userID), *p.gotUser)

		p2 := &fakeFetchByTagForAI{}
		h2 := newFilterTestHandler(WithFetchArticlesByTagForAIMaterialPort(p2), WithSourceUse(&fakeSourceUseUsecase{err: hostErr}))
		_, err = h2.FetchArticlesByTag(t.Context(), connect.NewRequest(&datahubv1.FetchArticlesByTagRequest{
			TagName: "ai", Limit: 10, UserId: userID,
		}))
		assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		assert.False(t, p2.called)
	})
}

func TestGetArticleContent_ByPeerAndReadingOnly(t *testing.T) {
	hosts := []string{"allowed.example.com"}

	tests := []struct {
		name            string
		peer            string
		url             string
		hosts           []string
		hostErr         error
		wantCode        connect.Code
		wantReadingOnly bool
	}{
		{"pre-processor allowed", "pre-processor", "https://allowed.example.com/1", hosts, nil, 0, false},
		{"pre-processor blocked sets reading_only", "pre-processor", "https://blocked.example.com/1", hosts, nil, 0, true},
		{"pre-processor empty url sets reading_only", "pre-processor", "", hosts, nil, 0, true},
		{"pre-processor unparsable url sets reading_only", "pre-processor", "not-a-url", hosts, nil, 0, true},
		{"pre-processor uppercase port userinfo", "pre-processor", "http://u@ALLOWED.EXAMPLE.COM:8080/1", hosts, nil, 0, false},
		{"tag-generator allowed", "tag-generator", "https://allowed.example.com/1", hosts, nil, 0, false},
		{"tag-generator blocked is NotFound", "tag-generator", "https://blocked.example.com/1", hosts, nil, connect.CodeNotFound, false},
		{"tag-generator empty list is NotFound", "tag-generator", "https://allowed.example.com/1", []string{}, nil, connect.CodeNotFound, false},
		{"recap-worker blocked is NotFound", "recap-worker", "https://blocked.example.com/1", hosts, nil, connect.CodeNotFound, false},
		{"acolyte-orchestrator blocked is NotFound", "acolyte-orchestrator", "https://blocked.example.com/1", hosts, nil, connect.CodeNotFound, false},
		{"alt-backend blocked returns content with reading_only", "alt-backend", "https://blocked.example.com/1", hosts, nil, 0, true},
		{"rag-orchestrator blocked returns content with reading_only", "rag-orchestrator", "https://blocked.example.com/1", hosts, nil, 0, true},
		{"search-indexer blocked returns content with reading_only", "search-indexer", "https://blocked.example.com/1", hosts, nil, 0, true},
		{"host list error is Unavailable", "tag-generator", "https://allowed.example.com/1", nil, errors.New("boom"), connect.CodeUnavailable, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			content := &internal_article_port.ArticleContent{ID: "a1", Title: "T", Content: "Body", URL: tc.url, UserID: "u1"}
			h := newFilterTestHandler(
				WithArticleIngestionPorts(nil, nil, nil, &fakeGetArticleContentPort{content: content}, nil, nil),
				WithSourceUse(&fakeSourceUseUsecase{hosts: tc.hosts, err: tc.hostErr}),
			)
			req := setPeer(connect.NewRequest(&datahubv1.GetArticleContentRequest{ArticleId: "a1"}), tc.peer)
			resp, err := h.GetArticleContent(t.Context(), req)
			if tc.wantCode != 0 {
				require.Error(t, err)
				assert.Equal(t, tc.wantCode, connect.CodeOf(err))
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "Body", resp.Msg.GetContent())
			assert.Equal(t, tc.wantReadingOnly, resp.Msg.GetReadingOnly())
		})
	}
}

func TestBatchGetArticlesByIDs_ByPeer(t *testing.T) {
	allowedID, blockedID, badURLID := uuid.New(), uuid.New(), uuid.New()
	readPort := &fakeArticleReadPort{
		articles: []*domain.Article{
			{ID: allowedID, Title: "allowed", URL: "https://allowed.example.com/1"},
			{ID: blockedID, Title: "blocked", URL: "https://blocked.example.com/2"},
			{ID: badURLID, Title: "bad", URL: "not-a-url"},
		},
	}
	ids := []string{allowedID.String(), blockedID.String(), badURLID.String()}

	for _, peer := range []string{"recap-worker", "tag-generator", "acolyte-orchestrator"} {
		t.Run(peer+" omits non-accepted hosts", func(t *testing.T) {
			h := newFilterTestHandler(
				WithArticleCapabilities(&fakeArticleWritePort{}, readPort, &fakeKnowledgeBackfillPort{}),
				WithSourceUse(&fakeSourceUseUsecase{hosts: []string{"allowed.example.com"}}),
			)
			resp, err := h.BatchGetArticlesByIDs(t.Context(), setPeer(connect.NewRequest(&datahubv1.BatchGetArticlesByIDsRequest{ArticleIds: ids}), peer))
			require.NoError(t, err)
			require.Len(t, resp.Msg.GetArticles(), 1)
			assert.Equal(t, allowedID.String(), resp.Msg.GetArticles()[0].GetId())
		})

		t.Run(peer+" empty host list omits all", func(t *testing.T) {
			h := newFilterTestHandler(
				WithArticleCapabilities(&fakeArticleWritePort{}, readPort, &fakeKnowledgeBackfillPort{}),
				WithSourceUse(&fakeSourceUseUsecase{hosts: []string{}}),
			)
			resp, err := h.BatchGetArticlesByIDs(t.Context(), setPeer(connect.NewRequest(&datahubv1.BatchGetArticlesByIDsRequest{ArticleIds: ids}), peer))
			require.NoError(t, err)
			assert.Empty(t, resp.Msg.GetArticles())
		})

		t.Run(peer+" host list error returns Unavailable", func(t *testing.T) {
			h := newFilterTestHandler(
				WithArticleCapabilities(&fakeArticleWritePort{}, readPort, &fakeKnowledgeBackfillPort{}),
				WithSourceUse(&fakeSourceUseUsecase{err: errors.New("boom")}),
			)
			_, err := h.BatchGetArticlesByIDs(t.Context(), setPeer(connect.NewRequest(&datahubv1.BatchGetArticlesByIDsRequest{ArticleIds: ids}), peer))
			require.Error(t, err)
			assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		})
	}

	for _, peer := range []string{"alt-backend", "search-indexer", "rag-orchestrator"} {
		t.Run(peer+" stays unfiltered even when host list fails", func(t *testing.T) {
			h := newFilterTestHandler(
				WithArticleCapabilities(&fakeArticleWritePort{}, readPort, &fakeKnowledgeBackfillPort{}),
				WithSourceUse(&fakeSourceUseUsecase{err: errors.New("boom")}),
			)
			resp, err := h.BatchGetArticlesByIDs(t.Context(), setPeer(connect.NewRequest(&datahubv1.BatchGetArticlesByIDsRequest{ArticleIds: ids}), peer))
			require.NoError(t, err)
			assert.Len(t, resp.Msg.GetArticles(), 3)
		})
	}
}

func TestGetArticleContentByID_ByPeer(t *testing.T) {
	userID := uuid.MustParse("33333333-3333-4333-8333-333333333333")
	blockedRead := &fakeArticleReadPort{content: &domain.ArticleContent{ID: "a1", Title: "T", Content: "C", URL: "https://blocked.example.com/a"}}
	allowedRead := &fakeArticleReadPort{content: &domain.ArticleContent{ID: "a1", Title: "T", Content: "C", URL: "https://allowed.example.com/a"}}

	for _, peer := range []string{"acolyte-orchestrator", "tag-generator", "recap-worker"} {
		t.Run(peer+" blocked returns unset article", func(t *testing.T) {
			h := newFilterTestHandler(
				WithArticleCapabilities(&fakeArticleWritePort{}, blockedRead, &fakeKnowledgeBackfillPort{}),
				WithSourceUse(&fakeSourceUseUsecase{hosts: []string{"allowed.example.com"}}),
			)
			resp, err := h.GetArticleContentByID(t.Context(), setPeer(connect.NewRequest(&datahubv1.GetArticleContentByIDRequest{ArticleId: "a1", UserId: userID.String()}), peer))
			require.NoError(t, err)
			assert.Nil(t, resp.Msg.GetArticle())
		})

		t.Run(peer+" allowed returns article", func(t *testing.T) {
			h := newFilterTestHandler(
				WithArticleCapabilities(&fakeArticleWritePort{}, allowedRead, &fakeKnowledgeBackfillPort{}),
				WithSourceUse(&fakeSourceUseUsecase{hosts: []string{"allowed.example.com"}}),
			)
			resp, err := h.GetArticleContentByID(t.Context(), setPeer(connect.NewRequest(&datahubv1.GetArticleContentByIDRequest{ArticleId: "a1", UserId: userID.String()}), peer))
			require.NoError(t, err)
			require.NotNil(t, resp.Msg.GetArticle())
			assert.Equal(t, "a1", resp.Msg.GetArticle().GetId())
		})

		t.Run(peer+" host list error returns Unavailable", func(t *testing.T) {
			h := newFilterTestHandler(
				WithArticleCapabilities(&fakeArticleWritePort{}, allowedRead, &fakeKnowledgeBackfillPort{}),
				WithSourceUse(&fakeSourceUseUsecase{err: errors.New("boom")}),
			)
			_, err := h.GetArticleContentByID(t.Context(), setPeer(connect.NewRequest(&datahubv1.GetArticleContentByIDRequest{ArticleId: "a1", UserId: userID.String()}), peer))
			require.Error(t, err)
			assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		})
	}

	for _, peer := range []string{"alt-backend", "search-indexer", "rag-orchestrator"} {
		t.Run(peer+" stays unfiltered even when host list fails", func(t *testing.T) {
			h := newFilterTestHandler(
				WithArticleCapabilities(&fakeArticleWritePort{}, blockedRead, &fakeKnowledgeBackfillPort{}),
				WithSourceUse(&fakeSourceUseUsecase{err: errors.New("boom")}),
			)
			resp, err := h.GetArticleContentByID(t.Context(), setPeer(connect.NewRequest(&datahubv1.GetArticleContentByIDRequest{ArticleId: "a1", UserId: userID.String()}), peer))
			require.NoError(t, err)
			require.NotNil(t, resp.Msg.GetArticle())
			assert.Equal(t, "a1", resp.Msg.GetArticle().GetId())
		})
	}
}
