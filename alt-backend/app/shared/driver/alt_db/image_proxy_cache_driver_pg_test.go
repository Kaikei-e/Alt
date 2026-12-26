//go:build integration

package alt_db

import (
	"testing"
	"time"

	"alt/domain"
	"alt/test_utils/pgtest"
	"alt/utils/image_proxy"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const imageRetention = 7 * 24 * time.Hour

func saveImage(t *testing.T, repo *ImageRepository, url, body string) {
	t.Helper()
	require.NoError(t, repo.SaveImageProxyCache(t.Context(), &domain.ImageProxyCacheEntry{
		URLHash: image_proxy.URLHash(url), OriginalURL: url, Data: []byte(body), ContentType: "image/jpeg",
		Width: 8, Height: 8, SizeBytes: len(body), ETag: body, ExpiresAt: time.Now().Add(imageRetention),
	}))
}

// ageImage moves a stored row into the past, as if it had been saved that long ago.
func ageImage(t *testing.T, pool *pgxpool.Pool, url string, age time.Duration) {
	t.Helper()
	tag, err := pool.Exec(t.Context(), `UPDATE image_proxy_cache
		SET created_at = created_at - $1::interval, expires_at = expires_at - $1::interval
		WHERE original_url = $2`, age, url)
	require.NoError(t, err)
	require.EqualValues(t, 1, tag.RowsAffected())
}

func TestSaveImageProxyCachePG_RetentionCountsFromTheLatestAcquisition(t *testing.T) {
	pool := pgtest.NewDB(t)
	repo := &ImageRepository{pool: pool}
	reacquired, abandoned := "https://images.example.com/again.png", "https://images.example.com/once.png"
	saveImage(t, repo, reacquired, "first")
	saveImage(t, repo, abandoned, "first")
	ageImage(t, pool, reacquired, imageRetention+time.Hour)
	ageImage(t, pool, abandoned, imageRetention+time.Hour)

	saveImage(t, repo, reacquired, "second")
	purged, err := repo.CleanupImageProxyCacheOlderThan(t.Context(), imageRetention)
	require.NoError(t, err)

	assert.EqualValues(t, 1, purged, "only the image nobody acquired again is past its window")
	entry, err := repo.GetImageProxyCache(t.Context(), image_proxy.URLHash(reacquired))
	require.NoError(t, err)
	require.NotNil(t, entry, "the bytes just acquired are kept")
	assert.Equal(t, "second", string(entry.Data))

	ageImage(t, pool, reacquired, imageRetention+time.Hour)
	purged, err = repo.CleanupImageProxyCacheOlderThan(t.Context(), imageRetention)
	require.NoError(t, err)
	assert.EqualValues(t, 1, purged, "acquiring again restarts the window, it does not remove it")
}

func TestFetchUnwarmedOgImageURLsPG_ListsImagesOfLiveFeedsWithNoLiveCopy(t *testing.T) {
	pool := pgtest.NewDB(t)
	repo := &ImageRepository{pool: pool}
	var feedLink string
	require.NoError(t, pool.QueryRow(t.Context(),
		`INSERT INTO feed_links (url) VALUES ('https://example.com/feed') RETURNING id`).Scan(&feedLink))
	addFeed := func(page, image string, age time.Duration) {
		_, err := pool.Exec(t.Context(), `INSERT INTO feeds
			(title, description, website_url, pub_date, created_at, updated_at, og_image_url, feed_link_id)
			VALUES ('t', 'd', $1, now(), now(), now() - $2::interval, $3, $4)`, page, age, image, feedLink)
		require.NoError(t, err)
	}
	const host = "https://images.example.com/"
	addFeed("https://example.com/1", host+"new.png", 0)
	addFeed("https://example.com/2", host+"new.png", 0)
	addFeed("https://example.com/3", host+"cached.png", 0)
	addFeed("https://example.com/4", host+"expired.png", 0)
	addFeed("https://example.com/5", host+"left-the-feed.png", 3*time.Hour)
	addFeed("https://example.com/6", "", 0)
	saveImage(t, repo, host+"cached.png", "a")
	saveImage(t, repo, host+"expired.png", "b")
	ageImage(t, pool, host+"expired.png", imageRetention+time.Hour)

	got, err := repo.FetchUnwarmedOgImageURLs(t.Context(), 10)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{host + "new.png", host + "expired.png"}, got)

	got, err = repo.FetchUnwarmedOgImageURLs(t.Context(), 1)
	require.NoError(t, err)
	assert.Len(t, got, 1)
}

func TestFetchUnwarmedOgImageURLsPG_SkipsImagesOnlyOnFeedsPastDisplayWindow(t *testing.T) {
	pool := pgtest.NewDB(t)
	repo := &ImageRepository{pool: pool}
	var feedLink string
	require.NoError(t, pool.QueryRow(t.Context(),
		`INSERT INTO feed_links (url) VALUES ('https://example.com/feed') RETURNING id`).Scan(&feedLink))
	addFeed := func(page, image string, createdAge time.Duration) {
		_, err := pool.Exec(t.Context(), `INSERT INTO feeds
			(title, description, website_url, pub_date, created_at, updated_at, og_image_url, feed_link_id)
			VALUES ('t', 'd', $1, now(), now() - $2::interval, now(), $3, $4)`, page, createdAge, image, feedLink)
		require.NoError(t, err)
	}
	const host = "https://images.example.com/"
	addFeed("https://example.com/old", host+"old-only.png", 8*24*time.Hour)
	addFeed("https://example.com/shared-old", host+"shared.png", 8*24*time.Hour)
	addFeed("https://example.com/shared-new", host+"shared.png", 24*time.Hour)
	addFeed("https://example.com/recent", host+"recent.png", 6*24*time.Hour)

	got, err := repo.FetchUnwarmedOgImageURLs(t.Context(), 10)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{host + "shared.png", host + "recent.png"}, got)
}
