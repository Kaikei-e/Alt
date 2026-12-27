package job

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"alt/domain"
	"alt/orchestrator/driver/models"
	"alt/utils"
	"alt/utils/logger"
)

// registerCollectedItems saves each feed in its own request, because alt-data-hub refuses a
// request as a whole. It returns every failure, so the job still counts as failed.
func registerCollectedItems(ctx context.Context, r FeedCollectorStore, feedItems []*domain.FeedItem) error {
	var failures []error
	for _, feed := range groupByFeedLink(buildFeedModels(ctx, feedItems)) {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		if _, err := r.RegisterMultipleFeeds(ctx, feed); err != nil {
			feedLinkID := feedLinkIDOf(feed[0])
			logger.Logger.ErrorContext(ctx, "Failed to save the items of a feed",
				"feed_link_id", feedLinkID, "items", len(feed), "error", err)
			failures = append(failures, fmt.Errorf("feed link %s: %w", feedLinkID, err))
		}
	}
	return errors.Join(failures...)
}

func buildFeedModels(ctx context.Context, feedItems []*domain.FeedItem) []models.Feed {
	feedModels := make([]models.Feed, 0, len(feedItems))
	for _, feedItem := range feedItems {
		title := strings.TrimSpace(utils.StorableText(feedItem.Title))
		normalizedLink, err := utils.NormalizeURL(feedItem.Link)
		if err != nil || title == "" {
			logger.Logger.WarnContext(ctx, "Skipping a feed item without a usable title or URL",
				"link", feedItem.Link, "title", title, "error", err)
			continue
		}
		now := time.Now().UTC()
		pubDate := feedItem.PublishedParsed
		if pubDate.IsZero() {
			pubDate = now
		}
		feedModels = append(feedModels, models.Feed{
			Title:       title,
			Description: utils.StorableText(feedItem.Description),
			WebsiteURL:  normalizedLink,
			PubDate:     pubDate,
			CreatedAt:   now,
			UpdatedAt:   now,
			FeedLinkID:  feedItem.FeedLinkID,
			OgImageURL:  stringPtrOrNil(feedItem.OgImageURL),
		})
	}
	return feedModels
}

func groupByFeedLink(feedModels []models.Feed) [][]models.Feed {
	var groups [][]models.Feed
	indexByID := make(map[string]int)
	for _, feed := range feedModels {
		id := feedLinkIDOf(feed)
		index, seen := indexByID[id]
		if !seen {
			index = len(groups)
			indexByID[id] = index
			groups = append(groups, nil)
		}
		groups[index] = append(groups[index], feed)
	}
	return groups
}

func feedLinkIDOf(feed models.Feed) string {
	if feed.FeedLinkID == nil {
		return ""
	}
	return *feed.FeedLinkID
}
