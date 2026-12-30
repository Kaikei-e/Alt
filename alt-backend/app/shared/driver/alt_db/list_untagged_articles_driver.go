package alt_db

import (
	"context"
	"fmt"
	"time"

	"alt/utils/safeconv"
)

// InternalUntaggedArticle represents an article without tags.
type InternalUntaggedArticle struct {
	ID        string
	Title     string
	Content   string
	UserID    string
	FeedID    *string
	CreatedAt time.Time
}

// ListUntaggedArticles returns articles that have no entries in article_tags,
// using backward keyset pagination (created_at DESC, id DESC).
// Articles with NULL feed_id are excluded since they cannot receive tags.
// The total is reported on the first page only.
func (r *InternalRepository) ListUntaggedArticles(ctx context.Context, lastCreatedAt *time.Time, lastID string, limit int, allowedHosts []string) ([]InternalUntaggedArticle, *time.Time, string, int32, error) {
	var query string
	var args []any
	firstPage := lastCreatedAt == nil || lastCreatedAt.IsZero()
	hosts := nonNilTextArray(allowedHosts)

	if firstPage {
		query = `
			WITH untagged AS MATERIALIZED (
				SELECT a.id, a.created_at
				FROM articles a
				WHERE NOT EXISTS (SELECT 1 FROM article_tags at WHERE at.article_id = a.id)
				  AND a.feed_id IS NOT NULL
				  AND a.deleted_at IS NULL
			), page_ids AS (
				SELECT id, created_at FROM untagged
				WHERE ` + aiMaterialArticleMatchSQL("untagged.id", 2) + `
				ORDER BY created_at DESC, id DESC
				LIMIT $1
			)
			SELECT a.id, a.title, a.content, a.user_id, a.feed_id::text, a.created_at
			FROM page_ids p
			JOIN articles a ON a.id = p.id
			ORDER BY p.created_at DESC, p.id DESC
		`
		args = []any{limit, hosts}
	} else {
		query = `
			WITH untagged AS MATERIALIZED (
				SELECT a.id, a.created_at
				FROM articles a
				WHERE NOT EXISTS (SELECT 1 FROM article_tags at WHERE at.article_id = a.id)
				  AND a.feed_id IS NOT NULL
				  AND a.deleted_at IS NULL
				  AND (a.created_at, a.id) < ($1, $2)
			), page_ids AS (
				SELECT id, created_at FROM untagged
				WHERE ` + aiMaterialArticleMatchSQL("untagged.id", 4) + `
				ORDER BY created_at DESC, id DESC
				LIMIT $3
			)
			SELECT a.id, a.title, a.content, a.user_id, a.feed_id::text, a.created_at
			FROM page_ids p
			JOIN articles a ON a.id = p.id
			ORDER BY p.created_at DESC, p.id DESC
		`
		args = []any{*lastCreatedAt, lastID, limit, hosts}
	}

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, nil, "", 0, fmt.Errorf("list untagged: %w", err)
	}
	defer rows.Close()

	var articles []InternalUntaggedArticle
	var nextCreatedAt *time.Time
	var nextID string

	for rows.Next() {
		var a InternalUntaggedArticle
		if err := rows.Scan(&a.ID, &a.Title, &a.Content, &a.UserID, &a.FeedID, &a.CreatedAt); err != nil {
			return nil, nil, "", 0, fmt.Errorf("scan untagged: %w", err)
		}
		articles = append(articles, a)
		nextCreatedAt = &a.CreatedAt
		nextID = a.ID
	}

	if err = rows.Err(); err != nil {
		return nil, nil, "", 0, fmt.Errorf("iterate untagged: %w", err)
	}

	if !firstPage {
		return articles, nextCreatedAt, nextID, 0, nil
	}
	// A page that is not full is the whole backlog. Counting scans every article_tags row.
	totalCount := safeconv.Int32(len(articles))
	if len(articles) >= limit {
		err := r.pool.QueryRow(ctx, `
			WITH untagged AS MATERIALIZED (
				SELECT a.id
				FROM articles a
				WHERE NOT EXISTS (SELECT 1 FROM article_tags at WHERE at.article_id = a.id)
				  AND a.feed_id IS NOT NULL
				  AND a.deleted_at IS NULL
			)
			SELECT COUNT(*) FROM untagged
			WHERE `+aiMaterialArticleMatchSQL("untagged.id", 1)+`
		`, hosts).Scan(&totalCount)
		if err != nil {
			return nil, nil, "", 0, fmt.Errorf("count untagged: %w", err)
		}
	}

	return articles, nextCreatedAt, nextID, totalCount, nil
}
