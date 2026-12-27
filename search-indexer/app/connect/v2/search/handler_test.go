package search

import (
	"context"
	"errors"
	"search-indexer/domain"
	"search-indexer/logger"
	"search-indexer/port"
	"search-indexer/usecase"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	searchv2 "search-indexer/gen/proto/services/search/v2"
)

func TestMain(m *testing.M) {
	logger.Init()
	m.Run()
}

type fakeAuthHub struct{}

func (f *fakeAuthHub) IntrospectToken(ctx context.Context, token string) (*port.TokenIntrospection, error) {
	return &port.TokenIntrospection{Active: true, Sub: token}, nil
}

// mockSearchEngine implements port.SearchEngine for testing.

type mockSearchEngine struct {
	docs           []domain.SearchDocument
	estimatedTotal int64
	err            error
}

func (m *mockSearchEngine) IndexDocuments(ctx context.Context, docs []domain.SearchDocument) error {
	return m.err
}
func (m *mockSearchEngine) DeleteDocuments(ctx context.Context, ids []string) error {
	return m.err
}
func (m *mockSearchEngine) SearchByUserIDWithDateFilter(ctx context.Context, query string, userID string, publishedAfter, publishedBefore *time.Time, limit int) ([]domain.SearchDocument, error) {
	return m.docs, m.err
}
func (m *mockSearchEngine) EnsureIndex(ctx context.Context) error { return m.err }
func (m *mockSearchEngine) SearchByUserID(ctx context.Context, query string, userID string, limit int) ([]domain.SearchDocument, error) {
	return m.docs, m.err
}
func (m *mockSearchEngine) SearchByUserIDWithPagination(ctx context.Context, query string, userID string, offset, limit int64) ([]domain.SearchDocument, int64, error) {
	return m.docs, m.estimatedTotal, m.err
}
func (m *mockSearchEngine) RegisterSynonyms(ctx context.Context, synonyms map[string][]string) error {
	return m.err
}
func (m *mockSearchEngine) ListUntaggedDocumentIDs(ctx context.Context, offset, limit int) ([]string, error) {
	return nil, nil
}

func (m *mockSearchEngine) PruneTaskHistory(ctx context.Context, olderThan time.Duration) error {
	return m.err
}

var _ port.SearchEngine = (*mockSearchEngine)(nil)

// mockRecapSearchEngine implements port.RecapSearchEngine for testing.
type mockRecapSearchEngine struct {
	docs           []domain.RecapDocument
	estimatedTotal int64
	err            error
	lastQuery      string
	lastLimit      int
}

func (m *mockRecapSearchEngine) EnsureRecapIndex(ctx context.Context) error { return m.err }
func (m *mockRecapSearchEngine) IndexRecapDocuments(ctx context.Context, docs []domain.RecapDocument) error {
	return m.err
}
func (m *mockRecapSearchEngine) SearchRecaps(ctx context.Context, query string, limit int) ([]domain.RecapDocument, int64, error) {
	m.lastQuery = query
	m.lastLimit = limit
	if m.err != nil {
		return nil, 0, m.err
	}
	return m.docs, m.estimatedTotal, nil
}

var _ port.RecapSearchEngine = (*mockRecapSearchEngine)(nil)

func TestHandler_SearchArticles_Success(t *testing.T) {
	now := time.Now()
	article, _ := domain.NewArticle("1", "Test Title", "Test Content", []string{"go", "test"}, now, "user1")
	doc := domain.NewSearchDocument(article)

	se := &mockSearchEngine{
		docs:           []domain.SearchDocument{doc},
		estimatedTotal: 1,
	}
	uc := usecase.NewSearchByUserUsecase(se)
	handler := NewHandler(uc, nil, usecase.NewAuthUsecase(&fakeAuthHub{}))

	req := func() *connect.Request[searchv2.SearchArticlesRequest] {
		r := connect.NewRequest(&searchv2.SearchArticlesRequest{
			Query:  "test",
			UserId: "user1",
			Limit:  10,
		})
		r.Header().Set("Authorization", "Bearer user1")
		return r
	}()

	resp, err := handler.SearchArticles(context.Background(), req)
	if err != nil {
		t.Fatalf("SearchArticles() error = %v", err)
	}

	if resp.Msg.GetQuery() != "test" {
		t.Errorf("Query = %q, want %q", resp.Msg.GetQuery(), "test")
	}
	if len(resp.Msg.GetHits()) != 1 {
		t.Fatalf("Hits count = %d, want 1", len(resp.Msg.GetHits()))
	}
	if resp.Msg.GetHits()[0].GetId() != "1" {
		t.Errorf("Hit ID = %q, want %q", resp.Msg.GetHits()[0].GetId(), "1")
	}
	if got := resp.Msg.GetHits()[0].GetTags(); !slices.Equal(got, []string{"go", "test"}) {
		t.Errorf("Tags = %v, want the indexed tags", got)
	}
	if resp.Msg.GetEstimatedTotalHits() != 1 {
		t.Errorf("EstimatedTotalHits = %d, want 1", resp.Msg.GetEstimatedTotalHits())
	}
}

