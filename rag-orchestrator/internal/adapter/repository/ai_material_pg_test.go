//go:build integration

package repository_test

import (
	"context"
	"os"
	"testing"
	"time"

	"rag-orchestrator/internal/adapter/repository"
	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/infra"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openRAGTestDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("RAG_TEST_DATABASE_URL")
	require.NotEmpty(t, dsn, "RAG_TEST_DATABASE_URL must name a throwaway rag-db")
	pool, err := infra.NewPostgresDB(t.Context(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

func testVector(seed float32) pgvector.Vector {
	vec := make([]float32, domain.EmbeddingDimension)
	vec[0] = seed
	return pgvector.NewVector(vec)
}

func seedDocument(t *testing.T, pool *pgxpool.Pool, userID uuid.UUID, articleID, rawURL, content string, vecSeed float32) {
	t.Helper()
	ctx := t.Context()
	docID := uuid.New()
	verID := uuid.New()
	now := time.Now().UTC()

	docRepo := repository.NewRagDocumentRepository(pool)
	chunkRepo := repository.NewRagChunkRepository(pool)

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
		ChunkerVersion:  "v1",
		EmbedderVersion: "v1",
		CreatedAt:       now,
	}))
	require.NoError(t, docRepo.UpdateCurrentVersion(ctx, docID, verID))
	require.NoError(t, chunkRepo.BulkInsertChunks(ctx, []domain.RagChunk{{
		ID:        uuid.New(),
		VersionID: verID,
		Ordinal:   0,
		Content:   content,
		Embedding: testVector(vecSeed),
		CreatedAt: now,
	}}))
}

func TestAIMaterial_SyncSearchAndGetByArticleID(t *testing.T) {
	pool := openRAGTestDB(t)
	ctx := context.Background()
	userID := uuid.New()

	allowedID := "art-allowed-" + uuid.NewString()
	blockedID := "art-blocked-" + uuid.NewString()
	noHostID := "art-nohost-" + uuid.NewString()
	emptyURLID := "art-empty-" + uuid.NewString()

	seedDocument(t, pool, userID, allowedID, "https://user:pass@ALLOWED.EXAMPLE.COM:8443/path?a=1#frag", "allowed text", 1.0)
	seedDocument(t, pool, userID, blockedID, "https://blocked.example.org/story", "blocked text", 1.0)
	seedDocument(t, pool, userID, noHostID, "not-a-url", "no host text", 1.0)
	seedDocument(t, pool, userID, emptyURLID, "", "empty url text", 1.0)

	aiRepo := repository.NewAIMaterialRepository(pool)
	chunkRepo := repository.NewRagChunkRepository(pool)
	docRepo := repository.NewRagDocumentRepository(pool)

	changed, err := aiRepo.SyncAIMaterialHosts(ctx, []string{"allowed.example.com"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), changed)

	changedAgain, err := aiRepo.SyncAIMaterialHosts(ctx, []string{"allowed.example.com"})
	require.NoError(t, err)
	assert.Equal(t, int64(0), changedAgain)

	allowedMap, err := aiRepo.FilterAIMaterialArticleIDs(ctx, []string{allowedID, blockedID, noHostID, emptyURLID}, userID)
	require.NoError(t, err)
	assert.Equal(t, map[string]bool{allowedID: true}, allowedMap)

	qvec := testVector(1.0).Slice()
	hits, err := chunkRepo.Search(ctx, qvec, 20, userID)
	require.NoError(t, err)
	var hitIDs []string
	for _, h := range hits {
		hitIDs = append(hitIDs, h.ArticleID)
	}
	assert.Equal(t, []string{allowedID}, hitIDs)

	scopedOpened, err := chunkRepo.SearchWithinArticles(ctx, qvec, []string{allowedID, blockedID, noHostID}, 20, userID, blockedID)
	require.NoError(t, err)
	var openedIDs []string
	for _, h := range scopedOpened {
		openedIDs = append(openedIDs, h.ArticleID)
	}
	assert.ElementsMatch(t, []string{allowedID, blockedID}, openedIDs)

	scopedNoOpened, err := chunkRepo.SearchWithinArticles(ctx, qvec, []string{allowedID, blockedID}, 20, userID, "")
	require.NoError(t, err)
	var noOpenedIDs []string
	for _, h := range scopedNoOpened {
		noOpenedIDs = append(noOpenedIDs, h.ArticleID)
	}
	assert.Equal(t, []string{allowedID}, noOpenedIDs)

	doc, err := docRepo.GetByArticleID(ctx, blockedID)
	require.NoError(t, err)
	require.NotNil(t, doc)
	assert.Equal(t, blockedID, doc.ArticleID)

	flipped, err := aiRepo.SyncAIMaterialHosts(ctx, []string{"blocked.example.org"})
	require.NoError(t, err)
	assert.Equal(t, int64(2), flipped)

	allowedAfter, err := aiRepo.FilterAIMaterialArticleIDs(ctx, []string{allowedID, blockedID}, userID)
	require.NoError(t, err)
	assert.Equal(t, map[string]bool{blockedID: true}, allowedAfter)
}
