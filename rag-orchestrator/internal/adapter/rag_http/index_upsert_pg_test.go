//go:build integration

package rag_http_test

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"testing"
	"time"

	"rag-orchestrator/internal/adapter/repository"
	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/indextest"
	"rag-orchestrator/internal/infra"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ragDB needs RAG_TEST_DATABASE_URL: an empty, migrated rag-db that nothing else uses.
func ragDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("RAG_TEST_DATABASE_URL")
	require.NotEmpty(t, dsn, "RAG_TEST_DATABASE_URL must name a throwaway rag-db")
	pool, err := infra.NewPostgresDB(t.Context(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

func pgHandler(pool *pgxpool.Pool, tx domain.TransactionManager) func(*testing.T, string, int, int) int {
	handler := newIndexHandler(indextest.NewUsecase(repository.NewRagDocumentRepository(pool), repository.NewRagChunkRepository(pool),
		tx, &countingEncoder{}, slog.New(slog.DiscardHandler)))
	return func(t *testing.T, articleID string, text, at int) int {
		t.Helper()
		when := savedAt(at)
		return postText(t, handler, articleID, savedText(text), &when).Code
	}
}

func searchedText(t *testing.T, pool *pgxpool.Pool, articleID string) string {
	t.Helper()
	var text string
	var versions int
	require.NoError(t, pool.QueryRow(t.Context(), `
		SELECT c.content, (SELECT count(*) FROM rag_document_versions v WHERE v.document_id = d.id)
		FROM rag_documents d JOIN rag_chunks c ON c.version_id = d.current_version_id
		WHERE d.article_id = $1`, articleID).Scan(&text, &versions))
	require.Equal(t, 1, versions)
	return text
}

// heldTx keeps a finished write transaction open until it is told to commit.
type heldTx struct {
	domain.TransactionManager
	written chan struct{}
	commit  chan struct{}
}

func (h *heldTx) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	return h.TransactionManager.RunInTx(ctx, func(ctx context.Context) error {
		err := fn(ctx)
		close(h.written)
		<-h.commit
		return err
	})
}

func TestUpsertIndexPG_SecondDeliveryWaitsForTheFirst(t *testing.T) {
	pool := ragDB(t)
	tx := repository.NewPostgresTransactionManager(pool)
	const older, newer = 2, 3
	for _, tt := range []struct {
		name          string
		first, second int
		indexed       bool
	}{
		{"first deliveries, the older one waits", newer, older, false},
		{"first deliveries, the newer one waits", older, newer, false},
		{"indexed article, the older one waits", newer, older, true},
		{"indexed article, the newer one waits", older, newer, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			articleID := uuid.NewString()
			if tt.indexed {
				require.Equal(t, http.StatusOK, pgHandler(pool, tx)(t, articleID, 1, 1))
			}
			held := &heldTx{TransactionManager: tx, written: make(chan struct{}), commit: make(chan struct{})}
			first, second := make(chan int, 1), make(chan int, 1)
			go func() { first <- pgHandler(pool, held)(t, articleID, tt.first, tt.first) }()
			<-held.written
			go func() { second <- pgHandler(pool, tx)(t, articleID, tt.second, tt.second) }()
			require.Eventually(t, func() bool {
				var waiting bool
				err := pool.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
					WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting)
				return assert.NoError(t, err) && waiting
			}, 10*time.Second, 5*time.Millisecond, "the second delivery must wait for the first")
			close(held.commit)

			assert.Equal(t, http.StatusOK, <-first)
			assert.Equal(t, http.StatusOK, <-second)
			require.Equal(t, savedText(newer), searchedText(t, pool, articleID))
		})
	}
}

func TestUpsertIndexPG_ManyDeliveriesAtOnce(t *testing.T) {
	pool := ragDB(t)
	post := pgHandler(pool, repository.NewPostgresTransactionManager(pool))
	const saves = 6
	for range 20 {
		articleID := uuid.NewString()
		codes := make(chan int, saves)
		for save := 1; save <= saves; save++ {
			go func() { codes <- post(t, articleID, save, save) }()
		}
		for range saves {
			assert.Equal(t, http.StatusOK, <-codes)
		}
		require.Equal(t, savedText(saves), searchedText(t, pool, articleID))
	}
}

func TestUpsertIndexPG_StoresTheSaveTime(t *testing.T) {
	pool := ragDB(t)
	post := pgHandler(pool, repository.NewPostgresTransactionManager(pool))
	articleID := uuid.NewString()
	for _, step := range []struct{ text, at, want int }{
		{1, 1, 1},
		{1, 3, 1},
		{2, 2, 1},
		{2, 4, 2},
		{1, 3, 2},
	} {
		require.Equal(t, http.StatusOK, post(t, articleID, step.text, step.at))
		require.Equal(t, savedText(step.want), searchedText(t, pool, articleID), "after text %d saved at %d", step.text, step.at)
	}
}

// A version written by the release before this one has no save time.
func TestUpsertIndexPG_VersionWithoutSaveTime(t *testing.T) {
	pool := ragDB(t)
	post := pgHandler(pool, repository.NewPostgresTransactionManager(pool))
	articleID := uuid.NewString()
	require.Equal(t, http.StatusOK, post(t, articleID, 1, 1))
	_, err := pool.Exec(t.Context(), `UPDATE rag_document_versions v SET text_saved_at = NULL, created_at = $2
		FROM rag_documents d WHERE d.current_version_id = v.id AND d.article_id = $1`, articleID, savedAt(5))
	require.NoError(t, err)

	require.Equal(t, http.StatusOK, post(t, articleID, 2, 4))
	require.Equal(t, savedText(1), searchedText(t, pool, articleID))
	require.Equal(t, http.StatusOK, post(t, articleID, 1, 6))
	require.Equal(t, http.StatusOK, post(t, articleID, 2, 5))
	require.Equal(t, savedText(1), searchedText(t, pool, articleID))
	require.Equal(t, http.StatusOK, post(t, articleID, 2, 7))
	require.Equal(t, savedText(2), searchedText(t, pool, articleID))
}