func TestHandler_SearchArticles_EmptyQuery(t *testing.T) {
	se := &mockSearchEngine{}
	uc := usecase.NewSearchByUserUsecase(se)
	handler := NewHandler(uc, nil, usecase.NewAuthUsecase(&fakeAuthHub{}))

	req := func() *connect.Request[searchv2.SearchArticlesRequest] {
		r := connect.NewRequest(&searchv2.SearchArticlesRequest{
			Query:  "",
			UserId: "user1",
			Limit:  10,
		})
		r.Header().Set("Authorization", "Bearer user1")
		return r
	}()

	_, err := handler.SearchArticles(context.Background(), req)
	if err == nil {
		t.Fatal("SearchArticles() should return error for empty query")
	}

	connectErr := new(connect.Error)
	if !connect.IsNotModifiedError(err) {
		// Check it's an invalid argument error
		if ok := func() *connect.Error {
			target := &connect.Error{}
			_ = errors.As(err, &target)
			return target
		}(); ok != nil {
			connectErr = ok
		}
	}
	if connectErr.Code() != connect.CodeInvalidArgument {
		t.Errorf("Error code = %v, want InvalidArgument", connectErr.Code())
	}
}

func TestHandler_SearchArticles_EmptyUserID(t *testing.T) {
	se := &mockSearchEngine{}
	uc := usecase.NewSearchByUserUsecase(se)
	handler := NewHandler(uc, nil, usecase.NewAuthUsecase(&fakeAuthHub{}))

	req := func() *connect.Request[searchv2.SearchArticlesRequest] {
		r := connect.NewRequest(&searchv2.SearchArticlesRequest{
			Query:  "test",
			UserId: "",
			Limit:  10,
		})
		r.Header().Set("Authorization", "Bearer user1")
		return r
	}()

	_, err := handler.SearchArticles(context.Background(), req)
	if err == nil {
		t.Fatal("SearchArticles() should return error for empty user_id")
	}
}

func TestHandler_SearchArticles_NegativeOffset(t *testing.T) {
	se := &mockSearchEngine{}
	uc := usecase.NewSearchByUserUsecase(se)
	handler := NewHandler(uc, nil, usecase.NewAuthUsecase(&fakeAuthHub{}))

	req := func() *connect.Request[searchv2.SearchArticlesRequest] {
		r := connect.NewRequest(&searchv2.SearchArticlesRequest{
			Query:  "test",
			UserId: "user1",
			Offset: -1,
			Limit:  10,
		})
		r.Header().Set("Authorization", "Bearer user1")
		return r
	}()

	_, err := handler.SearchArticles(context.Background(), req)
	if err == nil {
		t.Fatal("SearchArticles() should return error for negative offset")
	}
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) {
		t.Fatalf("error type = %T, want *connect.Error", err)
	}
	if connectErr.Code() != connect.CodeInvalidArgument {
		t.Errorf("Error code = %v, want InvalidArgument", connectErr.Code())
	}
}

func TestHandler_SearchArticles_ValidationErrorsReturnInvalidArgument(t *testing.T) {
	se := &mockSearchEngine{}
	uc := usecase.NewSearchByUserUsecase(se)
	handler := NewHandler(uc, nil, usecase.NewAuthUsecase(&fakeAuthHub{}))

	tests := []struct {
		name  string
		query string
		limit int32
	}{
		{name: "limit too large", query: "test", limit: 5000},
		{name: "query with null byte", query: "a\x00b", limit: 10},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := connect.NewRequest(&searchv2.SearchArticlesRequest{
				Query:  tt.query,
				UserId: "user1",
				Limit:  tt.limit,
			})
			req.Header().Set("Authorization", "Bearer user1")

			_, err := handler.SearchArticles(context.Background(), req)
			if err == nil {
				t.Fatal("SearchArticles() error = nil, want InvalidArgument")
			}
			if got := connect.CodeOf(err); got != connect.CodeInvalidArgument {
				t.Errorf("connect.CodeOf(err) = %v, want %v (err = %v)", got, connect.CodeInvalidArgument, err)
			}
		})
	}
}

