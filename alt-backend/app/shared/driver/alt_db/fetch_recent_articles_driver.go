package alt_db

import (
	"alt/domain"
	"alt/utils/logger"
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// FetchRecentArticles retrieves articles saved within the specified time window
// This is used by rag-orchestrator for temporal topics feature
// Note: This is a system-level query that doesn't filter by user
// When limit=0, all articles within the time window are returned (no LIMIT clause)
// FetchRecentArticlesForAIMaterial retrieves recent articles restricted to allowedHosts.
func (r *ArticleRepository) FetchRecentArticlesForAIMaterial(ctx context.Context, since time.Time, limit int, allowedHosts []string) ([]*domain.Article, error) {
	return r.fetchRecentArticles(ctx, since, limit, true, allowedHosts)
}

func (r *ArticleRepository) FetchRecentArticles(ctx context.Context, since time.Time, limit int) ([]*domain.Article, error) {
	return r.fetchRecentArticles(ctx, since, limit, false, nil)
}

func (r *ArticleRepository) fetchRecentArticles(ctx context.Context, since time.Time, limit int, filterHosts bool, allowedHosts []string) ([]*domain.Article, error) {
	if r == nil || r.pool == nil {
		return nil, errors.New("database connection not available")
	}

	if limit > 500 {
		limit = 500
	}

	hostClause := ""
	args := []any{since}
	nextParam := 2
	if filterHosts {
		hostClause = "\n\t\t\t  AND " + aiMaterialHostMatchSQL("a.url", nextParam)
		args = append(args, nonNilTextArray(allowedHosts))
		nextParam++
	}

	limitClause := ""
	if limit > 0 {
		limitClause = "\n\t\t\tLIMIT $" + string(rune('0'+nextParam))
		args = append(args, limit)
	}

	query := `
			SELECT
				a.id,
				a.feed_id,
				a.title,
				a.url,
				a.content,
				a.published_at,
				(SELECT f.pub_date FROM feeds f WHERE f.id = a.feed_id) as pub_date,
				a.created_at,
				COALESCE(ARRAY_AGG(ft.tag_name) FILTER (WHERE ft.tag_name IS NOT NULL), '{}') as tags
			FROM articles a
			LEFT JOIN article_tags at ON a.id = at.article_id
			LEFT JOIN feed_tags ft ON at.feed_tag_id = ft.id
			WHERE a.created_at >= $1 AND a.deleted_at IS NULL` + hostClause + `
			GROUP BY a.id
			ORDER BY a.created_at DESC, a.id DESC` + limitClause

	rows, err := r.pool.Query(ctx, query, args...)

	if err != nil {
		logger.Logger.ErrorContext(ctx, "error fetching recent articles", "error", err, "since", since, "limit", limit)
		return nil, errors.New("error fetching recent articles")
	}
	defer rows.Close()

	var articles []*domain.Article
	for rows.Next() {
		var article domain.Article
		var tags []string
		var onArticle, onFeedItem *time.Time

		err := rows.Scan(
			&article.ID,
			&article.FeedID,
			&article.Title,
			&article.URL,
			&article.Content,
			&onArticle,
			&onFeedItem,
			&article.CreatedAt,
			&tags,
		)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				logger.Logger.InfoContext(ctx, "no recent articles found", "since", since)
				return articles, nil
			}
			logger.Logger.ErrorContext(ctx, "error scanning recent article", "error", err)
			return nil, errors.New("error scanning recent articles")
		}

		if at := domain.SourcePublishedAt(onArticle, onFeedItem, article.CreatedAt); at != nil {
			article.PublishedAt = *at
		}
		article.Tags = tags
		article.UpdatedAt = article.CreatedAt
		articles = append(articles, &article)
	}

	if err := rows.Err(); err != nil {
		logger.Logger.ErrorContext(ctx, "error iterating recent articles rows", "error", err)
		return nil, errors.New("error processing recent articles")
	}

	logger.Logger.InfoContext(ctx, "fetched recent articles", "count", len(articles), "since", since)
	return articles, nil
}
