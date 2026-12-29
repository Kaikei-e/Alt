package usecase_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeKeywordSearcher struct {
	searchHits  []domain.SearchHit
	bm25Hits    []domain.BM25SearchResult
	periodHits  []domain.BM25SearchResult
	err         error
	searchCalls int
	bm25Limit   int
	periodLimit int
	lastPeriod  domain.Period
	lastUserID  string
}

func (f *fakeKeywordSearcher) Search(_ context.Context, _ string, userID string) ([]domain.SearchHit, error) {
	f.searchCalls++
	f.lastUserID = userID
	if f.err != nil {
		return nil, f.err
	}
	return f.searchHits, nil
}

func (f *fakeKeywordSearcher) SearchBM25(_ context.Context, _ string, limit int, userID string) ([]domain.BM25SearchResult, error) {
	f.bm25Limit = limit
	f.lastUserID = userID
	if f.err != nil {
		return nil, f.err
	}
	return f.bm25Hits, nil
}

func (f *fakeKeywordSearcher) SearchPeriod(_ context.Context, _ string, period domain.Period, limit int, userID string) ([]domain.BM25SearchResult, error) {
	f.periodLimit = limit
	f.lastPeriod = period
	f.lastUserID = userID
	if f.err != nil {
		return nil, f.err
	}
	return f.periodHits, nil
}

type fakeAIMaterialFilter struct {
	allowed map[string]bool
	err     error
	calls   int
	lastIDs []string
	lastUID uuid.UUID
}

func (f *fakeAIMaterialFilter) FilterAIMaterialArticleIDs(_ context.Context, articleIDs []string, userID uuid.UUID) (map[string]bool, error) {
	f.calls++
	f.lastIDs = append([]string(nil), articleIDs...)
	f.lastUID = userID
	if f.err != nil {
		return nil, f.err
	}
	return f.allowed, nil
}

func TestNewAIMaterialSearchClient_PanicsOnNilDeps(t *testing.T) {
	assert.Panics(t, func() {
		usecase.NewAIMaterialSearchClient(nil, &fakeAIMaterialFilter{})
	})
	assert.Panics(t, func() {
		usecase.NewAIMaterialSearchClient(&fakeKeywordSearcher{}, nil)
	})
}

func TestAIMaterialSearchClient_Search_FiltersAndKeepsOrder(t *testing.T) {
	uid := uuid.New()
	inner := &fakeKeywordSearcher{
		searchHits: []domain.SearchHit{
			{ID: "a1", Title: "first"},
			{ID: "a2", Title: "second"},
			{ID: "a3", Title: "third"},
			{ID: "a4", Title: "fourth"},
		},
	}
	filter := &fakeAIMaterialFilter{
		allowed: map[string]bool{"a2": true, "a4": true},
	}
	client := usecase.NewAIMaterialSearchClient(inner, filter)

	got, err := client.Search(context.Background(), "query", uid.String())
	require.NoError(t, err)
	assert.Equal(t, 1, filter.calls)
	assert.Equal(t, []string{"a1", "a2", "a3", "a4"}, filter.lastIDs)
	assert.Equal(t, uid, filter.lastUID)
	assert.Equal(t, []domain.SearchHit{
		{ID: "a2", Title: "second"},
		{ID: "a4", Title: "fourth"},
	}, got)
}

func TestAIMaterialSearchClient_SearchBM25_DoublesLimitKeepsOrderRenumbersAndCuts(t *testing.T) {
	uid := uuid.New()
	inner := &fakeKeywordSearcher{
		bm25Hits: []domain.BM25SearchResult{
			{ArticleID: "a1", Title: "skip1", Rank: 1},
			{ArticleID: "a2", Title: "keep1", Rank: 2},
			{ArticleID: "a3", Title: "skip2", Rank: 3},
			{ArticleID: "a4", Title: "keep2", Rank: 4},
			{ArticleID: "a5", Title: "keep3", Rank: 5},
		},
	}
	filter := &fakeAIMaterialFilter{
		allowed: map[string]bool{"a2": true, "a4": true, "a5": true},
	}
	client := usecase.NewAIMaterialSearchClient(inner, filter)

	got, err := client.SearchBM25(context.Background(), "query", 2, uid.String())
	require.NoError(t, err)
	assert.Equal(t, 4, inner.bm25Limit)
	assert.Equal(t, 1, filter.calls)
	assert.Equal(t, []string{"a1", "a2", "a3", "a4", "a5"}, filter.lastIDs)
	assert.Equal(t, []domain.BM25SearchResult{
		{ArticleID: "a2", Title: "keep1", Rank: 1},
		{ArticleID: "a4", Title: "keep2", Rank: 2},
	}, got)
}

