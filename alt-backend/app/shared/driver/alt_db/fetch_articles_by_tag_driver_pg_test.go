//go:build integration

package alt_db

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"alt/domain"
	"alt/test_utils/pgtest"
	"alt/utils/logger"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedOldTag gives one reader 30,000 articles, with the tag on the 2,000 oldest only.
func seedOldTag(t *testing.T, pool *pgxpool.Pool) (feedTagID, userID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	feedID := seedCooccurrenceFeed(t, pool, "old-tag")
	feedTagID = seedCooccurrenceFeedTag(t, pool, uuid.New(), feedID, "old-tag")
	userID = uuid.New()

	_, err := pool.Exec(ctx, `
		INSERT INTO articles (title, content, url, feed_id, user_id, created_at)
		SELECT 'Article ' || n, 'Body', 'https://articles.example/' || n, $1, $2,
		       TIMESTAMP '2026-01-01' + n * INTERVAL '1 minute'
		FROM generate_series(1, 30000) AS n`, feedID, userID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		INSERT INTO article_tags (article_id, feed_tag_id)
		SELECT id, $1 FROM articles ORDER BY created_at LIMIT 2000`, feedTagID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `ANALYZE`)
	require.NoError(t, err)
	return feedTagID, userID
}

func blocksRead(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var raw string
	require.NoError(t, pool.QueryRow(context.Background(), "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+query, args...).Scan(&raw))
	var plans []struct {
		Plan struct {
			Hit  int `json:"Shared Hit Blocks"`
			Read int `json:"Shared Read Blocks"`
		}
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &plans))
	require.Len(t, plans, 1)
	return plans[0].Plan.Hit + plans[0].Plan.Read
}

func TestFetchArticlesByTag_PG_DoesNotWalkUntaggedArticles(t *testing.T) {
	pool := pgtest.NewDB(t)
	feedTagID, userID := seedOldTag(t, pool)
	cursor := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := map[string]struct {
		query string
		args  []any
	}{
		"tag id":              {fetchArticlesByTagFirstPageWithUserQuery, []any{feedTagID, userID, 20}},
		"tag id, next page":   {fetchArticlesByTagPaginatedWithUserQuery, []any{feedTagID, userID, cursor, 20}},
		"tag name":            {fetchArticlesByTagNameFirstPageWithUserQuery, []any{"old-tag", userID, 20}},
		"tag name, next page": {fetchArticlesByTagNamePaginatedWithUserQuery, []any{"old-tag", userID, cursor, 20}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Less(t, blocksRead(t, pool, tt.query, tt.args...), 15000)
		})
	}
}

func TestFetchArticlesByTag_PG_ReturnsEachTaggedArticleNewestFirst(t *testing.T) {
	pool := pgtest.NewDB(t)
	ctx := context.Background()
	logger.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	repo := &TagRepository{pool: pool}
	reader, other := uuid.New(), uuid.New()

	feedA := seedCooccurrenceFeed(t, pool, "a")
	feedB := seedCooccurrenceFeed(t, pool, "b")
	tagA := seedCooccurrenceFeedTag(t, pool, uuid.New(), feedA, "shared")
	tagB := seedCooccurrenceFeedTag(t, pool, uuid.New(), feedB, "shared")

	day := func(n int) time.Time { return time.Date(2026, 5, n, 0, 0, 0, 0, time.UTC) }
	seed := func(feed, owner uuid.UUID, created time.Time, tags ...uuid.UUID) string {
		id := seedTaggedArticle(t, pool, feed, owner, "tagged", tags...)
		_, err := pool.Exec(ctx, `UPDATE articles SET created_at = $2 WHERE id = $1`, id, created)
		require.NoError(t, err)
		return id.String()
	}
	newest := seed(feedA, reader, day(9), tagA)
	twice := seed(feedA, reader, day(8), tagA, tagB)
	tieOne := seed(feedB, reader, day(7), tagB)
	tieTwo := seed(feedB, reader, day(7), tagB)
	oldest := seed(feedA, reader, day(6), tagA)
	deleted := seed(feedA, reader, day(9), tagA)
	seed(feedA, other, day(9), tagA)
	seed(feedA, reader, day(9))
	_, err := pool.Exec(ctx, `UPDATE articles SET deleted_at = now() WHERE id = $1`, deleted)
	require.NoError(t, err)
	tieHigh, tieLow := max(tieOne, tieTwo), min(tieOne, tieTwo)

	ids := func(articles []*domain.TagTrailArticle, err error) []string {
		t.Helper()
		require.NoError(t, err)
		out := make([]string, 0, len(articles))
		for _, a := range articles {
			out = append(out, a.ID)
		}
		return out
	}
	cursor := day(8)

	assert.Equal(t, []string{newest, twice, tieHigh, tieLow, oldest}, ids(repo.FetchArticlesByTagNameForUser(ctx, "shared", &reader, nil, 20)))
	assert.Equal(t, []string{newest, twice}, ids(repo.FetchArticlesByTagNameForUser(ctx, "shared", &reader, nil, 2)))
	assert.Equal(t, []string{tieHigh, tieLow, oldest}, ids(repo.FetchArticlesByTagNameForUser(ctx, "shared", &reader, &cursor, 20)))
	assert.Equal(t, []string{newest, twice, oldest}, ids(repo.FetchArticlesByTagForUser(ctx, tagA.String(), &reader, nil, 20)))
	assert.Equal(t, []string{oldest}, ids(repo.FetchArticlesByTagForUser(ctx, tagA.String(), &reader, &cursor, 20)))
}
