package usecase

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildCitations must carry the ArticleID from the retrieval ContextItem into
// the usecase Citation so the handler can later infer kind=ARTICLE and emit a
// proper ref_id. Without this propagation the Augur RAG path was silently
// shipping kind=UNSPECIFIED, which the FE renders as a disabled span — the
// "Ask Augur で元記事が参照されずに回答される" regression this change fixes.
func TestBuildCitations_PropagatesArticleID(t *testing.T) {
	u := &answerWithRAGUsecase{logger: slog.Default()}

	chunkID := uuid.New()
	articleID := uuid.New().String()
	contexts := []ContextItem{
		{
			ChunkID:     chunkID,
			ChunkText:   "Some excerpt.",
			URL:         "https://example.test/post",
			Title:       "Title A",
			ArticleID:   articleID,
			PublishedAt: "2026-05-26T10:00:00Z",
		},
	}

	raw := []LLMCitation{{ChunkID: chunkID.String()}}
	out := u.buildCitations(contexts, raw)
	assert.Len(t, out, 1)
	assert.Equal(t, articleID, out[0].ArticleID)
	assert.Equal(t, "2026-05-26T10:00:00Z", out[0].PublishedAt)
}

// 1-based index lookups must also carry the ArticleID through. The LLM may
// emit "1", "2", "3" instead of full UUIDs to save tokens, and the citation
// path falls through to a slice index lookup — that path was the original
// drop point so the test pins it down explicitly.
func TestBuildCitations_PropagatesArticleID_ViaIndexLookup(t *testing.T) {
	u := &answerWithRAGUsecase{logger: slog.Default()}

	articleID := uuid.New().String()
	contexts := []ContextItem{
		{
			ChunkID:   uuid.New(),
			ChunkText: "x",
			Title:     "Indexed",
			ArticleID: articleID,
		},
	}
	raw := []LLMCitation{{ChunkID: "1"}}
	out := u.buildCitations(contexts, raw)
	assert.Len(t, out, 1)
	assert.Equal(t, articleID, out[0].ArticleID)
}

// Reproduces the production Augur mismatch: 9 chunks of
// a single article where the model cited [1, 2], [3], [4, 5], [7], [8], [9]
// inline plus an out-of-range [12], while omitting [9] from the JSON citations
// array (only 8 entries). Validate -> buildCitations must reconcile inline
// markers so [9] appears in the final citations, [12] is stripped cleanly from
// the answer text, chunk 1 is not duplicated when cited by UUID, and numbering
// is preserved.
func TestValidateAndBuildCitations_NineChunksSameArticle_ReconcilesOmittedAndOutOfRange(t *testing.T) {
	u := &answerWithRAGUsecase{logger: slog.Default()}
	validator := NewOutputValidator(0)

	articleID := uuid.New().String()
	const articleURL = "https://example.test/articles/synthetic-nine-chunk-report"
	const articleTitle = "Synthetic Nine-Chunk Report"
	const publishedAt = "2026-05-26T10:00:00Z"

	contexts := make([]ContextItem, 9)
	for i := 0; i < 9; i++ {
		contexts[i] = ContextItem{
			ChunkID:     uuid.New(),
			ChunkText:   fmt.Sprintf("Synthetic excerpt %d.", i+1),
			URL:         articleURL,
			Title:       articleTitle,
			ArticleID:   articleID,
			PublishedAt: publishedAt,
		}
	}

	// Model cites [1, 2], [3], [4, 5], [7], [8], [9] plus out-of-range [12],
	// but only emits 8 entries in citations (omitting chunk 9, citing chunk 1 by UUID).
	modelCitations := make([]LLMCitation, 0, 8)
	modelCitations = append(modelCitations, LLMCitation{
		ChunkID: contexts[0].ChunkID.String(),
		Reason:  "opening context",
	})
	for idx := 2; idx <= 8; idx++ {
		modelCitations = append(modelCitations, LLMCitation{
			ChunkID: fmt.Sprintf("%d", idx),
			Reason:  fmt.Sprintf("chunk %d", idx),
		})
	}

	payload := struct {
		Answer    string        `json:"answer"`
		Citations []LLMCitation `json:"citations"`
		Fallback  bool          `json:"fallback"`
		Reason    string        `json:"reason"`
	}{
		Answer:    "概要は前半に示されており[1, 2]、経緯[3]と要因[4, 5]が続く。さらに補足[7]、検証[8]、最終見解[9]があり、未検証の記述 [12]。",
		Citations: modelCitations,
		Fallback:  false,
		Reason:    "",
	}
	rawBytes, err := json.Marshal(payload)
	require.NoError(t, err)

	parsed, err := validator.Validate(string(rawBytes), contexts)
	require.NoError(t, err)

	assert.Equal(t,
		"概要は前半に示されており[1, 2]、経緯[3]と要因[4, 5]が続く。さらに補足[6]、検証[7]、最終見解[8]があり、未検証の記述。",
		parsed.Answer,
		"out-of-range [12] must be removed and the remaining markers numbered by citation position",
	)

	out := u.buildCitations(contexts, parsed.Citations)
	require.Len(t, out, 9, "all 9 chunks (1..8 from JSON + 9 reconciled from inline) must appear without duplicates")

	seen := make(map[string]struct{}, len(out))
	for _, cite := range out {
		assert.Equal(t, articleID, cite.ArticleID)
		assert.Equal(t, articleURL, cite.URL)
		assert.Equal(t, articleTitle, cite.Title)
		_, dup := seen[cite.ChunkID]
		assert.False(t, dup, "chunk %s must not be duplicated", cite.ChunkID)
		seen[cite.ChunkID] = struct{}{}
	}
	assert.Contains(t, seen, contexts[8].ChunkID.String(), "omitted chunk [9] must be present in built citations")
}
