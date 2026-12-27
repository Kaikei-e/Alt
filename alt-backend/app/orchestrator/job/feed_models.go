package job

import (
	"context"
	"time"

	"alt/domain"
	"alt/orchestrator/driver/models"
	"alt/utils"
	"alt/utils/logger"
)

func registerCollectedItems(ctx context.Context, r FeedCollectorStore, feedItems []*domain.FeedItem) error {
	feedModels := make([]models.Feed, len(feedItems))
	for i, feedItem := range feedItems {
		pubDate := feedItem.PublishedParsed
		if pubDate.IsZero() {
			pubDate = time.Now().UTC()
		}
		normalizedLink, err := utils.NormalizeURL(feedItem.Link)
		if err != nil {
			logger.Logger.WarnContext(ctx, "Failed to normalize feed link, using original",
				"link", feedItem.Link,
				"error", err)
			normalizedLink = feedItem.Link
		}
		feedModels[i] = models.Feed{
			Title:       feedItem.Title,
			Description: feedItem.Description,
			WebsiteURL:  normalizedLink,
			PubDate:     pubDate,
			CreatedAt:   time.Now().UTC(),
			UpdatedAt:   time.Now().UTC(),
			FeedLinkID:  feedItem.FeedLinkID,
			OgImageURL:  stringPtrOrNil(feedItem.OgImageURL),
		}
	}

	_, err := r.RegisterMultipleFeeds(ctx, feedModels)
	return err
}
