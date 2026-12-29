//go:build integration

package metrics

import (
	"log/slog"
	"os"
	"testing"
	"time"

	"rag-orchestrator/internal/adapter/repository"
	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/infra"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCoverageSampler_QueryCoverageCountsCurrentAIMaterialRows(t *testing.T) {
	dsn := os.Getenv("RAG_TEST_DATABASE_URL")
	require.NotEmpty(t, dsn, "RAG_TEST_DATABASE_URL must name a throwaway rag-db")
	pool, err := infra.NewPostgresDB(t.Context(), dsn)
	require.NoError(t, err)
	defer pool.Close()

	ctx := t.Context()
	userID := uuid.New()
	now := time.Now().UTC()
	docRepo := repository.NewRagDocumentRepository(pool)
	aiRepo := repository.NewAIMaterialRepository(pool)

	chunker := "ai-mat-chunker-" + uuid.NewString()
	embedder := "ai-mat-embedder-" + uuid.NewString()

	seed := func(articleID, rawURL string) {
		t.Helper()
		docID := uuid.New()
		verID := uuid.New()
		_, err := docRepo.LockOrCreateDocument(ctx, &domain.RagDocument{
			ID:        docID,
			ArticleID: articleID,
			UserID:    &userID,
			CreatedAt: now,
			UpdatedAt: now,
		})
		require.NoError(t, err)
		require.NoError(t, docRepo.CreateVersion(ctx, &domain.RagDocumentVersion{
			ID:              verID,
			DocumentID:      docID,
			VersionNumber:   1,
			Title:           articleID,
			URL:             rawURL,
			SourceHash:      uuid.NewString(),
			ChunkerVersion:  chunker,
			EmbedderVersion: embedder,
			CreatedAt:       now,
		}))
		require.NoError(t, docRepo.UpdateCurrentVersion(ctx, docID, verID))
	}

	allowedHost := "allowed-" + uuid.NewString() + ".example.com"
	blockedHost := "blocked-" + uuid.NewString() + ".example.org"
	seed("art-a-"+uuid.NewString(), "https://"+allowedHost+"/post")
	seed("art-b-"+uuid.NewString(), "https://"+blockedHost+"/post")

	_, err = aiRepo.SyncAIMaterialHosts(ctx, []string{allowedHost})
	require.NoError(t, err)

	sampler := NewCoverageSampler(pool, time.Minute, chunker, embedder, slog.New(slog.DiscardHandler))
	rows, err := sampler.queryCoverage(ctx)
	require.NoError(t, err)

	var found *coverageRow
	for i := range rows {
		if rows[i].chunkerVersion == chunker && rows[i].embedderVersion == embedder {
			found = &rows[i]
			break
		}
	}
	require.NotNil(t, found)
	assert.Equal(t, int64(2), found.documents)
	assert.Equal(t, int64(1), found.aiMaterial)
}
