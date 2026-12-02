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

	perChunk := estimateTokens(chunkText)
	budget := perChunk * 10

	selected, _, truncated := selectArticleScopedContexts(contexts, articleID, 0, budget)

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

	selected, _, truncated := selectArticleScopedContexts(contexts, articleID, 0, 100000)

	require.Len(t, selected, 6)
	assert.False(t, truncated)
	for i := range 5 {
		assert.Equal(t, i, selected[i].ChunkOrdinal, "article chunks must be presented in document order")
	}
}

func TestArticleRankingQuery_DoesNotEmbedTheArticleEnvelope(t *testing.T) {
	envelope := "Regarding the article: Example Strait Liveblog [articleId: 00000000-0000-4000-8000-000000000053]\n\nQuestion:\n第12条は何を定めている？"
	intent := ParseQueryIntent(envelope)
	require.Equal(t, IntentArticleScoped, intent.IntentType)

	got := articleRankingQuery(RetrieveContextInput{Query: envelope}, intent)

	assert.Equal(t, "第12条は何を定めている？", got)
	assert.NotContains(t, got, "Example Strait Liveblog", "the title matches every chunk equally and drowns the question")
}

func TestArticleRankingQuery_CombinesQuestionWithResolvedQuery(t *testing.T) {
	intent := QueryIntent{IntentType: IntentArticleScoped, UserQuestion: "それは何条？"}

	got := articleRankingQuery(RetrieveContextInput{Query: "Example Strait treaty article about transit tolls"}, intent)

	assert.Contains(t, got, "それは何条？")
	assert.Contains(t, got, "Example Strait treaty article about transit tolls")
}