func TestHandler_SearchArticles_SearchError(t *testing.T) {
	se := &mockSearchEngine{
		err: &domain.SearchEngineError{Op: "Search", Err: errors.New("search failed")},
	}
	uc := usecase.NewSearchByUserUsecase(se)
	handler := NewHandler(uc, nil, usecase.NewAuthUsecase(&fakeAuthHub{}))

	req := func() *connect.Request[searchv2.SearchArticlesRequest] {
		r := connect.NewRequest(&searchv2.SearchArticlesRequest{
			Query:  "test",
			UserId: "user1",
			Limit:  10,
		})
		r.Header().Set("Authorization", "Bearer user1")
		return r
	}()

	_, err := handler.SearchArticles(context.Background(), req)
	if err == nil {
		t.Fatal("SearchArticles() should return error on search engine failure")
	}
}

func TestHandler_SearchArticles_NilTags(t *testing.T) {
	// Document with nil tags should return empty slice
	doc := domain.SearchDocument{
		ID:      "1",
		Title:   "Test",
		Content: "Content",
		Tags:    nil,
	}

	se := &mockSearchEngine{
		docs:           []domain.SearchDocument{doc},
		estimatedTotal: 1,
	}
	uc := usecase.NewSearchByUserUsecase(se)
	handler := NewHandler(uc, nil, usecase.NewAuthUsecase(&fakeAuthHub{}))

	req := func() *connect.Request[searchv2.SearchArticlesRequest] {
		r := connect.NewRequest(&searchv2.SearchArticlesRequest{
			Query:  "test",
			UserId: "user1",
			Limit:  10,
		})
		r.Header().Set("Authorization", "Bearer user1")
		return r
	}()

	resp, err := handler.SearchArticles(context.Background(), req)
	if err != nil {
		t.Fatalf("SearchArticles() error = %v", err)
	}

	if resp.Msg.Hits[0].Tags == nil {
		t.Error("Tags should not be nil, expected empty slice")
	}
}

func TestHandler_SearchRecaps_WithQuery(t *testing.T) {
	recapEngine := &mockRecapSearchEngine{
		docs: []domain.RecapDocument{
			{
				ID:       "job1__tech",
				JobID:    "job1",
				Genre:    "tech",
				Summary:  "Technology recap",
				TopTerms: []string{"ai", "golang"},
				Tags:     []string{"artificial-intelligence"},
				Bullets:  []string{"bullet1"},
			},
		},
		estimatedTotal: 1,
	}
	recapUC := usecase.NewSearchRecapsUsecase(recapEngine)
	handler := NewHandler(nil, recapUC, usecase.NewAuthUsecase(&fakeAuthHub{}))

	query := "technology ai"
	req := connect.NewRequest(&searchv2.SearchRecapsRequest{
		Query: &query,
		Limit: 10,
	})

	resp, err := handler.SearchRecaps(context.Background(), req)
	if err != nil {
		t.Fatalf("SearchRecaps() error = %v", err)
	}

	if len(resp.Msg.GetHits()) != 1 {
		t.Fatalf("Hits count = %d, want 1", len(resp.Msg.GetHits()))
	}
	hit := resp.Msg.GetHits()[0]
	if hit.GetGenre() != "tech" {
		t.Errorf("Genre = %q, want %q", hit.GetGenre(), "tech")
	}
	if got := hit.GetTopTerms(); !slices.Equal(got, []string{"ai", "golang"}) {
		t.Errorf("TopTerms = %v, want the indexed terms", got)
	}
	if got := hit.GetBullets(); !slices.Equal(got, []string{"bullet1"}) {
		t.Errorf("Bullets = %v, want the indexed bullets", got)
	}
	if got := hit.GetTags(); !slices.Equal(got, []string{"artificial-intelligence"}) {
		t.Errorf("Tags = %v, want the indexed tags", got)
	}
	if resp.Msg.GetEstimatedTotalHits() != 1 {
		t.Errorf("EstimatedTotalHits = %d, want 1", resp.Msg.GetEstimatedTotalHits())
	}
	// Verify the query was passed to the search engine
	if recapEngine.lastQuery != "technology ai" {
		t.Errorf("Search engine received query = %q, want %q", recapEngine.lastQuery, "technology ai")
	}
}

