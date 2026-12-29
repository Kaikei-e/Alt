//go:build integration

package alt_db

import (
	"testing"

	"alt/test_utils/pgtest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestFeedLinkSpellingPG(t *testing.T) {
	pool := pgtest.NewDB(t)
	repo := &FeedRepository{pool: pool}
	ctx := t.Context()

	ids := map[string]string{}
	for _, url := range []string{
		"https://example.com/old/",
		"https://example.com/new",
		"https://example.com/both",
		"https://example.com/both/",
		"https://example.com/rss?gl=JP&hl=ja",
		"https://example.com/rss",
		"https://example.com",
	} {
		var id uuid.UUID
		require.NoError(t, pool.QueryRow(ctx, "INSERT INTO feed_links (url) VALUES ($1) RETURNING id", url).Scan(&id))
		ids[url] = id.String()
	}

	for asked, stored := range map[string]string{
		"https://example.com/old":                          "https://example.com/old/",
		"https://example.com/old/?utm_source=x":            "https://example.com/old/",
		"https://example.com/new/":                         "https://example.com/new",
		"https://example.com/both":                         "https://example.com/both",
		"https://example.com/both/":                        "https://example.com/both/",
		"https://example.com/rss?hl=ja&utm_medium=x&gl=JP": "https://example.com/rss?gl=JP&hl=ja",
		"https://example.com/rss/":                         "https://example.com/rss",
		"https://example.com/":                             "https://example.com",
	} {
		got, err := repo.FetchFeedLinkIDByURL(ctx, asked)
		require.NoError(t, err)
		require.NotNil(t, got, "no row found for %s", asked)
		require.Equal(t, ids[stored], *got, "asked for %s", asked)
	}
	for _, asked := range []string{
		"https://example.com/rss?gl=US",
		"https://example.com/ne",
		"https://example.com/new/1",
		"http://example.com/new",
	} {
		got, err := repo.FetchFeedLinkIDByURL(ctx, asked)
		require.NoError(t, err)
		require.Nil(t, got, "asked for %s", asked)
	}

	_, err := pool.Exec(ctx, "INSERT INTO feed_link_availability (feed_link_id, is_active, consecutive_failures) VALUES ($1, false, 5)", ids["https://example.com/new"])
	require.NoError(t, err)
	require.NoError(t, repo.ResetFeedLinkFailures(ctx, "https://example.com/new/"))
	var active bool
	require.NoError(t, pool.QueryRow(ctx, "SELECT is_active FROM feed_link_availability WHERE feed_link_id = $1", ids["https://example.com/new"]).Scan(&active))
	require.True(t, active)
	require.Error(t, repo.ResetFeedLinkFailures(ctx, "https://example.com/unknown"))
}
