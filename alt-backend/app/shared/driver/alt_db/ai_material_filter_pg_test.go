//go:build integration

package alt_db

import (
	"testing"
	"time"

	"alt/domain"
	"alt/test_utils/pgtest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAIMaterialHostFilterPG_MatchesNormalizedHostsAndExcludesOthers(t *testing.T) {
	pool := pgtest.NewDB(t)
	ctx := t.Context()

	userID := uuid.New()
	feedID := seedCooccurrenceFeed(t, pool, "ai-filter")
	tagID := seedCooccurrenceFeedTag(t, pool, uuid.New(), feedID, "news")
	baseTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	feedAccepted := uuid.New()
	feedBlocked := uuid.New()
	_, err := pool.Exec(ctx, `
		INSERT INTO feeds (id, title, description, website_url, pub_date, created_at, updated_at, feed_link_id)
		SELECT v.id, v.title, 'desc', v.url, $3, $3, $3, (SELECT feed_link_id FROM feeds WHERE id = $4)
		FROM (VALUES
		  ($1::uuid, 'Accepted Feed', 'http://user:pass@Allowed.Example.COM:8080/item?a=1#frag'),
		  ($2::uuid, 'Blocked Feed', 'https://blocked.example.com/item')) v(id, title, url)`,
		feedAccepted, feedBlocked, baseTime, feedID)
	require.NoError(t, err)

	seedArticle := func(rawURL string, offsetMin int, withSummary bool) string {
		id := uuid.New()
		created := baseTime.Add(time.Duration(offsetMin) * time.Minute)
		_, err := pool.Exec(ctx, `
			INSERT INTO articles (id, title, content, url, user_id, feed_id, created_at)
			VALUES ($1, $2, 'body', $3, $4, $5, $6)`,
			id, rawURL, rawURL, userID, feedID, created)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `INSERT INTO article_tags (article_id, feed_tag_id) VALUES ($1, $2)`, id, tagID)
		require.NoError(t, err)
		if withSummary {
			_, err = pool.Exec(ctx, `
				INSERT INTO article_summaries (article_id, article_title, summary_japanese, user_id)
				VALUES ($1, 'title', 'summary', $2)`, id, userID)
			require.NoError(t, err)
		}
		return id.String()
	}

	acceptedHTTPS := seedArticle("https://allowed.example.com/1", 1, false)
	acceptedVariant := seedArticle("http://reader:secret@ALLOWED.EXAMPLE.COM:8443/2?x=1#top", 2, true)
	seedArticle("https://blocked.example.com/3", 3, false)
	seedArticle("https://blocked.example.com/4", 4, true)
	seedArticle("", 5, false)
	seedArticle("not-a-url", 6, false)

	allowed := []string{"allowed.example.com"}
	internalRepo := &InternalRepository{pool: pool}
	summaryRepo := &SummaryRepository{pool: pool}
	recapRepo := NewRecapRepository(pool)
	feedRepo := NewFeedRepository(pool)
	articleRepo := &ArticleRepository{pool: pool}
	tagRepo := &TagRepository{pool: pool}

	unsumm, _, _, err := internalRepo.ListUnsummarizedArticles(ctx, nil, "", 50, allowed)
	require.NoError(t, err)
	require.Len(t, unsumm, 1)
	assert.Equal(t, acceptedHTTPS, unsumm[0].ID)

	has, err := internalRepo.HasUnsummarizedArticles(ctx, allowed)
	require.NoError(t, err)
	assert.True(t, has)
	hasEmpty, err := internalRepo.HasUnsummarizedArticles(ctx, nil)
	require.NoError(t, err)
	assert.False(t, hasEmpty)

	// Remove tags from acceptedHTTPS and one blocked article to verify ListUntaggedArticles page + count.
	_, err = pool.Exec(ctx, `DELETE FROM article_tags`)
	require.NoError(t, err)
	untagged, _, _, total, err := internalRepo.ListUntaggedArticles(ctx, nil, "", 1, allowed)
	require.NoError(t, err)
	require.Len(t, untagged, 1)
	assert.Equal(t, acceptedVariant, untagged[0].ID)
	assert.Equal(t, int32(2), total)

	_, err = pool.Exec(ctx, `INSERT INTO article_tags (article_id, feed_tag_id) SELECT id, $1 FROM articles`, tagID)
	require.NoError(t, err)

	summaries, _, _, err := summaryRepo.FindArticlesWithSummaries(ctx, nil, "", 50, allowed)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, acceptedVariant, summaries[0].ArticleID)

	recapPage, err := recapRepo.FetchRecapArticles(ctx, domain.RecapArticlesQuery{
		From: baseTime.Add(-time.Hour), To: baseTime.Add(time.Hour), Page: 1, PageSize: 50,
	}, allowed)
	require.NoError(t, err)
	assert.Equal(t, 2, recapPage.Total)
	assert.Len(t, recapPage.Articles, 2)

	feedsPage, err := feedRepo.FetchFeedsInWindow(ctx, domain.FeedsInWindowQuery{
		From: baseTime.Add(-time.Minute), To: baseTime.Add(time.Minute), Page: 1, PageSize: 50,
	}, allowed)
	require.NoError(t, err)
	assert.Equal(t, 1, feedsPage.Total)
	require.Len(t, feedsPage.Feeds, 1)
	assert.Equal(t, feedAccepted.String(), feedsPage.Feeds[0].ID)

	recent, err := articleRepo.FetchRecentArticlesForAIMaterial(ctx, baseTime.Add(-time.Hour), 50, allowed)
	require.NoError(t, err)
	assert.Len(t, recent, 2)

	tagged, err := tagRepo.FetchArticlesByTagNameForAIMaterial(ctx, "news", &userID, nil, 50, allowed)
	require.NoError(t, err)
	assert.Len(t, tagged, 2)

	emptyTagged, err := tagRepo.FetchArticlesByTagNameForAIMaterial(ctx, "news", &userID, nil, 50, []string{})
	require.NoError(t, err)
	assert.Empty(t, emptyTagged)
}
