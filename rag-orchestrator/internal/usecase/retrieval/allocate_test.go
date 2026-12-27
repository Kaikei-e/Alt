package retrieval_test

import (
	"fmt"
	"log/slog"
	"testing"
	"time"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase/retrieval"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

func TestAllocate_DynamicMode_SortsByScore(t *testing.T) {
	sc := &retrieval.StageContext{
		RetrievalID:   "test-1",
		QuotaOriginal: 3,
		QuotaExpanded: 3,
		RerankApplied: true,
		HitsOriginal: []domain.SearchResult{
			makeSearchResult("EN Article", 0.90),
			makeSearchResult("日本語記事", 0.85),
		},
		HitsExpanded: []retrieval.ContextItem{
			makeContextItem("トップ記事", 0.95),
			makeContextItem("Low Article", 0.40),
		},
	}

	contexts := retrieval.Allocate(sc, retrieval.AllocateConfig{
		DynamicLanguageAllocationEnabled: true,
	}, discardLogger())

	assert.Len(t, contexts, 4)
	assert.Equal(t, "トップ記事", contexts[0].Title)
	assert.Equal(t, "EN Article", contexts[1].Title)
	assert.Equal(t, "日本語記事", contexts[2].Title)
	assert.Equal(t, "Low Article", contexts[3].Title)
}

func TestAllocate_DynamicMode_NonReranked_InterleavesOriginalAndExpandedHits(t *testing.T) {
	origHits := make([]domain.SearchResult, 5)
	for i := range origHits {
		origHits[i] = domain.SearchResult{
			Chunk: domain.RagChunk{
				ID:        uuid.New(),
				Content:   fmt.Sprintf("Example Model 15 overview chunk %d", i),
				CreatedAt: time.Now(),
			},
			ArticleID: fmt.Sprintf("art-orig-%d", i),
			Title:     fmt.Sprintf("Example Model 15 Article %d", i),
			Score:     float32(2.0 / (60.0 + float64(i+1))),
			ScoreKind: domain.ScoreKindRRF,
		}
	}

	expHits := make([]retrieval.ContextItem, 10)
	for i := range expHits {
		expHits[i] = retrieval.ContextItem{
			ChunkID:   uuid.New(),
			ChunkText: fmt.Sprintf("Unrelated synthetic chunk %d", i),
			ArticleID: fmt.Sprintf("art-exp-%d", i),
			Title:     fmt.Sprintf("Unrelated Article %d", i),
			Score:     0.145 - float32(i)*0.001,
			ScoreKind: domain.ScoreKindRRF,
		}
	}

	sc := &retrieval.StageContext{
		RetrievalID:   "alloc-non-reranked-starvation",
		QuotaOriginal: 3,
		QuotaExpanded: 3,
		RerankApplied: false,
		HitsOriginal:  origHits,
		HitsExpanded:  expHits,
	}

	contexts := retrieval.Allocate(sc, retrieval.AllocateConfig{
		DynamicLanguageAllocationEnabled: true,
	}, discardLogger())

	require.Len(t, contexts, 6)
	assert.Equal(t, []string{
		"Example Model 15 Article 0",
		"Unrelated Article 0",
		"Example Model 15 Article 1",
		"Unrelated Article 1",
		"Example Model 15 Article 2",
		"Unrelated Article 2",
	}, []string{
		contexts[0].Title,
		contexts[1].Title,
		contexts[2].Title,
		contexts[3].Title,
		contexts[4].Title,
		contexts[5].Title,
	}, "non-reranked dynamic allocation must rank-interleave original and expanded hits rather than sorting across incompatible RRF scales")
}

func TestAllocate_DynamicMode_RespectsQuota(t *testing.T) {
	sc := &retrieval.StageContext{
		RetrievalID:   "test-2",
		QuotaOriginal: 1,
		QuotaExpanded: 1,
		HitsOriginal: []domain.SearchResult{
			makeSearchResult("Article 1", 0.99),
			makeSearchResult("Article 2", 0.80),
		},
		HitsExpanded: []retrieval.ContextItem{
			makeContextItem("Expanded 1", 0.90),
			makeContextItem("Expanded 2", 0.70),
		},
	}

	contexts := retrieval.Allocate(sc, retrieval.AllocateConfig{
		DynamicLanguageAllocationEnabled: true,
	}, discardLogger())

	// totalQuota = 1 + 1 = 2
	assert.Len(t, contexts, 2)
	assert.Equal(t, "Article 1", contexts[0].Title)
	assert.Equal(t, "Expanded 1", contexts[1].Title)
}

func TestAllocate_DynamicMode_DeduplicatesByChunkID(t *testing.T) {
	sharedID := uuid.MustParse("11111111-1111-1111-1111-111111111111")

	sc := &retrieval.StageContext{
		RetrievalID:   "test-3",
		QuotaOriginal: 5,
		QuotaExpanded: 5,
		HitsOriginal: []domain.SearchResult{
			{
				Chunk: domain.RagChunk{ID: sharedID, Content: "shared content", CreatedAt: time.Now()},
				Score: 0.90,
				Title: "Shared Article",
			},
		},
		HitsExpanded: []retrieval.ContextItem{
			{ChunkID: sharedID, Title: "Shared Article", Score: 0.85},
			{ChunkID: uuid.New(), Title: "Unique Article", Score: 0.80},
		},
	}

	contexts := retrieval.Allocate(sc, retrieval.AllocateConfig{
		DynamicLanguageAllocationEnabled: true,
	}, discardLogger())

	assert.Len(t, contexts, 2, "duplicate chunk should be removed")
}

func TestAllocate_LegacyMode_PrioritizesEnglish(t *testing.T) {
	sc := &retrieval.StageContext{
		RetrievalID:   "test-4",
		QuotaOriginal: 1,
		QuotaExpanded: 2,
		HitsOriginal: []domain.SearchResult{
			makeSearchResult("Original Article", 0.95),
		},
		HitsExpanded: []retrieval.ContextItem{
			makeContextItem("日本語記事", 0.90),
			makeContextItem("English Article", 0.85),
			makeContextItem("もう一つ", 0.80),
		},
	}

	contexts := retrieval.Allocate(sc, retrieval.AllocateConfig{
		DynamicLanguageAllocationEnabled: false,
	}, discardLogger())

	assert.Len(t, contexts, 3)
	assert.Equal(t, "Original Article", contexts[0].Title)
	// Legacy mode prioritizes English in expanded results
	assert.Equal(t, "English Article", contexts[1].Title)
	// Then fills remaining quota
	assert.Equal(t, "日本語記事", contexts[2].Title)
}

func TestAllocate_EmptyInputs(t *testing.T) {
	sc := &retrieval.StageContext{
		RetrievalID:   "test-5",
		QuotaOriginal: 5,
		QuotaExpanded: 5,
		HitsOriginal:  nil,
		HitsExpanded:  nil,
	}

	contexts := retrieval.Allocate(sc, retrieval.AllocateConfig{
		DynamicLanguageAllocationEnabled: true,
	}, discardLogger())

	assert.Empty(t, contexts)
}

func TestIsJapanese(t *testing.T) {
	tests := []struct {
		input    string
		expected bool
	}{
		{"English Title", false},
		{"日本語のタイトル", true},
		{"カタカナ", true},
		{"ひらがな", true},
		{"Mixed日本語Title", true},
		{"123 Numbers", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			assert.Equal(t, tt.expected, retrieval.IsJapanese(tt.input))
		})
	}
}

