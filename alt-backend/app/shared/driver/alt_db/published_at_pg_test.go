//go:build integration

package alt_db

import (
	"context"
	"testing"
	"time"

	"alt/domain"
	"alt/test_utils/pgtest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestArticleListsPG_PublishedAtIsTheSourceDate(t *testing.T) {
	saved := time.Date(2026, 3, 26, 12, 0, 0, 0, time.UTC)
	onArticle := time.Date(2026, 2, 3, 9, 30, 0, 0, time.UTC)
	onFeedItem := time.Date(2026, 1, 15, 6, 0, 0, 0, time.UTC)
	redated := saved.Add(40 * 24 * time.Hour)

	cases := []struct {
		name       string
		articleRow *time.Time
		feedItem   *time.Time
		want       time.Time
	}{
		{name: "date on the article row", articleRow: &onArticle, feedItem: &onFeedItem, want: onArticle},
		{name: "date only on the feed item", feedItem: &onFeedItem, want: onFeedItem},
		{name: "feed item re-dated after the save", feedItem: &redated},
		{name: "source gave no date", articleRow: &time.Time{}},
		{name: "no date anywhere"},
	}

	pool := pgtest.NewDB(t)
	ctx := t.Context()
	savedAt := func(i int) time.Time { return saved.Add(-time.Duration(i) * time.Minute) }
	addArticle := func(feedID *uuid.UUID, createdAt time.Time, publishedAt *time.Time) uuid.UUID {
		id := uuid.New()
		_, err := pool.Exec(ctx, `INSERT INTO articles (id, title, content, url, user_id, feed_id, created_at, published_at)
			VALUES ($1, 'title', 'body', $2, $3, $4, $5, $6)`,
			id, "https://example.com/articles/"+id.String(), uuid.New(), feedID, createdAt, publishedAt)
		require.NoError(t, err)
		return id
	}

	ids := make([]uuid.UUID, len(cases))
	for i, tc := range cases {
		var feedID *uuid.UUID
		if tc.feedItem != nil {
			id := seedCooccurrenceFeed(t, pool, "published-at")
			_, err := pool.Exec(ctx, `UPDATE feeds SET pub_date = $1 WHERE id = $2`, *tc.feedItem, id)
			require.NoError(t, err)
			feedID = &id
		}
		ids[i] = addArticle(feedID, savedAt(i), tc.articleRow)
	}
	addArticle(nil, saved.Add(-48*time.Hour), &onArticle)

	repo := &ArticleRepository{pool: pool}
	since := saved.Add(-time.Hour)
	reads := map[string]func(context.Context) ([]*domain.Article, error){
		"recent, no count limit": func(ctx context.Context) ([]*domain.Article, error) {
			return repo.FetchRecentArticles(ctx, since, 0, []string{"example.com"})
		},
		"recent, count limit": func(ctx context.Context) ([]*domain.Article, error) {
			return repo.FetchRecentArticles(ctx, since, 100, []string{"example.com"})
		},
		"by id": func(ctx context.Context) ([]*domain.Article, error) {
			return repo.FetchArticlesByIDs(ctx, ids)
		},
	}

	for readName, read := range reads {
		t.Run(readName, func(t *testing.T) {
			articles, err := read(t.Context())
			require.NoError(t, err)
			require.Len(t, articles, len(cases), "the window follows the save time")
			for i, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					require.Equal(t, ids[i], articles[i].ID, "the order follows the save time")
					assert.True(t, tc.want.Equal(articles[i].PublishedAt), "got %s, want %s", articles[i].PublishedAt, tc.want)
					assert.True(t, savedAt(i).Equal(articles[i].CreatedAt))
				})
			}
		})
	}
}
