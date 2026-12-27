package alt_db

import (
	"alt/domain"
	"alt/utils"
	"alt/utils/logger"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (r *FeedRepository) FetchFeedLinks(ctx context.Context) ([]*domain.FeedLink, error) {
	rows, err := r.pool.Query(ctx, "SELECT id, url FROM feed_links ORDER BY url ASC")
	if err != nil {
		logger.SafeErrorContext(ctx, "Error fetching feed links", "error", err)
		return nil, errors.New("error fetching feed links")
	}
	defer rows.Close()

	links := make([]*domain.FeedLink, 0)
	for rows.Next() {
		var id uuid.UUID
		var url string
		if err := rows.Scan(&id, &url); err != nil {
			logger.SafeErrorContext(ctx, "Error scanning feed link", "error", err)
			return nil, errors.New("error scanning feed links")
		}
		links = append(links, &domain.FeedLink{ID: id, URL: url})
	}

	if err := rows.Err(); err != nil {
		logger.SafeErrorContext(ctx, "Row iteration error", "error", err)
		return nil, errors.New("error iterating feed links")
	}

	return links, nil
}

const feedLinkSpellingsQuery = `
		SELECT id, url FROM feed_links
		WHERE rtrim(split_part(split_part(url, '#', 1), '?', 1), '/') = $1
		ORDER BY url`

// FetchFeedLinkIDByURL returns the feed_link ID for a URL, or nil. The exact URL wins over the spelling registration would store.
func (r *FeedRepository) FetchFeedLinkIDByURL(ctx context.Context, feedURL string) (*string, error) {
	var id string
	err := r.pool.QueryRow(ctx, "SELECT id FROM feed_links WHERE url = $1", feedURL).Scan(&id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return r.fetchFeedLinkIDBySpelling(ctx, feedURL)
		}
		logger.SafeErrorContext(ctx, "Error fetching feed link ID by URL", "error", err, "url", feedURL)
		return nil, fmt.Errorf("fetch feed link id by url: %w", err)
	}
	return &id, nil
}

func (r *FeedRepository) fetchFeedLinkIDBySpelling(ctx context.Context, feedURL string) (*string, error) {
	want, _ := utils.StripTrackingParams(feedURL)
	if want == "" { // registration cannot parse it either, so it was never stored
		return nil, nil
	}
	path, _, _ := strings.Cut(want, "?")

	rows, err := r.pool.Query(ctx, feedLinkSpellingsQuery, strings.TrimRight(path, "/"))
	if err != nil {
		return nil, fmt.Errorf("fetch feed link spellings: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id, stored string
		if err := rows.Scan(&id, &stored); err != nil {
			return nil, fmt.Errorf("scan feed link spelling: %w", err)
		}
		if spelling, err := utils.StripTrackingParams(stored); err == nil && spelling == want {
			return &id, nil
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate feed link spellings: %w", err)
	}
	return nil, nil
}

func (r *FeedRepository) FetchFeedLinksWithAvailability(ctx context.Context) ([]*domain.FeedLinkWithHealth, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT fl.id, fl.url, fla.is_active, fla.consecutive_failures, fla.last_failure_at, fla.last_failure_reason FROM feed_links fl LEFT JOIN feed_link_availability fla ON fl.id = fla.feed_link_id ORDER BY fl.url ASC`)
	if err != nil {
		logger.SafeErrorContext(ctx, "Error fetching feed links with availability", "error", err)
		return nil, errors.New("error fetching feed links with availability")
	}
	defer rows.Close()

	links := make([]*domain.FeedLinkWithHealth, 0)
	for rows.Next() {
		var id uuid.UUID
		var url string
		var isActive *bool
		var consecutiveFailures *int
		var lastFailureAt *time.Time
		var lastFailureReason *string

		if err := rows.Scan(&id, &url, &isActive, &consecutiveFailures, &lastFailureAt, &lastFailureReason); err != nil {
			logger.SafeErrorContext(ctx, "Error scanning feed link with availability", "error", err)
			return nil, errors.New("error scanning feed links with availability")
		}

		link := &domain.FeedLinkWithHealth{
			FeedLink: domain.FeedLink{ID: id, URL: url},
		}

		if isActive != nil {
			cf := 0
			if consecutiveFailures != nil {
				cf = *consecutiveFailures
			}
			link.Availability = &domain.FeedLinkAvailability{
				FeedLinkID:          id,
				IsActive:            *isActive,
				ConsecutiveFailures: cf,
				LastFailureAt:       lastFailureAt,
				LastFailureReason:   lastFailureReason,
			}
		}

		links = append(links, link)
	}

	if err := rows.Err(); err != nil {
		logger.SafeErrorContext(ctx, "Row iteration error", "error", err)
		return nil, errors.New("error iterating feed links with availability")
	}

	return links, nil
}

func (r *FeedRepository) DeleteFeedLink(ctx context.Context, id uuid.UUID) error {
	if user, err := domain.GetUserFromContext(ctx); err == nil && user != nil && user.UserID != uuid.Nil {
		err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, deleteSubscriptionQuery, user.UserID, id); err != nil {
				return fmt.Errorf("delete subscription: %w", err)
			}
			if _, err := tx.Exec(ctx, deleteOrphanFeedLinkQuery, id); err != nil {
				return fmt.Errorf("delete orphan feed link: %w", err)
			}
			return nil
		})
		if err != nil {
			logger.SafeErrorContext(ctx, "Error unsubscribing user from feed link", "error", err, "id", id, "user_id", user.UserID)
			return errors.New("error deleting feed link")
		}
		logger.SafeInfoContext(ctx, "Feed link unsubscribed for user", "id", id, "user_id", user.UserID)
		return nil
	}

	result, err := r.pool.Exec(ctx, deleteOrphanFeedLinkQuery, id)
	if err != nil {
		logger.SafeErrorContext(ctx, "Error deleting feed link", "error", err, "id", id)
		return errors.New("error deleting feed link")
	}

	if result.RowsAffected() == 0 {
		logger.SafeWarnContext(ctx, "Feed link not found or still has subscribers", "id", id)
		return errors.New("feed link not found")
	}

	logger.SafeInfoContext(ctx, "Feed link deleted", "id", id)
	return nil
}