// Helpers

func makeSearchResult(title string, score float32) domain.SearchResult {
	return domain.SearchResult{
		Chunk: domain.RagChunk{
			ID:        uuid.New(),
			Content:   "content for " + title,
			CreatedAt: time.Now(),
		},
		Score: score,
		Title: title,
	}
}

func makeContextItem(title string, score float32) retrieval.ContextItem {
	return retrieval.ContextItem{
		ChunkID:   uuid.New(),
		ChunkText: "content for " + title,
		Title:     title,
		Score:     score,
	}
}

// TestAllocate_DynamicMode_KeepsBM25OnlyHitsDistinct pins the degraded-mode
// contract. When vector search yields nothing, every hit comes from BM25, and
// BM25 hits are article-level with no chunk id at all — search_indexer_client.go
// sets ChunkID: "" because Meilisearch indexes articles, not chunks. Keying
// dedupe on Chunk.ID alone therefore collapses the whole result set onto
// uuid.Nil, and the relevance gate downstream sees a single context, calls the
// retrieval insufficient, and Augur answers nothing at all. fuseHybridResults
// already keys on article id; this stage must not regress to a coarser one.
func TestAllocate_DynamicMode_KeepsBM25OnlyHitsDistinct(t *testing.T) {
	sc := &retrieval.StageContext{
		RetrievalID:   "bm25-degraded",
		QuotaOriginal: 10,
		QuotaExpanded: 10,
		HitsOriginal: []domain.SearchResult{
			{Chunk: domain.RagChunk{Content: "first"}, ArticleID: "art-1", Title: "Article 1", Score: 0.033},
			{Chunk: domain.RagChunk{Content: "second"}, ArticleID: "art-2", Title: "Article 2", Score: 0.022},
			{Chunk: domain.RagChunk{Content: "third"}, ArticleID: "art-3", Title: "Article 3", Score: 0.011},
		},
	}

	contexts := retrieval.Allocate(sc, retrieval.AllocateConfig{
		DynamicLanguageAllocationEnabled: true,
	}, discardLogger())

	assert.Len(t, contexts, 3,
		"BM25-only hits carry no chunk id and must stay distinct by article instead of collapsing onto uuid.Nil")
}

