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

	firstID, firstCreated, err := repo.SaveArticleForUser(ctx, sharedURL, "First Title", body, firstUser)
	require.NoError(t, err)
	require.True(t, firstCreated)

	secondID, secondCreated, err := repo.SaveArticleForUser(ctx, sharedURL, "Second Title", body, secondUser)
	require.NoError(t, err)
	require.True(t, secondCreated)
	require.NotEqual(t, firstID, secondID)

	var count int
	err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM pg_indexes WHERE tablename = 'articles' AND indexname = 'idx_articles_url'`).Scan(&count)
	require.NoError(t, err)
	require.Equal(t, 0, count)
}
