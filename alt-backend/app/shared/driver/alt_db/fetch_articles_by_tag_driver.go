package alt_db

import (
	"alt/domain"
	"alt/utils/logger"
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// LIMIT must not reach the tag join: the planner would walk every newer article looking for a tag used long ago.

const fetchArticlesByTagFirstPageWithUserQuery = `
	WITH tagged AS MATERIALIZED (
		SELECT a.id, a.created_at
		FROM article_tags at
		INNER JOIN articles a ON a.id = at.article_id
		WHERE at.feed_tag_id = $1 AND a.user_id = $2 AND a.deleted_at IS NULL
	)
	SELECT a.id, a.title, a.url, a.created_at, a.feed_id, COALESCE(f.title, '') as feed_title
	FROM (SELECT id FROM tagged ORDER BY created_at DESC, id DESC LIMIT $3) page
	INNER JOIN articles a ON a.id = page.id
	LEFT JOIN feeds f ON a.feed_id = f.id
	ORDER BY a.created_at DESC, a.id DESC
`

const fetchArticlesByTagPaginatedWithUserQuery = `
	WITH tagged AS MATERIALIZED (
		SELECT a.id, a.created_at
		FROM article_tags at
		INNER JOIN articles a ON a.id = at.article_id
		WHERE at.feed_tag_id = $1 AND a.user_id = $2 AND a.deleted_at IS NULL
		AND a.created_at < $3
	)
	SELECT a.id, a.title, a.url, a.created_at, a.feed_id, COALESCE(f.title, '') as feed_title
	FROM (SELECT id FROM tagged ORDER BY created_at DESC, id DESC LIMIT $4) page
	INNER JOIN articles a ON a.id = page.id
	LEFT JOIN feeds f ON a.feed_id = f.id
	ORDER BY a.created_at DESC, a.id DESC
`

const fetchArticlesByTagNameFirstPageWithUserQuery = `
	WITH tagged AS MATERIALIZED (
		SELECT DISTINCT a.id, a.created_at
		FROM feed_tags ft
		INNER JOIN article_tags at ON at.feed_tag_id = ft.id
		INNER JOIN articles a ON a.id = at.article_id
		WHERE ft.tag_name = $1 AND a.user_id = $2 AND a.deleted_at IS NULL
	)
	SELECT a.id, a.title, a.url, a.created_at, a.feed_id, COALESCE(f.title, '') as feed_title
	FROM (SELECT id FROM tagged ORDER BY created_at DESC, id DESC LIMIT $3) page
	INNER JOIN articles a ON a.id = page.id
	LEFT JOIN feeds f ON a.feed_id = f.id
	ORDER BY a.created_at DESC, a.id DESC
`

const fetchArticlesByTagNamePaginatedWithUserQuery = `
	WITH tagged AS MATERIALIZED (
		SELECT DISTINCT a.id, a.created_at
		FROM feed_tags ft
		INNER JOIN article_tags at ON at.feed_tag_id = ft.id
		INNER JOIN articles a ON a.id = at.article_id
		WHERE ft.tag_name = $1 AND a.user_id = $2 AND a.deleted_at IS NULL
		AND a.created_at < $3
	)
	SELECT a.id, a.title, a.url, a.created_at, a.feed_id, COALESCE(f.title, '') as feed_title
	FROM (SELECT id FROM tagged ORDER BY created_at DESC, id DESC LIMIT $4) page
	INNER JOIN articles a ON a.id = page.id
	LEFT JOIN feeds f ON a.feed_id = f.id
	ORDER BY a.created_at DESC, a.id DESC
`

// FetchArticlesByTag retrieves articles associated with a specific tag for the Tag Trail feature.
// Uses cursor-based pagination (by created_at) for efficient traversal.
func (r *TagRepository) FetchArticlesByTag(ctx context.Context, tagID string, cursor *time.Time, limit int) ([]*domain.TagTrailArticle, error) {
	return r.FetchArticlesByTagForUser(ctx, tagID, userIDFromContext(ctx), cursor, limit)
}

// FetchArticlesByTagForUser retrieves articles associated with a specific tag owned by userID.
func (r *TagRepository) FetchArticlesByTagForUser(ctx context.Context, tagID string, userID *uuid.UUID, cursor *time.Time, limit int) ([]*domain.TagTrailArticle, error) {
	if r.pool == nil {
		return nil, errors.New("database connection not available")
	}
	if userID == nil || *userID == uuid.Nil {
		return nil, errors.New("user id is required")
	}

	var query string
	var args []interface{}

	if cursor == nil {
		query = fetchArticlesByTagFirstPageWithUserQuery
		args = []interface{}{tagID, *userID, limit}
	} else {
		query = fetchArticlesByTagPaginatedWithUserQuery
		args = []interface{}{tagID, *userID, cursor, limit}
	}

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		logger.Logger.ErrorContext(ctx, "error fetching articles by tag", "error", err, "tagID", tagID)
		return nil, errors.New("error fetching articles by tag")
	}
	defer rows.Close()

	var articles []*domain.TagTrailArticle
	for rows.Next() {
		var article domain.TagTrailArticle
		err := rows.Scan(&article.ID, &article.Title, &article.Link, &article.PublishedAt, &article.FeedID, &article.FeedTitle)
		if err != nil {
			logger.Logger.ErrorContext(ctx, "error scanning article", "error", err)
			return nil, errors.New("error scanning articles by tag")
		}
		articles = append(articles, &article)
	}

	if err := rows.Err(); err != nil {
		logger.Logger.ErrorContext(ctx, "row iteration error", "error", err)
		return nil, errors.New("error iterating articles by tag")
	}

	logger.Logger.InfoContext(ctx, "fetched articles by tag from database", "tagID", tagID, "count", len(articles))
	return articles, nil
}