// TestAllocate_LegacyMode_KeepsBM25OnlyHitsDistinct is the same contract for
// the non-dynamic allocator, which shares the Chunk.ID-keyed dedupe.
func TestAllocate_LegacyMode_KeepsBM25OnlyHitsDistinct(t *testing.T) {
	sc := &retrieval.StageContext{
		RetrievalID:   "bm25-degraded-legacy",
		QuotaOriginal: 10,
		QuotaExpanded: 10,
		HitsOriginal: []domain.SearchResult{
			{Chunk: domain.RagChunk{Content: "first"}, ArticleID: "art-1", Title: "Article 1", Score: 0.033},
			{Chunk: domain.RagChunk{Content: "second"}, ArticleID: "art-2", Title: "Article 2", Score: 0.022},
		},
	}

	contexts := retrieval.Allocate(sc, retrieval.AllocateConfig{
		DynamicLanguageAllocationEnabled: false,
	}, discardLogger())

	assert.Len(t, contexts, 2,
		"BM25-only hits carry no chunk id and must stay distinct by article instead of collapsing onto uuid.Nil")
}

// TestAllocate_StillDeduplicatesRepeatedArticleWithoutChunkID guards the other
// direction: falling back to the article id must still collapse two hits that
// really are the same article.
func TestAllocate_StillDeduplicatesRepeatedArticleWithoutChunkID(t *testing.T) {
	sc := &retrieval.StageContext{
		RetrievalID:   "bm25-dupe",
		QuotaOriginal: 10,
		QuotaExpanded: 10,
		HitsOriginal: []domain.SearchResult{
			{Chunk: domain.RagChunk{Content: "first"}, ArticleID: "art-1", Title: "Article 1", Score: 0.033},
			{Chunk: domain.RagChunk{Content: "first again"}, ArticleID: "art-1", Title: "Article 1", Score: 0.022},
		},
	}

	contexts := retrieval.Allocate(sc, retrieval.AllocateConfig{
		DynamicLanguageAllocationEnabled: true,
	}, discardLogger())

	assert.Len(t, contexts, 1, "the same article without a chunk id is still a duplicate")
}

type testSearchResult struct {
	id      string
	title   string
	score   float32
	content string
}

type testContextItem struct {
	id    string
	title string
	score float32
}

