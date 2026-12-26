//go:build integration

package alt_db

import (
	"alt/test_utils/pgtest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestSaveArticleForUserPG_SecondReaderCanSaveSameURL(t *testing.T) {
	pool := pgtest.NewDB(t)
	repo := &ArticleRepository{pool: pool}
	ctx := t.Context()

	const sharedURL = "https://example.com/shared-article"
	body := strings.Repeat("content ", 20)
	firstUser := uuid.New()
	secondUser := uuid.New()

	require.NoError(t, lastError(repo.SaveArticleForUser(ctx, sharedURL, "First Title", body, firstUser)))
	require.NoError(t, lastError(repo.SaveArticleForUser(ctx, sharedURL, "Second Title", body, secondUser)))

	var owners []uuid.UUID
	err := pool.QueryRow(ctx, `SELECT array_agg(user_id) FROM articles WHERE url = $1`, sharedURL).Scan(&owners)
	require.NoError(t, err)
	require.ElementsMatch(t, []uuid.UUID{firstUser, secondUser}, owners)

	var count int
	err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM pg_indexes WHERE tablename = 'articles' AND indexname = 'idx_articles_url'`).Scan(&count)
	require.NoError(t, err)
	require.Equal(t, 0, count)
}

// lastError keeps only the error of a call that returns several values.
func lastError(results ...any) error {
	err, _ := results[len(results)-1].(error)
	return err
}
