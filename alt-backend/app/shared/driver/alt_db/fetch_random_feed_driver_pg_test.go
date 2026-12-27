//go:build integration

package alt_db

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"alt/test_utils/pgtest"
	"alt/utils/logger"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchRandomFeed_PG_ReadsOneFeedInsteadOfAll(t *testing.T) {
	pool := pgtest.NewDB(t)
	ctx := context.Background()
	first := seedCooccurrenceFeed(t, pool, "first")
	_, err := pool.Exec(ctx, `
		INSERT INTO feeds (title, description, website_url, pub_date, feed_link_id)
		SELECT 'Feed ' || n, 'Description', 'https://feeds.example/many/' || n, now(), feed_link_id
		FROM feeds, generate_series(1, 20000) AS n WHERE feeds.id = $1`, first)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO feed_tags (feed_id, tag_name) SELECT id, 'tag' FROM feeds`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `ANALYZE`)
	require.NoError(t, err)

	assert.Less(t, blocksRead(t, pool, fetchRandomFeedQuery), 30)
}

func TestFetchRandomFeed_PG_ReachesEveryTaggedFeedAndNoOther(t *testing.T) {
	logger.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	pool := pgtest.NewDB(t)
	repo := &FeedRepository{pool: pool}

	feed, err := repo.FetchRandomFeed(context.Background())
	require.NoError(t, err)
	require.Nil(t, feed, "no feed is tagged yet")

	tagged := map[uuid.UUID]bool{}
	for range 6 {
		id := seedCooccurrenceFeed(t, pool, "tagged")
		seedCooccurrenceFeedTag(t, pool, uuid.New(), id, "one")
		seedCooccurrenceFeedTag(t, pool, uuid.New(), id, "two")
		tagged[id] = true
		seedCooccurrenceFeed(t, pool, "untagged")
	}

	seen := map[uuid.UUID]bool{}
	for range 3000 {
		feed, err := repo.FetchRandomFeed(context.Background())
		require.NoError(t, err)
		require.NotNil(t, feed, "a draw above the last feed has to wrap around to the first")
		seen[feed.ID] = true
	}
	assert.Equal(t, tagged, seen)
}