func TestSelectContexts_DynamicAllocation(t *testing.T) {
	tests := []struct {
		name           string
		hitsOriginal   []testSearchResult
		hitsExpanded   []testContextItem
		totalQuota     int
		expectedTitles []string
	}{
		{
			name: "selects top N by score regardless of language",
			hitsOriginal: []testSearchResult{
				{title: "EN Article 1", score: 0.90, content: "content1"},
				{title: "日本語記事1", score: 0.85, content: "content2"},
			},
			hitsExpanded: []testContextItem{
				{title: "日本語記事2", score: 0.95},
				{title: "EN Article 2", score: 0.80},
				{title: "日本語記事3", score: 0.75},
			},
			totalQuota: 5,
			expectedTitles: []string{
				"日本語記事2",
				"EN Article 1",
				"日本語記事1",
				"EN Article 2",
				"日本語記事3",
			},
		},
		{
			name: "all Japanese when JA scores higher",
			hitsOriginal: []testSearchResult{
				{title: "日本語記事1", score: 0.99, content: "content1"},
				{title: "日本語記事2", score: 0.98, content: "content2"},
			},
			hitsExpanded: []testContextItem{
				{title: "日本語記事3", score: 0.97},
				{title: "EN Article", score: 0.50},
			},
			totalQuota:     3,
			expectedTitles: []string{"日本語記事1", "日本語記事2", "日本語記事3"},
		},
		{
			name: "all English when EN scores higher",
			hitsOriginal: []testSearchResult{
				{title: "EN Article 1", score: 0.99, content: "content1"},
			},
			hitsExpanded: []testContextItem{
				{title: "EN Article 2", score: 0.98},
				{title: "EN Article 3", score: 0.97},
				{title: "日本語記事", score: 0.40},
			},
			totalQuota:     3,
			expectedTitles: []string{"EN Article 1", "EN Article 2", "EN Article 3"},
		},
		{
			name: "deduplicates by ChunkID",
			hitsOriginal: []testSearchResult{
				{id: "11111111-1111-1111-1111-111111111111", title: "Same Article", score: 0.90, content: "content"},
			},
			hitsExpanded: []testContextItem{
				{id: "11111111-1111-1111-1111-111111111111", title: "Same Article", score: 0.85},
				{title: "Another Article", score: 0.80},
			},
			totalQuota:     2,
			expectedTitles: []string{"Same Article", "Another Article"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hitsOriginal := make([]domain.SearchResult, len(tt.hitsOriginal))
			for i, hit := range tt.hitsOriginal {
				id := uuid.New()
				if hit.id != "" {
					id = uuid.MustParse(hit.id)
				}
				hitsOriginal[i] = domain.SearchResult{
					Chunk: domain.RagChunk{
						ID:      id,
						Content: hit.content,
					},
					Score: hit.score,
					Title: hit.title,
				}
			}

			hitsExpanded := make([]retrieval.ContextItem, len(tt.hitsExpanded))
			for i, hit := range tt.hitsExpanded {
				id := uuid.New()
				if hit.id != "" {
					id = uuid.MustParse(hit.id)
				}
				hitsExpanded[i] = retrieval.ContextItem{
					ChunkID: id,
					Title:   hit.title,
					Score:   hit.score,
				}
			}

			contexts := retrieval.SelectContextsDynamic(hitsOriginal, hitsExpanded, tt.totalQuota, true)

			assert.Len(t, contexts, len(tt.expectedTitles), "wrong number of contexts")
			for i, expectedTitle := range tt.expectedTitles {
				assert.Equal(t, expectedTitle, contexts[i].Title, "wrong title at index %d", i)
			}
		})
	}
}

// articleHits returns count chunks per article, all of the first article's
// chunks ranked above the second's, and so on.
func articleHits(count int, articles ...string) []domain.SearchResult {
	var hits []domain.SearchResult
	for _, article := range articles {
		for i := range count {
			hits = append(hits, domain.SearchResult{
				Chunk:     domain.RagChunk{ID: uuid.New(), Content: fmt.Sprintf("%s-%d", article, i)},
				ArticleID: article,
				Title:     article,
				Score:     1 - float32(len(hits))/1000,
			})
		}
	}
	return hits
}

func contentsOf(contexts []retrieval.ContextItem) []string {
	contents := make([]string, len(contexts))
	for i, c := range contexts {
		contents[i] = c.ChunkText
	}
	return contents
}

func TestAllocate_ChunksOfOtherArticlesComeBeforeAThirdChunkOfOne(t *testing.T) {
	for _, reranked := range []bool{true, false} {
		contexts := retrieval.Allocate(&retrieval.StageContext{
			QuotaOriginal: 3,
			QuotaExpanded: 3,
			RerankApplied: reranked,
			HitsOriginal:  articleHits(6, "long", "second"),
			HitsExpanded: []retrieval.ContextItem{
				{ChunkID: uuid.New(), ChunkText: "third-0", ArticleID: "third", Score: 0.5},
			},
		}, retrieval.AllocateConfig{DynamicLanguageAllocationEnabled: true}, discardLogger())

		assert.ElementsMatch(t, []string{"long-0", "long-1", "second-0", "second-1", "third-0", "long-2"},
			contentsOf(contexts), "reranked=%v", reranked)
	}
}

func TestAllocate_OneArticleLosesNoChunk(t *testing.T) {
	for _, reranked := range []bool{true, false} {
		contexts := retrieval.Allocate(&retrieval.StageContext{
			QuotaOriginal: 5,
			QuotaExpanded: 5,
			RerankApplied: reranked,
			HitsOriginal:  articleHits(12, "only"),
		}, retrieval.AllocateConfig{DynamicLanguageAllocationEnabled: true}, discardLogger())

		assert.Equal(t, []string{
			"only-0", "only-1", "only-2", "only-3", "only-4", "only-5", "only-6", "only-7", "only-8", "only-9",
		}, contentsOf(contexts), "reranked=%v", reranked)
	}
}