func TestHandler_SearchRecaps_QueryTakesPrecedenceOverTagName(t *testing.T) {
	recapEngine := &mockRecapSearchEngine{
		docs:           []domain.RecapDocument{},
		estimatedTotal: 0,
	}
	recapUC := usecase.NewSearchRecapsUsecase(recapEngine)
	handler := NewHandler(nil, recapUC, usecase.NewAuthUsecase(&fakeAuthHub{}))

	query := "free text search"
	req := connect.NewRequest(&searchv2.SearchRecapsRequest{
		TagName: "some-tag",
		Query:   &query,
		Limit:   10,
	})

	_, err := handler.SearchRecaps(context.Background(), req)
	if err != nil {
		t.Fatalf("SearchRecaps() error = %v", err)
	}

	// When both query and tag_name are set, query takes precedence
	if recapEngine.lastQuery != "free text search" {
		t.Errorf("Search engine received query = %q, want %q (query should take precedence over tag_name)", recapEngine.lastQuery, "free text search")
	}
}

func TestHandler_SearchRecaps_FallbackToTagName(t *testing.T) {
	recapEngine := &mockRecapSearchEngine{
		docs:           []domain.RecapDocument{},
		estimatedTotal: 0,
	}
	recapUC := usecase.NewSearchRecapsUsecase(recapEngine)
	handler := NewHandler(nil, recapUC, usecase.NewAuthUsecase(&fakeAuthHub{}))

	req := connect.NewRequest(&searchv2.SearchRecapsRequest{
		TagName: "golang",
		Limit:   10,
	})

	_, err := handler.SearchRecaps(context.Background(), req)
	if err != nil {
		t.Fatalf("SearchRecaps() error = %v", err)
	}

	// When query is not set, tag_name is used
	if recapEngine.lastQuery != "golang" {
		t.Errorf("Search engine received query = %q, want %q (should fall back to tag_name)", recapEngine.lastQuery, "golang")
	}
}

func TestHandler_SearchRecaps_NeitherQueryNorTagName(t *testing.T) {
	recapEngine := &mockRecapSearchEngine{}
	recapUC := usecase.NewSearchRecapsUsecase(recapEngine)
	handler := NewHandler(nil, recapUC, usecase.NewAuthUsecase(&fakeAuthHub{}))

	req := connect.NewRequest(&searchv2.SearchRecapsRequest{
		Limit: 10,
	})

	_, err := handler.SearchRecaps(context.Background(), req)
	if err == nil {
		t.Fatal("SearchRecaps() should return error when neither query nor tag_name is set")
	}

	connectErr := &connect.Error{}
	ok := errors.As(err, &connectErr)
	if !ok {
		t.Fatalf("Expected *connect.Error, got %T", err)
	}
	if connectErr.Code() != connect.CodeInvalidArgument {
		t.Errorf("Error code = %v, want InvalidArgument", connectErr.Code())
	}
}

func TestHandler_SearchArticles_ReturnsThePublicationDate(t *testing.T) {
	jst := time.FixedZone("JST", 9*60*60)
	se := &mockSearchEngine{
		docs: []domain.SearchDocument{
			{ID: "dated", PublishedAt: time.Date(2026, 4, 18, 18, 0, 0, 0, jst)},
			{ID: "undated"},
		},
		estimatedTotal: 2,
	}
	handler := NewHandler(usecase.NewSearchByUserUsecase(se), nil, usecase.NewAuthUsecase(&fakeAuthHub{}))
	req := connect.NewRequest(&searchv2.SearchArticlesRequest{Query: "test", UserId: "user1", Limit: 10})
	req.Header().Set("Authorization", "Bearer user1")

	resp, err := handler.SearchArticles(context.Background(), req)
	if err != nil {
		t.Fatalf("SearchArticles() error = %v", err)
	}
	for i, want := range []string{"2026-04-18T09:00:00Z", ""} {
		if hit := resp.Msg.GetHits()[i]; hit.GetPublishedAt() != want {
			t.Errorf("%s: PublishedAt = %q, want %q", hit.GetId(), hit.GetPublishedAt(), want)
		}
	}
}

type recordingAuthHub struct {
	fakeAuthHub
	tokens []string
}

