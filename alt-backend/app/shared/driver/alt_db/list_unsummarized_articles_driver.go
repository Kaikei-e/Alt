package alt_db

import (
	"context"
	"fmt"
	"time"
)

// InternalUnsummarizedArticle represents an article without a summary.
type InternalUnsummarizedArticle struct {
	ID        string
	Title     string
	Content   string
	URL       string
	CreatedAt time.Time
	UserID    string
}

// ListUnsummarizedArticles returns articles that have no entries in article_summaries,
// using backward keyset pagination (created_at DESC, id DESC).
// MATERIALIZED keeps LIMIT away from the anti join: beside it, the planner probes one article at a time until the page fills.
func (r *InternalRepository) ListUnsummarizedArticles(ctx context.Context, lastCreatedAt *time.Time, lastID string, limit int, allowedHosts []string) ([]InternalUnsummarizedArticle, *time.Time, string, error) {
	var query string
	var args []any
	hosts := nonNilTextArray(allowedHosts)

	if lastCreatedAt == nil || lastCreatedAt.IsZero() {
		query = `
			WITH unsummarized AS MATERIALIZED (
				SELECT a.id, a.created_at
				FROM articles a
				WHERE NOT EXISTS (SELECT 1 FROM article_summaries s WHERE s.article_id = a.id)
				  AND a.deleted_at IS NULL
			), page_ids AS (
				SELECT id, created_at FROM unsummarized
				WHERE ` + aiMaterialArticleMatchSQL("unsummarized.id", 2) + `
				ORDER BY created_at DESC, id DESC
				LIMIT $1
			)
			SELECT a.id, a.title, a.content, a.url, a.created_at, a.user_id
			FROM page_ids p
			JOIN articles a ON a.id = p.id
			ORDER BY p.created_at DESC, p.id DESC
		`
		args = []any{limit, hosts}
	} else {
		query = `
			WITH unsummarized AS MATERIALIZED (
				SELECT a.id, a.created_at
				FROM articles a
				WHERE NOT EXISTS (SELECT 1 FROM article_summaries s WHERE s.article_id = a.id)
				  AND a.deleted_at IS NULL
				  AND (a.created_at, a.id) < ($1, $2)
			), page_ids AS (
				SELECT id, created_at FROM unsummarized
				WHERE ` + aiMaterialArticleMatchSQL("unsummarized.id", 4) + `
				ORDER BY created_at DESC, id DESC
				LIMIT $3
			)
			SELECT a.id, a.title, a.content, a.url, a.created_at, a.user_id
			FROM page_ids p
			JOIN articles a ON a.id = p.id
			ORDER BY p.created_at DESC, p.id DESC
		`
		args = []any{*lastCreatedAt, lastID, limit, hosts}
	}

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, nil, "", fmt.Errorf("list unsummarized articles: %w", err)
	}
	defer rows.Close()

	var articles []InternalUnsummarizedArticle
	var finalCreatedAt *time.Time
	var finalID string

	for rows.Next() {
		var a InternalUnsummarizedArticle
		if err := rows.Scan(&a.ID, &a.Title, &a.Content, &a.URL, &a.CreatedAt, &a.UserID); err != nil {
			return nil, nil, "", fmt.Errorf("scan unsummarized article: %w", err)
		}
		articles = append(articles, a)
		finalCreatedAt = &a.CreatedAt
		finalID = a.ID
	}

	if err = rows.Err(); err != nil {
		return nil, nil, "", fmt.Errorf("iterate unsummarized articles: %w", err)
	}

	return articles, finalCreatedAt, finalID, nil
}

// HasUnsummarizedArticles checks if there are any articles without summaries.
func (r *InternalRepository) HasUnsummarizedArticles(ctx context.Context, allowedHosts []string) (bool, error) {
	query := `
		WITH unsummarized AS MATERIALIZED (
			SELECT a.id
			FROM articles a
			WHERE NOT EXISTS (SELECT 1 FROM article_summaries s WHERE s.article_id = a.id)
			  AND a.deleted_at IS NULL
		)
		SELECT EXISTS (
			SELECT 1 FROM unsummarized
			WHERE ` + aiMaterialArticleMatchSQL("unsummarized.id", 1) + `
		)
	`
	var exists bool
	err := r.pool.QueryRow(ctx, query, nonNilTextArray(allowedHosts)).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("has unsummarized articles: %w", err)
	}
	return exists, nil
}
