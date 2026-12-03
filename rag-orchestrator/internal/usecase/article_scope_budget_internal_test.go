package usecase

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSelectArticleScopedContexts_ReservesBudgetForGlobalSupplement(t *testing.T) {
	const articleID = "00000000-0000-4000-8000-000000000053"
	chunkText := strings.Repeat("Example liveblog paragraph. ", 20) // about 100 estimated tokens

	var contexts []ContextItem
	for i := range 20 {
		contexts = append(contexts, ContextItem{
			ChunkID:      uuid.New(),
			ChunkOrdinal: i,
			ChunkText:    chunkText,
			ArticleID:    articleID,
			Score:        float32(20-i) / 20,
		})
	}
	for i := range 2 {
		contexts = append(contexts, ContextItem{
			ChunkID:   uuid.New(),
			ChunkText: chunkText,
			ArticleID: "00000000-0000-4000-8000-0000000000a" + string(rune('0'+i)),
			Score:     0.9,
		})
	}

	perChunk := estimateContextTokens(contexts[0])
	budget := perChunk * 10

	selected, _, truncated := selectArticleScopedContexts(contexts, articleID, 0, budget, budget)

	var articleCount, generalCount int
	for _, c := range selected {
		if c.ArticleID == articleID {
			require.Zero(t, generalCount, "article chunks must precede global supplement hits")
			articleCount++
			continue
		}
		generalCount++
	}
	assert.True(t, truncated)
	assert.Equal(t, 2, generalCount, "global supplement hits need reserved budget when the article alone overflows it")
	assert.Equal(t, 8, articleCount)
	assert.Equal(t, 0, selected[0].ChunkOrdinal, "the most relevant article chunk must survive")
}

func TestSelectArticleScopedContexts_ArticleThatFitsKeepsEveryChunk(t *testing.T) {
	const articleID = "00000000-0000-4000-8000-000000000054"
	chunkText := strings.Repeat("Example short note. ", 10)

	var contexts []ContextItem
	for i := range 5 {
		contexts = append(contexts, ContextItem{ChunkID: uuid.New(), ChunkOrdinal: i, ChunkText: chunkText, ArticleID: articleID, Score: float32(i) / 5})
	}
	contexts = append(contexts, ContextItem{ChunkID: uuid.New(), ChunkText: chunkText, ArticleID: "00000000-0000-4000-8000-0000000000b0", Score: 0.9})

	selected, _, truncated := selectArticleScopedContexts(contexts, articleID, 0, 100000, 100000)

	require.Len(t, selected, 6)
	assert.False(t, truncated)
	for i := range 5 {
		assert.Equal(t, i, selected[i].ChunkOrdinal, "article chunks must be presented in document order")
	}
}

func TestArticleRankingTexts_DoesNotEmbedTheArticleEnvelope(t *testing.T) {
	envelope := "Regarding the article: Example Strait Liveblog [articleId: 00000000-0000-4000-8000-000000000053]\n\nQuestion:\n第12条は何を定めている？"
	intent := ParseQueryIntent(envelope)
	require.Equal(t, IntentArticleScoped, intent.IntentType)

	got := articleRankingTexts(RetrieveContextInput{Query: envelope}, intent)

	assert.Equal(t, []string{"第12条は何を定めている？"}, got)
	for _, text := range got {
		assert.NotContains(t, text, "Example Strait Liveblog", "the title matches every chunk equally and drowns the question")
	}
}

func TestArticleRankingTexts_RanksWithQuestionAndResolvedQuery(t *testing.T) {
	intent := QueryIntent{IntentType: IntentArticleScoped, UserQuestion: "それは何条？"}

	got := articleRankingTexts(RetrieveContextInput{Query: "Example Strait treaty article about transit tolls"}, intent)

	assert.Equal(t, []string{"それは何条？", "Example Strait treaty article about transit tolls"}, got)
}

func TestSelectArticleScopedContexts_CountsContextEnvelope(t *testing.T) {
	const articleID = "00000000-0000-4000-8000-000000000055"
	chunkText := strings.Repeat("Example liveblog paragraph. ", 20)
	title := strings.Repeat("例", 100)

	var contexts []ContextItem
	for i := range 10 {
		contexts = append(contexts, ContextItem{
			ChunkID:      uuid.New(),
			ChunkOrdinal: i,
			ChunkText:    chunkText,
			Title:        title,
			PublishedAt:  "2026-04-01T09:00:00Z",
			ArticleID:    articleID,
			Score:        float32(10-i) / 10,
		})
	}
	budget := estimateTokens(chunkText) * 10

	selected, estimated, truncated := selectArticleScopedContexts(contexts, articleID, 0, budget, budget)

	assert.True(t, truncated, "the per-chunk title and tag overhead must count against the budget")
	assert.Less(t, len(selected), 10)
	assert.LessOrEqual(t, estimated, budget)
}

func TestSelectArticleScopedContexts_ArticleContextBudgetCapsArticleChunks(t *testing.T) {
	const articleID = "00000000-0000-4000-8000-000000000056"
	chunkText := strings.Repeat("Example liveblog paragraph. ", 20)

	var contexts []ContextItem
	for i := range 30 {
		contexts = append(contexts, ContextItem{ChunkID: uuid.New(), ChunkOrdinal: i, ChunkText: chunkText, ArticleID: articleID, Score: float32(30-i) / 30})
	}
	contexts = append(contexts, ContextItem{ChunkID: uuid.New(), ChunkText: chunkText, ArticleID: "00000000-0000-4000-8000-0000000000c0", Score: 0.9})
	perChunk := estimateContextTokens(contexts[0])

	selected, _, truncated := selectArticleScopedContexts(contexts, articleID, 0, 100000, perChunk*8)

	var articleCount, generalCount int
	for _, c := range selected {
		if c.ArticleID == articleID {
			articleCount++
		} else {
			generalCount++
		}
	}
	assert.True(t, truncated)
	assert.Equal(t, 8, articleCount, "article chunks are capped by the article context budget, not the whole prompt budget")
	assert.Equal(t, 1, generalCount)
	assert.Equal(t, 0, selected[0].ChunkOrdinal)
}
