package alt_db

import (
	"alt/domain"
	"alt/utils/logger"
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// FetchArticlesByIDs retrieves articles by their IDs with tags
// Returns articles in the same order as the input IDs (where found)
func (r *ArticleRepository) FetchArticlesByIDs(ctx context.Context, articleIDs []uuid.UUID) ([]*domain.Article, error) {
	if r == nil || r.pool == nil {
		return nil, errors.New("database connection not available")
	}

	if len(articleIDs) == 0 {
		logger.Logger.InfoContext(ctx, "No article IDs provided for fetch")
		return []*domain.Article{}, nil
	}

	logger.Logger.InfoContext(ctx, "Fetching articles by IDs", "article_count", len(articleIDs))

	// Convert []uuid.UUID to []string for PgBouncer simple protocol compatibility.
	// Same pattern as GetReadFeedIDs — pgx SimpleProtocol can't encode google/uuid arrays.
	stringIDs := make([]string, len(articleIDs))
	for i, id := range articleIDs {
		stringIDs[i] = id.String()
	}

	query := `
		SELECT
			a.id,
			a.feed_id,
			a.title,
			a.content,
			a.url,
			a.published_at,
			(SELECT f.pub_date FROM feeds f WHERE f.id = a.feed_id) as pub_date,
			a.created_at,
			COALESCE(ARRAY_AGG(ft.tag_name) FILTER (WHERE ft.tag_name IS NOT NULL), '{}') as tags
		FROM articles a
		LEFT JOIN article_tags at ON a.id = at.article_id
		LEFT JOIN feed_tags ft ON at.feed_tag_id = ft.id
		WHERE a.id = ANY($1::uuid[]) AND a.deleted_at IS NULL
		GROUP BY a.id
	`

	rows, err := r.pool.Query(ctx, query, stringIDs)
	if err != nil {
		logger.Logger.ErrorContext(ctx, "Failed to query articles by IDs", "error", err, "article_count", len(articleIDs))
		return nil, errors.New("error fetching articles by IDs")
	}
	defer rows.Close()

	// Create a map for quick lookup
	articleMap := make(map[uuid.UUID]*domain.Article)
	for rows.Next() {
		var a domain.Article
		var tags []string
		var onArticle, onFeedItem *time.Time

		err := rows.Scan(
			&a.ID, &a.FeedID, &a.Title, &a.Content, &a.URL, &onArticle, &onFeedItem, &a.CreatedAt, &tags,
		)
		if err != nil {
			logger.Logger.ErrorContext(ctx, "Failed to scan article row", "error", err)
			return nil, errors.New("error scanning article")
		}

		if at := domain.SourcePublishedAt(onArticle, onFeedItem, a.CreatedAt); at != nil {
			a.PublishedAt = *at
		}
		a.UpdatedAt = a.CreatedAt
		a.Tags = tags
		// Summary, Author, Language, TenantID remain as zero values (empty string/UUID)

		articleMap[a.ID] = &a
	}

	if err := rows.Err(); err != nil {
		logger.Logger.ErrorContext(ctx, "Error iterating article rows", "error", err)
		return nil, errors.New("error iterating article rows")
	}

	// Return articles in the order of input IDs (preserve order)
	var articles []*domain.Article
	missingCount := 0
	for _, id := range articleIDs {
		if article, ok := articleMap[id]; ok {
			articles = append(articles, article)
		} else {
			missingCount++
			logger.Logger.WarnContext(ctx, "Article not found in database", "article_id", id)
		}
	}

	if missingCount > 0 {
		logger.Logger.WarnContext(ctx, "Some articles were not found", "missing_count", missingCount, "total_requested", len(articleIDs))
	}

	logger.Logger.InfoContext(ctx, "Successfully fetched articles by IDs", "found_count", len(articles), "requested_count", len(articleIDs))
	return articles, nil
}