func (r *recordingAuthHub) IntrospectToken(ctx context.Context, token string) (*port.TokenIntrospection, error) {
	r.tokens = append(r.tokens, token)
	return r.fakeAuthHub.IntrospectToken(ctx, token)
}

type countingSearchEngine struct {
	mockSearchEngine
	searches int
}

func (c *countingSearchEngine) SearchByUserIDWithPagination(ctx context.Context, query string, userID string, offset, limit int64) ([]domain.SearchDocument, int64, error) {
	c.searches++
	return c.mockSearchEngine.SearchByUserIDWithPagination(ctx, query, userID, offset, limit)
}

// The stub hub answers with the token itself as the subject.
func TestHandler_SearchArticles_TokenSource(t *testing.T) {
	tests := []struct {
		name          string
		authorization string
		backendToken  string
		wantCode      connect.Code
		wantVerified  []string
	}{
		{name: "bearer token", authorization: "Bearer user1", wantVerified: []string{"user1"}},
		{name: "backend token only", backendToken: "user1", wantVerified: []string{"user1"}},
		{name: "backend token beside a non-bearer header", authorization: "Basic dXNlcjE=", backendToken: "user1", wantVerified: []string{"user1"}},
		{name: "bearer token of another user", authorization: "Bearer user2", wantCode: connect.CodePermissionDenied, wantVerified: []string{"user2"}},
		{name: "non-bearer header only", authorization: "user1", wantCode: connect.CodeUnauthenticated},
		{name: "no header", wantCode: connect.CodeUnauthenticated},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &countingSearchEngine{}
			hub := &recordingAuthHub{}
			handler := NewHandler(usecase.NewSearchByUserUsecase(engine), nil, usecase.NewAuthUsecase(hub))
			req := connect.NewRequest(&searchv2.SearchArticlesRequest{Query: "test", UserId: "user1", Limit: 10})
			if tt.authorization != "" {
				req.Header().Set("Authorization", tt.authorization)
			}
			if tt.backendToken != "" {
				req.Header().Set("X-Alt-Backend-Token", tt.backendToken)
			}

			_, err := handler.SearchArticles(context.Background(), req)

			wantSearches := 0
			if tt.wantCode == 0 {
				wantSearches = 1
				if err != nil {
					t.Errorf("SearchArticles() error = %v, want nil", err)
				}
			} else if got := connect.CodeOf(err); got != tt.wantCode {
				t.Errorf("code = %v, want %v (err = %v)", got, tt.wantCode, err)
			}
			if engine.searches != wantSearches {
				t.Errorf("searches = %d, want %d", engine.searches, wantSearches)
			}
			if !slices.Equal(hub.tokens, tt.wantVerified) {
				t.Errorf("verified tokens = %q, want %q", hub.tokens, tt.wantVerified)
			}
		})
	}
}

func TestHandler_SearchRecaps_InputLengthLimit(t *testing.T) {
	longest := strings.Repeat("a", 1000)
	tooLong := longest + "a"

	tests := []struct {
		name     string
		req      *searchv2.SearchRecapsRequest
		wantCode connect.Code
		wantSent string
	}{
		{name: "longest query", req: &searchv2.SearchRecapsRequest{Query: &longest}, wantSent: longest},
		{name: "longest tag", req: &searchv2.SearchRecapsRequest{TagName: longest}, wantSent: longest},
		{name: "query one byte over", req: &searchv2.SearchRecapsRequest{Query: &tooLong}, wantCode: connect.CodeInvalidArgument},
		{name: "tag one byte over", req: &searchv2.SearchRecapsRequest{TagName: tooLong}, wantCode: connect.CodeInvalidArgument},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &mockRecapSearchEngine{}
			handler := NewHandler(nil, usecase.NewSearchRecapsUsecase(engine), usecase.NewAuthUsecase(&fakeAuthHub{}))

			_, err := handler.SearchRecaps(context.Background(), connect.NewRequest(tt.req))

			if tt.wantCode == 0 && err != nil {
				t.Errorf("SearchRecaps() error = %v, want nil", err)
			}
			if tt.wantCode != 0 && connect.CodeOf(err) != tt.wantCode {
				t.Errorf("code = %v, want %v", connect.CodeOf(err), tt.wantCode)
			}
			if engine.lastQuery != tt.wantSent {
				t.Errorf("the search engine received %d bytes, want %d", len(engine.lastQuery), len(tt.wantSent))
			}
		})
	}
}
