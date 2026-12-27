//go:build integration

package internal_article_gateway

import (
	"context"
	"testing"
	"time"

	"alt/dataplane/port/internal_article_port"
	"alt/shared/driver/alt_db"
	"alt/test_utils/pgtest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func addFeedItem(t *testing.T, pool *pgxpool.Pool, feedLinkID uuid.UUID, pubDate time.Time) uuid.UUID {
	t.Helper()
	id := uuid.New()
	_, err := pool.Exec(t.Context(), `INSERT INTO feeds (id, title, description, website_url, pub_date, feed_link_id)
		VALUES ($1, 'item', '', $2, $3, $4)`, id, "https://example.com/items/"+id.String(), pubDate, feedLinkID)
	require.NoError(t, err)
	return id
}

func TestArticleReadsPG_PublishedAtIsTheSourceDate(t *testing.T) {
	saved := time.Date(2026, 3, 26, 12, 0, 0, 0, time.UTC)
	onArticle := time.Date(2026, 2, 3, 9, 30, 0, 0, time.UTC)
	onFeedItem := time.Date(2026, 1, 15, 6, 0, 0, 0, time.UTC)
	redated := saved.Add(40 * 24 * time.Hour)

	cases := []struct {
		name       string
		articleRow *time.Time
		feedItem   *time.Time
		want       *time.Time
	}{
		{name: "date on the article row", articleRow: &onArticle, want: &onArticle},
		{name: "date only on the feed item it was saved from", feedItem: &onFeedItem, want: &onFeedItem},
		{name: "article row wins over the feed item", articleRow: &onArticle, feedItem: &onFeedItem, want: &onArticle},
		{name: "article row says the feed gave no date", articleRow: &time.Time{}, feedItem: &onFeedItem},
		{name: "feed item has no date", feedItem: &time.Time{}},
		{name: "feed item was given a later date after the save", feedItem: &redated},
		{name: "no date anywhere"},
	}

	pool := pgtest.NewDB(t)
	feedLinkID := uuid.New()
	_, err := pool.Exec(t.Context(), `INSERT INTO feed_links (id, url) VALUES ($1, 'https://example.com/feed.xml')`, feedLinkID)
	require.NoError(t, err)

	ids := make([]string, len(cases))
	for i, tc := range cases {
		var feedID *uuid.UUID
		if tc.feedItem != nil {
			id := addFeedItem(t, pool, feedLinkID, *tc.feedItem)
			feedID = &id
		}
		id := uuid.New()
		_, err := pool.Exec(t.Context(), `INSERT INTO articles (id, title, content, url, user_id, feed_id, created_at, published_at)
			VALUES ($1, 'title', 'body', $2, $3, $4, $5, $6)`,
			id, "https://example.com/articles/"+id.String(), uuid.New(), feedID, saved, tc.articleRow)
		require.NoError(t, err)
		ids[i] = id.String()
	}

	g := NewArticleCatalogGateway(alt_db.NewAltDBRepositoryWithPool(pool))
	before, after := saved.Add(-time.Hour), saved.Add(time.Hour)
	page := func(articles []*internal_article_port.ArticleWithTags, _ *time.Time, _ string, err error) ([]*internal_article_port.ArticleWithTags, error) {
		return articles, err
	}
	reads := map[string]func(context.Context) ([]*internal_article_port.ArticleWithTags, error){
		"backfill first page": func(ctx context.Context) ([]*internal_article_port.ArticleWithTags, error) {
			return page(g.ListArticlesWithTags(ctx, nil, "", 100))
		},
		"backfill next page": func(ctx context.Context) ([]*internal_article_port.ArticleWithTags, error) {
			return page(g.ListArticlesWithTags(ctx, &after, uuid.Nil.String(), 100))
		},
		"incremental first page": func(ctx context.Context) ([]*internal_article_port.ArticleWithTags, error) {
			return page(g.ListArticlesWithTagsForward(ctx, &before, nil, "", 100))
		},
		"incremental next page": func(ctx context.Context) ([]*internal_article_port.ArticleWithTags, error) {
			return page(g.ListArticlesWithTagsForward(ctx, &before, &before, uuid.Nil.String(), 100))
		},
		"single article": func(ctx context.Context) ([]*internal_article_port.ArticleWithTags, error) {
			articles := make([]*internal_article_port.ArticleWithTags, 0, len(ids))
			for _, id := range ids {
				article, err := g.GetArticleByID(ctx, id)
				if err != nil {
					return nil, err
				}
				articles = append(articles, article)
			}
			return articles, nil
		},
		"article content": func(ctx context.Context) ([]*internal_article_port.ArticleWithTags, error) {
			articles := make([]*internal_article_port.ArticleWithTags, 0, len(ids))
			for _, id := range ids {
				content, err := g.GetArticleContent(ctx, id)
				if err != nil {
					return nil, err
				}
				// The content read does not return created_at, so the loop below only checks its date.
				articles = append(articles, &internal_article_port.ArticleWithTags{
					ID: content.ID, CreatedAt: saved, PublishedAt: content.PublishedAt,
				})
			}
			return articles, nil
		},
	}

	for readName, read := range reads {
		t.Run(readName, func(t *testing.T) {
			articles, err := read(t.Context())
			require.NoError(t, err)
			got := make(map[string]*internal_article_port.ArticleWithTags, len(articles))
			for _, a := range articles {
				got[a.ID] = a
			}
			for i, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					article := got[ids[i]]
					require.NotNil(t, article, "the read must return the article")
					assert.True(t, saved.Equal(article.CreatedAt), "created_at = %s, want %s", article.CreatedAt, saved)
					if tc.want == nil {
						assert.Nil(t, article.PublishedAt)
						return
					}
					require.NotNil(t, article.PublishedAt)
					assert.True(t, tc.want.Equal(*article.PublishedAt), "published_at = %s, want %s", article.PublishedAt, tc.want)
				})
			}
		})
	}
}
