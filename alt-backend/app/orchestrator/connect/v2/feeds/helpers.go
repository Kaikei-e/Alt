// Package feeds contains helper functions for FeedService handlers.
package feeds

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"alt/domain"
	feedsv2 "alt/gen/proto/alt/feeds/v2"
)

// convertFeedsToProto converts domain FeedItems to proto FeedItems.
func convertFeedsToProto(feeds []*domain.FeedItem) []*feedsv2.FeedItem {
	result := make([]*feedsv2.FeedItem, 0, len(feeds))
	for _, feed := range feeds {
		// ID for Svelte {#each} keying only (not used in business logic).
		// Use ArticleID when available; otherwise generate a UUID to guarantee uniqueness.
		//
		// This is deliberately NOT feeds.id, and nothing that queries the feeds
		// table may use it — see FeedId below.
		id := uuid.New().String()
		if feed.ArticleID != "" {
			id = feed.ArticleID
		}

		// feeds.id, for the client to hand back to ResolveOgImages.
		//
		// The zero UUID travels as the empty string rather than as
		// "00000000-...": empty is the one value the browser's resolver drops
		// without sending, while a zero UUID is well-formed enough to clear
		// `$1::uuid[]` and would come back as an ordinary miss — the same
		// silence as sending the wrong id, which is the failure this field
		// exists to end. Surfaces with no feeds.id to give (SearchFeeds, built
		// from Meilisearch hits) therefore send nothing.
		feedID := ""
		if feed.FeedID != uuid.Nil {
			feedID = feed.FeedID.String()
		}

		item := &feedsv2.FeedItem{
			Id:              id,
			FeedId:          feedID,
			Title:           feed.Title,
			Description:     feed.Description,
			Link:            feed.Link, // domain.FeedItem keeps RSS-spec Link
			Published:       formatTimeAgo(feed.PublishedParsed),
			CreatedAt:       formatRFC3339(feed.PublishedParsed),
			Author:          formatAuthor(feed.Author, feed.Authors),
			IsRead:          feed.IsRead,
			OgImageUrl:      feed.OgImageURL,
			OgImageProxyUrl: feed.OgImageProxyURL,
		}

		// Set ArticleId if article exists in database
		// When empty, mark as read functionality should be disabled on frontend
		if feed.ArticleID != "" {
			item.ArticleId = &feed.ArticleID
		}

		result = append(result, item)
	}
	return result
}

// deriveNextCursor extracts the next created_at cursor from an UNREAD or ALL
// feed list (where the SQL query orders and filters by `f.created_at < $1`).
//
// The cursor is formatted with sub-second precision because created_at is
// microsecond precision and one harvester transaction stamps a whole batch
// inside the same second, so a cursor truncated to the second skips every
// remaining row of that second permanently.
//
// READ and FAVORITE lists sort by rs.read_at and ff.created_at respectively and
// must use deriveSortKeyNextCursor instead.
func deriveNextCursor(feeds []*domain.FeedItem, hasMore bool) *string {
	if !hasMore || len(feeds) == 0 {
		return nil
	}
	lastFeed := feeds[len(feeds)-1]
	if !lastFeed.PublishedParsed.IsZero() {
		cursor := lastFeed.PublishedParsed.Format(time.RFC3339Nano)
		return &cursor
	}

	published := strings.TrimSpace(lastFeed.Published)
	if published == "" {
		return nil
	}

	parsed, err := time.Parse(time.RFC3339, published)
	if err != nil {
		return nil
	}

	cursor := parsed.Format(time.RFC3339Nano)
	return &cursor
}

// deriveSortKeyNextCursor extracts the next cursor for READ and FAVORITE feed
// lists from CursorAt (rs.read_at for READ, ff.created_at for FAVORITE).
// Unlike deriveNextCursor, it never falls back to PublishedParsed (f.created_at):
// a missing sort-key timestamp is a contract violation and returns an error.
func deriveSortKeyNextCursor(feeds []*domain.FeedItem, hasMore bool) (*string, error) {
	if !hasMore || len(feeds) == 0 {
		return nil, nil
	}
	lastFeed := feeds[len(feeds)-1]
	if lastFeed.CursorAt.IsZero() {
		return nil, fmt.Errorf("missing sort-key cursor timestamp on feed item")
	}
	cursor := lastFeed.CursorAt.Format(time.RFC3339Nano)
	return &cursor, nil
}

// formatRFC3339 leaves an unknown time empty; clients would show it as Jan 1, 1.
func formatRFC3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

// formatTimeAgo formats the time as a relative string (e.g., "2 hours ago").
func formatTimeAgo(t time.Time) string {
	if t.IsZero() {
		return ""
	}

	now := time.Now()
	diff := now.Sub(t)

	// If future (clock skew), treat as just now
	if diff < 0 {
		return "Just now"
	}

	if diff < time.Minute {
		return "Just now"
	}
	if diff < time.Hour {
		minutes := int(diff.Minutes())
		return fmt.Sprintf("%dm ago", minutes)
	}
	if diff < 24*time.Hour {
		hours := int(diff.Hours())
		return fmt.Sprintf("%dh ago", hours)
	}
	if diff < 48*time.Hour {
		return "Yesterday"
	}
	if diff < 7*24*time.Hour {
		days := int(diff.Hours() / 24)
		return fmt.Sprintf("%dd ago", days)
	}

	// Older than a week, return YYYY/MM/DD
	return t.Format("2006/01/02")
}

// formatAuthor extracts the author name from Author or Authors.
func formatAuthor(author domain.Author, authors []domain.Author) string {
	if author.Name != "" {
		return author.Name
	}
	if len(authors) > 0 && authors[0].Name != "" {
		return authors[0].Name
	}
	return ""
}
