package alt_db

import (
	"alt/domain"
	"alt/utils/logger"
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
)

// FetchRandomFeedLink retrieves a random feed link from the user's subscriptions.
// Uses PostgreSQL's RANDOM() function to select a random row.
// Deprecated: Use FetchRandomFeed instead which returns more metadata.
func (r *FeedRepository) FetchRandomFeedLink(ctx context.Context) (*domain.FeedLink, error) {
	if r.pool == nil {
		return nil, errors.New("database connection not available")
	}

	query := `
		SELECT id, url
		FROM feed_links
		ORDER BY RANDOM()
		LIMIT 1
	`

	row := r.pool.QueryRow(ctx, query)

	var id uuid.UUID
	var url string
	err := row.Scan(&id, &url)
	if err != nil {
		if err.Error() == "no rows in result set" {
			logger.Logger.InfoContext(ctx, "no feed links found")
			return nil, nil
		}
		logger.SafeErrorContext(ctx, "error fetching random feed link", "error", err)
		return nil, errors.New("error fetching random feed link")
	}

	logger.SafeInfoContext(ctx, "fetched random feed link", "id", id.String())
	return &domain.FeedLink{ID: id, URL: url}, nil
}

// Feed ids are random UUIDs, so the first tagged feed at or after a random id is a random feed.
const fetchRandomFeedQuery = `
	SELECT f.id, f.title, f.description, f.website_url
	FROM feeds f
	WHERE f.id = COALESCE(
		(SELECT feed_id FROM feed_tags WHERE feed_id >= (SELECT gen_random_uuid()) ORDER BY feed_id LIMIT 1),
		(SELECT feed_id FROM feed_tags ORDER BY feed_id LIMIT 1)
	)
`

// FetchRandomFeed retrieves a random feed that has at least one tagged article.
// Only feeds that carry tags are drawn, so Tag Trail always has somewhere to go.
// Returns the feed with title, description, and link for Tag Trail feature.
func (r *FeedRepository) FetchRandomFeed(ctx context.Context) (*domain.Feed, error) {
	if r.pool == nil {
		return nil, errors.New("database connection not available")
	}

	row := r.pool.QueryRow(ctx, fetchRandomFeedQuery)

	var id uuid.UUID
	var title string
	var description sql.NullString
	var link string

	err := row.Scan(&id, &title, &description, &link)
	if err != nil {
		if err.Error() == "no rows in result set" {
			logger.Logger.InfoContext(ctx, "no feeds found with tagged articles")
			return nil, nil
		}
		logger.SafeErrorContext(ctx, "error fetching random feed", "error", err)
		return nil, errors.New("error fetching random feed")
	}

	logger.SafeInfoContext(ctx, "fetched random feed", "id", id.String(), "title", title)

	return &domain.Feed{
		ID:          id,
		Title:       title,
		Description: description.String, // converts NULL to empty string
		WebsiteURL:  link,
	}, nil
}
