//go:build integration

package alt_db

import (
	"context"
	"sync"
	"testing"
	"time"

	"alt/domain"
	"alt/test_utils/pgtest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const day = 24 * time.Hour

type availabilityFixture struct {
	url          string
	active       bool
	unsubscribed bool
	// failedAgo is how long ago the link last failed. Zero leaves last_failure_at NULL.
	failedAgo time.Duration
}

func insertFeedLink(t *testing.T, pool *pgxpool.Pool, f availabilityFixture) {
	t.Helper()
	ctx := t.Context()
	id := uuid.New()

	_, err := pool.Exec(ctx, `INSERT INTO feed_links (id, url) VALUES ($1, $2)`, id, f.url)
	require.NoError(t, err)
	if !f.unsubscribed {
		_, err = pool.Exec(ctx, `INSERT INTO user_feed_subscriptions (user_id, feed_link_id) VALUES ($1, $2)`, uuid.New(), id)
		require.NoError(t, err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO feed_link_availability (feed_link_id, is_active, consecutive_failures, last_failure_at, last_failure_reason)
		VALUES ($1, $2, 5, NOW() - NULLIF($3::double precision, 0) * interval '1 second', '403 Forbidden')`,
		id, f.active, f.failedAgo.Seconds())
	require.NoError(t, err)
}

func letTimePass(t *testing.T, pool *pgxpool.Pool, d time.Duration) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `UPDATE feed_link_availability SET last_failure_at = last_failure_at - $1::double precision * interval '1 second'`, d.Seconds())
	require.NoError(t, err)
}

// claimAfterRestart uses a new repository, so nothing a process remembers can decide the answer.
func claimAfterRestart(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	links, err := (&FeedRepository{pool: pool}).ClaimDisabledFeedLinksForRetry(t.Context(), day)
	require.NoError(t, err)
	return urlsOf(links)
}

func pollable(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	links, err := (&FeedRepository{pool: pool}).FetchRSSFeedURLs(t.Context())
	require.NoError(t, err)
	return urlsOf(links)
}

func urlsOf(links []domain.FeedLink) []string {
	urls := make([]string, 0, len(links))
	for _, l := range links {
		urls = append(urls, l.URL)
	}
	return urls
}

func TestClaimDisabledFeedLinksForRetryPG_WhichLinksAreDue(t *testing.T) {
	const url = "https://stopped.example.com/feed.xml"
	tests := []struct {
		name string
		link availabilityFixture
		want []string
	}{
		{"disabled more than a day ago", availabilityFixture{url: url, failedAgo: 25 * time.Hour}, []string{url}},
		{"disabled for a year", availabilityFixture{url: url, failedAgo: 365 * day}, []string{url}},
		{"disabled with no recorded failure time", availabilityFixture{url: url}, []string{url}},
		{"disabled less than a day ago", availabilityFixture{url: url, failedAgo: 23 * time.Hour}, []string{}},
		{"active with old failures", availabilityFixture{url: url, active: true, failedAgo: 25 * time.Hour}, []string{}},
		{"nobody subscribes to it", availabilityFixture{url: url, unsubscribed: true, failedAgo: 25 * time.Hour}, []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := pgtest.NewDB(t)
			insertFeedLink(t, pool, tt.link)
			assert.Equal(t, tt.want, claimAfterRestart(t, pool))
		})
	}
}

func TestClaimDisabledFeedLinksForRetryPG_OneClaimPerDayUntilTheFeedAnswers(t *testing.T) {
	const stopped, healthy = "https://stopped.example.com/feed.xml", "https://healthy.example.com/feed.xml"
	pool := pgtest.NewDB(t)
	repo := &FeedRepository{pool: pool}
	insertFeedLink(t, pool, availabilityFixture{url: healthy, active: true, failedAgo: 25 * time.Hour})
	insertFeedLink(t, pool, availabilityFixture{url: stopped, failedAgo: 14 * day})

	require.Equal(t, []string{stopped}, claimAfterRestart(t, pool))
	assert.Empty(t, claimAfterRestart(t, pool), "a harvester that died before recording a result must not ask again")
	assert.Equal(t, []string{healthy}, pollable(t, pool))

	_, _, err := repo.RecordFeedLinkFailure(t.Context(), stopped, "404 Not Found", 5)
	require.NoError(t, err)
	letTimePass(t, pool, 23*time.Hour)
	assert.Empty(t, claimAfterRestart(t, pool), "a failed retry waits for the next day")
	letTimePass(t, pool, 2*time.Hour)
	require.Equal(t, []string{stopped}, claimAfterRestart(t, pool))

	require.NoError(t, repo.ResetFeedLinkFailures(t.Context(), stopped))
	letTimePass(t, pool, 2*day)
	assert.Empty(t, claimAfterRestart(t, pool))
	assert.ElementsMatch(t, []string{healthy, stopped}, pollable(t, pool))
}

// The deployed table lacks the UNIQUE (url) that the migrations declare, and holds duplicate rows.
func TestClaimDisabledFeedLinksForRetryPG_DuplicateURLIsClaimedOnce(t *testing.T) {
	const url = "https://twice.example.com/feed.xml"
	pool := pgtest.NewDB(t)
	_, err := pool.Exec(t.Context(), `ALTER TABLE feed_links DROP CONSTRAINT feed_links_url_key`)
	require.NoError(t, err)
	insertFeedLink(t, pool, availabilityFixture{url: url, failedAgo: 2 * day})
	insertFeedLink(t, pool, availabilityFixture{url: url, failedAgo: 2 * day})

	assert.Equal(t, []string{url}, claimAfterRestart(t, pool))
	assert.Empty(t, claimAfterRestart(t, pool))
}

func TestClaimDisabledFeedLinksForRetryPG_ConcurrentClaimsShareNoLink(t *testing.T) {
	const url = "https://stopped.example.com/feed.xml"
	pool := pgtest.NewDB(t)
	insertFeedLink(t, pool, availabilityFixture{url: url, failedAgo: 2 * day})

	var wg sync.WaitGroup
	results := make([][]domain.FeedLink, 4)
	errs := make([]error, len(results))
	for i := range results {
		wg.Go(func() {
			results[i], errs[i] = (&FeedRepository{pool: pool}).ClaimDisabledFeedLinksForRetry(context.Background(), day)
		})
	}
	wg.Wait()

	var claimed []string
	for i := range results {
		require.NoError(t, errs[i])
		claimed = append(claimed, urlsOf(results[i])...)
	}
	assert.Equal(t, []string{url}, claimed)
}
