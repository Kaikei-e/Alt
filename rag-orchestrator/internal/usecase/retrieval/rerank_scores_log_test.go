package retrieval_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"rag-orchestrator/internal/usecase/retrieval"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRerank_LogsTheScoresTheAnswerIsJudgedBy(t *testing.T) {
	var buf bytes.Buffer
	sc := &retrieval.StageContext{RetrievalID: "rerank-scores", Query: "why did this happen", HitsOriginal: hitsWithScores(5)}

	retrieval.Rerank(context.Background(), sc, &capturingReranker{}, retrieval.RerankConfig{
		Enabled: true, TopK: 5, MaxCandidates: 40, Timeout: time.Second,
	}, captureLogger(&buf))

	rec := findRecord(logRecords(t, &buf), "reranking_completed")
	require.NotNil(t, rec)
	scores, ok := rec["top_scores"].([]any)
	require.True(t, ok, "no scores in the record: %v", rec)
	require.Len(t, scores, 3)
	for i, want := range []float64{1.0, 0.9, 0.8} {
		assert.InDelta(t, want, scores[i], 1e-6)
	}
}