func TestAIMaterialSearchClient_SearchBM25_CapsFetchLimitAt1000(t *testing.T) {
	uid := uuid.New()
	inner := &fakeKeywordSearcher{}
	filter := &fakeAIMaterialFilter{}
	client := usecase.NewAIMaterialSearchClient(inner, filter)

	got, err := client.SearchBM25(context.Background(), "query", 700, uid.String())
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Equal(t, 1000, inner.bm25Limit)
	assert.Equal(t, 0, filter.calls)
}

func TestAIMaterialSearchClient_SearchPeriod_FiltersRenumbersAndCapsLimit(t *testing.T) {
	uid := uuid.New()
	period := domain.Period{
		From: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		To:   time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
	}
	inner := &fakeKeywordSearcher{
		periodHits: []domain.BM25SearchResult{
			{ArticleID: "p1", Title: "drop", Rank: 1},
			{ArticleID: "p2", Title: "first", Rank: 2},
			{ArticleID: "p3", Title: "second", Rank: 3},
			{ArticleID: "p4", Title: "third", Rank: 4},
		},
	}
	filter := &fakeAIMaterialFilter{
		allowed: map[string]bool{"p2": true, "p3": true, "p4": true},
	}
	client := usecase.NewAIMaterialSearchClient(inner, filter)

	got, err := client.SearchPeriod(context.Background(), "query", period, 2, uid.String())
	require.NoError(t, err)
	assert.Equal(t, 4, inner.periodLimit)
	assert.Equal(t, period, inner.lastPeriod)
	assert.Equal(t, 1, filter.calls)
	assert.Equal(t, []domain.BM25SearchResult{
		{ArticleID: "p2", Title: "first", Rank: 1},
		{ArticleID: "p3", Title: "second", Rank: 2},
	}, got)
}

func TestAIMaterialSearchClient_ReturnsLookupError(t *testing.T) {
	uid := uuid.New()
	wantErr := errors.New("lookup boom")
	inner := &fakeKeywordSearcher{
		searchHits: []domain.SearchHit{{ID: "a1"}},
		bm25Hits:   []domain.BM25SearchResult{{ArticleID: "a1", Rank: 1}},
		periodHits: []domain.BM25SearchResult{{ArticleID: "a1", Rank: 1}},
	}
	filter := &fakeAIMaterialFilter{err: wantErr}
	client := usecase.NewAIMaterialSearchClient(inner, filter)
	period := domain.Period{
		From: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		To:   time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
	}

	_, err := client.Search(context.Background(), "q", uid.String())
	require.ErrorIs(t, err, wantErr)
	_, err = client.SearchBM25(context.Background(), "q", 5, uid.String())
	require.ErrorIs(t, err, wantErr)
	_, err = client.SearchPeriod(context.Background(), "q", period, 5, uid.String())
	require.ErrorIs(t, err, wantErr)
}

func TestAIMaterialSearchClient_RejectsInvalidUserID(t *testing.T) {
	inner := &fakeKeywordSearcher{}
	filter := &fakeAIMaterialFilter{}
	client := usecase.NewAIMaterialSearchClient(inner, filter)
	period := domain.Period{
		From: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		To:   time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
	}

	for _, bad := range []string{"", "not-a-uuid", uuid.Nil.String()} {
		_, err := client.Search(context.Background(), "q", bad)
		require.Error(t, err)
		_, err = client.SearchBM25(context.Background(), "q", 5, bad)
		require.Error(t, err)
		_, err = client.SearchPeriod(context.Background(), "q", period, 5, bad)
		require.Error(t, err)
	}
	assert.Equal(t, 0, inner.searchCalls)
	assert.Equal(t, 0, filter.calls)
}