// FetchArticlesByTagName retrieves articles associated with a specific tag name across all feeds.
// This allows searching for articles by tag name rather than a specific feed_tag_id,
// enabling cross-feed tag discovery for the Tag Trail feature.
func (r *TagRepository) FetchArticlesByTagName(ctx context.Context, tagName string, cursor *time.Time, limit int) ([]*domain.TagTrailArticle, error) {
	return r.FetchArticlesByTagNameForUser(ctx, tagName, userIDFromContext(ctx), cursor, limit)
}

var fetchArticlesByTagNameFirstPageForAIMaterialQuery = `
	WITH tagged AS MATERIALIZED (
		SELECT DISTINCT a.id, a.created_at
		FROM feed_tags ft
		INNER JOIN article_tags at ON at.feed_tag_id = ft.id
		INNER JOIN articles a ON a.id = at.article_id
		WHERE ft.tag_name = $1 AND a.user_id = $2 AND a.deleted_at IS NULL
		AND ` + aiMaterialHostMatchSQL("a.url", 4) + `
	)
	SELECT a.id, a.title, a.url, a.created_at, a.feed_id, COALESCE(f.title, '') as feed_title
	FROM (SELECT id FROM tagged ORDER BY created_at DESC, id DESC LIMIT $3) page
	INNER JOIN articles a ON a.id = page.id
	LEFT JOIN feeds f ON a.feed_id = f.id
	ORDER BY a.created_at DESC, a.id DESC
`

var fetchArticlesByTagNamePaginatedForAIMaterialQuery = `
	WITH tagged AS MATERIALIZED (
		SELECT DISTINCT a.id, a.created_at
		FROM feed_tags ft
		INNER JOIN article_tags at ON at.feed_tag_id = ft.id
		INNER JOIN articles a ON a.id = at.article_id
		WHERE ft.tag_name = $1 AND a.user_id = $2 AND a.deleted_at IS NULL
		AND a.created_at < $3
		AND ` + aiMaterialHostMatchSQL("a.url", 5) + `
	)
	SELECT a.id, a.title, a.url, a.created_at, a.feed_id, COALESCE(f.title, '') as feed_title
	FROM (SELECT id FROM tagged ORDER BY created_at DESC, id DESC LIMIT $4) page
	INNER JOIN articles a ON a.id = page.id
	LEFT JOIN feeds f ON a.feed_id = f.id
	ORDER BY a.created_at DESC, a.id DESC
`

