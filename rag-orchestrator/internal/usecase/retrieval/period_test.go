package retrieval_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase/retrieval"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type fakePeriodSearcher struct {
	mu      sync.Mutex
	hits    map[string][]domain.BM25SearchResult
	err     error
	periods []domain.Period
	queries []string
}

func (f *fakePeriodSearcher) SearchPeriod(_ context.Context, query string, period domain.Period, _ int, _ string) ([]domain.BM25SearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.periods = append(f.periods, period)
	f.queries = append(f.queries, query)
	return f.hits[query], f.err
}

const periodTestUser = "a0000000-0000-0000-0000-000000000001"

var testPeriod = domain.Period{
	From: time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
	To:   time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC),
}

// periodGraph answers an unscoped vector search with an article from outside the period, and a scoped one with a chunk of its article.
func periodGraph(searcher *fakePeriodSearcher) (*retrieval.RetrievalGraph, *mockChunkRepo) {
	encoder := new(mockVectorEncoder)
	encoder.On("Encode", mock.Anything, mock.Anything).Return([][]float32{{0.1}}, nil)
	chunkRepo := new(mockChunkRepo)
	chunkRepo.On("Search", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]domain.SearchResult{
		{Chunk: domain.RagChunk{ID: uuid.New(), Content: "old"}, ArticleID: "outside", Score: 0.99},
	}, nil)
	chunkRepo.On("SearchWithinArticles", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]domain.SearchResult{
		{Chunk: domain.RagChunk{ID: uuid.New(), Content: "inside chunk"}, ArticleID: "inside-1", Score: 0.7},
	}, nil)
	bm25 := new(mockBM25Searcher)
	bm25.On("SearchBM25", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]domain.BM25SearchResult{
		{ArticleID: "outside", Content: "old", Rank: 1},
	}, nil)

	return retrieval.NewRetrievalGraph(retrieval.GraphDeps{
		LLMClient:      new(mockLLMClient),
		Encoder:        encoder,
		ChunkRepo:      chunkRepo,
		BM25Searcher:   bm25,
		PeriodSearcher: searcher,
		Config: retrieval.GraphConfig{
			SearchLimit: 50, RRFK: 60, QuotaOriginal: 5, QuotaExpanded: 5,
			HybridSearchEnabled: true, BM25Limit: 50, DynamicLanguageAllocationEnabled: true,
		},
		Logger: discardLogger(),
	}), chunkRepo
}

func TestRetrievalGraph_PeriodLimitsBothSearches(t *testing.T) {
	searcher := &fakePeriodSearcher{hits: map[string][]domain.BM25SearchResult{
		"先週のAIニュース":    {{ArticleID: "inside-1", Content: "a", Rank: 1}},
		"AI news week": {{ArticleID: "inside-2", Content: "b", Rank: 1}, {ArticleID: "inside-1", Content: "a", Rank: 2}},
	}}
	g, chunkRepo := periodGraph(searcher)

	out, err := g.Execute(context.Background(), retrieval.GraphInput{
		Query: "先週のAIニュース", SearchQueries: []string{"AI news week"}, UserID: periodTestUser, Period: &testPeriod,
	})
	require.NoError(t, err)

	var ids []string
	for _, c := range out.Contexts {
		ids = append(ids, c.ArticleID)
	}
	assert.ElementsMatch(t, []string{"inside-1", "inside-2"}, ids)
	assert.Equal(t, 2, out.BM25HitCount)
	assert.ElementsMatch(t, []string{"先週のAIニュース", "AI news week"}, searcher.queries)
	assert.Equal(t, []domain.Period{testPeriod, testPeriod}, searcher.periods)
	chunkRepo.AssertCalled(t, "SearchWithinArticles", mock.Anything, mock.Anything,
		[]string{"inside-1", "inside-2"}, 50, uuid.MustParse(periodTestUser), "")
	chunkRepo.AssertNotCalled(t, "Search", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestRetrievalGraph_NothingInThePeriodReturnsNothing(t *testing.T) {
	g, _ := periodGraph(&fakePeriodSearcher{})

	out, err := g.Execute(context.Background(), retrieval.GraphInput{
		Query: "先週のAIニュース", SearchQueries: []string{"AI news week"}, UserID: periodTestUser, Period: &testPeriod,
	})
	require.NoError(t, err)
	assert.Empty(t, out.Contexts, "an article from outside the period must not stand in for one inside it")
}

func TestRetrievalGraph_PeriodSearchDownFallsBackToAnUnlimitedSearch(t *testing.T) {
	g, _ := periodGraph(&fakePeriodSearcher{err: errors.New("search-indexer down")})

	out, err := g.Execute(context.Background(), retrieval.GraphInput{
		Query: "先週のAIニュース", SearchQueries: []string{"AI news week"}, UserID: periodTestUser, Period: &testPeriod,
	})
	require.NoError(t, err)
	assert.NotEmpty(t, out.Contexts)
}

func TestRetrievalGraph_PeriodWithoutASearcherPanics(t *testing.T) {
	g := retrieval.NewRetrievalGraph(retrieval.GraphDeps{
		LLMClient: new(mockLLMClient), Encoder: func() *mockVectorEncoder {
			e := new(mockVectorEncoder)
			e.On("Encode", mock.Anything, mock.Anything).Return([][]float32{{0.1}}, nil)
			return e
		}(),
		ChunkRepo: func() *mockChunkRepo {
			r := new(mockChunkRepo)
			r.On("Search", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]domain.SearchResult{}, nil)
			return r
		}(),
		Config: retrieval.GraphConfig{SearchLimit: 50, RRFK: 60},
		Logger: discardLogger(),
	})
	assert.Panics(t, func() {
		_, _ = g.Execute(context.Background(), retrieval.GraphInput{
			Query: "先週のAIニュース", SearchQueries: []string{"AI news week"}, UserID: periodTestUser, Period: &testPeriod,
		})
	})
}
