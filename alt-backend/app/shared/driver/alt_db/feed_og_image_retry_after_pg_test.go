//go:build integration

package alt_db

import (
	"testing"
	"time"

	"alt/test_utils/pgtest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The screen asks again after exactly this many seconds, and reads 0 as "there is no image".
func TestFetchFeedOgImageTargetsPG_RetryAfterNeverEndsBeforeTheCooldown(t *testing.T) {
	pool := pgtest.NewDB(t)
	repo := &FeedRepository{pool: pool}
	ctx := t.Context()

	var feedID string
	require.NoError(t, pool.QueryRow(ctx, `WITH link AS (
			INSERT INTO feed_links (url) VALUES ('https://example.com/feed') RETURNING id)
		INSERT INTO feeds (title, description, website_url, pub_date, feed_link_id)
		SELECT 'title', 'description', 'https://example.com/a', NOW(), id FROM link RETURNING id::text`).Scan(&feedID))

	for _, wait := range []string{"0.4 seconds", "10.4 seconds"} {
		var retryAt time.Time
		require.NoError(t, pool.QueryRow(ctx, `INSERT INTO feed_og_images (feed_id, state, attempts, retry_after)
			VALUES ($1::uuid, 'unavailable', 1, clock_timestamp() + $2::text::interval)
			ON CONFLICT (feed_id) DO UPDATE SET retry_after = EXCLUDED.retry_after
			RETURNING retry_after`, feedID, wait).Scan(&retryAt))

		targets, err := repo.FetchFeedOgImageTargets(ctx, []string{feedID})
		require.NoError(t, err)
		require.Len(t, targets, 1)

		var now time.Time
		require.NoError(t, pool.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now))
		askAgainAt := now.Add(time.Duration(targets[0].RetryAfterSeconds) * time.Second)
		assert.False(t, askAgainAt.Before(retryAt),
			"with %s left the answer was %d s, which ends %s too early", wait, targets[0].RetryAfterSeconds, retryAt.Sub(askAgainAt))
	}
}