// FetchArticlesByTagNameForAIMaterial retrieves tagged articles from allowedHosts owned by userID.
func (r *TagRepository) FetchArticlesByTagNameForAIMaterial(ctx context.Context, tagName string, userID *uuid.UUID, cursor *time.Time, limit int, allowedHosts []string) ([]*domain.TagTrailArticle, error) {
	if r.pool == nil {
		return nil, errors.New("database connection not available")
	}
	if userID == nil || *userID == uuid.Nil {
		return nil, errors.New("user id is required")
	}

	hosts := nonNilTextArray(allowedHosts)
	var query string
	var args []interface{}
	if cursor == nil {
		query = fetchArticlesByTagNameFirstPageForAIMaterialQuery
		args = []interface{}{tagName, *userID, limit, hosts}
	} else {
		query = fetchArticlesByTagNamePaginatedForAIMaterialQuery
		args = []interface{}{tagName, *userID, cursor, limit, hosts}
	}

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		logger.Logger.ErrorContext(ctx, "error fetching articles by tag name for ai material", "error", err, "tagName", tagName)
		return nil, errors.New("error fetching articles by tag name")
	}
	defer rows.Close()

	var articles []*domain.TagTrailArticle
	for rows.Next() {
		var article domain.TagTrailArticle
		if err := rows.Scan(&article.ID, &article.Title, &article.Link, &article.PublishedAt, &article.FeedID, &article.FeedTitle); err != nil {
			logger.Logger.ErrorContext(ctx, "error scanning article", "error", err)
			return nil, errors.New("error scanning articles by tag name")
		}
		articles = append(articles, &article)
	}

	if err := rows.Err(); err != nil {
		logger.Logger.ErrorContext(ctx, "row iteration error", "error", err)
		return nil, errors.New("error iterating articles by tag name")
	}

	return articles, nil
}

// FetchArticlesByTagNameForUser retrieves articles associated with a specific tag name owned by userID.
func (r *TagRepository) FetchArticlesByTagNameForUser(ctx context.Context, tagName string, userID *uuid.UUID, cursor *time.Time, limit int) ([]*domain.TagTrailArticle, error) {
	if r.pool == nil {
		return nil, errors.New("database connection not available")
	}
	if userID == nil || *userID == uuid.Nil {
		return nil, errors.New("user id is required")
	}

	var query string
	var args []interface{}

	if cursor == nil {
		query = fetchArticlesByTagNameFirstPageWithUserQuery
		args = []interface{}{tagName, *userID, limit}
	} else {
		query = fetchArticlesByTagNamePaginatedWithUserQuery
		args = []interface{}{tagName, *userID, cursor, limit}
	}

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		logger.Logger.ErrorContext(ctx, "error fetching articles by tag name", "error", err, "tagName", tagName)
		return nil, errors.New("error fetching articles by tag name")
	}
	defer rows.Close()

	var articles []*domain.TagTrailArticle
	for rows.Next() {
		var article domain.TagTrailArticle
		err := rows.Scan(&article.ID, &article.Title, &article.Link, &article.PublishedAt, &article.FeedID, &article.FeedTitle)
		if err != nil {
			logger.Logger.ErrorContext(ctx, "error scanning article", "error", err)
			return nil, errors.New("error scanning articles by tag name")
		}
		articles = append(articles, &article)
	}

	if err := rows.Err(); err != nil {
		logger.Logger.ErrorContext(ctx, "row iteration error", "error", err)
		return nil, errors.New("error iterating articles by tag name")
	}

	logger.Logger.InfoContext(ctx, "fetched articles by tag name from database", "tagName", tagName, "count", len(articles))
	return articles, nil
}
