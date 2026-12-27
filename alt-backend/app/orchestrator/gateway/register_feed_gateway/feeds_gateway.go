package register_feed_gateway

import (
	"alt/domain"
	"alt/orchestrator/driver/models"
	register_feed_port "alt/orchestrator/port/register_feed_port"
	"alt/utils"
	"alt/utils/logger"
	"context"
	"strings"
	"time"
)

// FeedWriteStore is the batch upsert alt-data-hub serves (capability catalog
// §2.H W3-H1). One method, because the batch is one transaction there: a
// caller that could register half a poll would leave the next poll unable to
// tell which half it already has.
type FeedWriteStore interface {
	RegisterMultipleFeedsWithState(ctx context.Context, feeds []models.Feed) ([]domain.FeedRegistrationResult, error)
}

type RegisterFeedsGateway struct {
	store FeedWriteStore
}

func NewRegisterFeedsGateway(store FeedWriteStore) *RegisterFeedsGateway {
	if store == nil {
		panic("register_feed_gateway: FeedWriteStore is required (see .claude/rules/di-wiring.md)")
	}
	return &RegisterFeedsGateway{store: store}
}

func buildFeedModels(ctx context.Context, feeds []*domain.FeedItem) []models.Feed {
	var items []models.Feed
	for _, feedItem := range feeds {
		title := strings.TrimSpace(utils.StorableText(feedItem.Title))
		normalizedLink, err := utils.NormalizeURL(feedItem.Link)
		if err != nil || title == "" {
			logger.Logger.WarnContext(ctx, "Skipping a feed item without a usable title or URL",
				"link", feedItem.Link, "title", title, "error", err)
			continue
		}

		now := time.Now()
		pubDate := feedItem.PublishedParsed
		if pubDate.IsZero() {
			pubDate = now
		}
		feedModel := &models.Feed{
			Title:       title,
			Description: utils.StorableText(feedItem.Description),
			WebsiteURL:  normalizedLink,
			PubDate:     pubDate,
			CreatedAt:   now,
			UpdatedAt:   now,
			FeedLinkID:  feedItem.FeedLinkID,
		}
		if feedItem.OgImageURL != "" {
			feedModel.OgImageURL = &feedItem.OgImageURL
		}

		logger.SafeInfoContext(ctx, "Feed model link", "feedModel", feedModel.WebsiteURL)
		items = append(items, *feedModel)
	}
	return items
}

func (g *RegisterFeedsGateway) RegisterFeeds(ctx context.Context, feeds []*domain.FeedItem) ([]register_feed_port.RegisterFeedResult, error) {
	items := buildFeedModels(ctx, feeds)

	results, err := g.store.RegisterMultipleFeedsWithState(ctx, items)
	if err != nil {
		logger.SafeErrorContext(ctx, "Error registering multiple feeds", "error", err)
		return nil, err
	}

	logger.SafeInfoContext(ctx, "Feeds registered", "number of feeds", len(items))
	mapped := make([]register_feed_port.RegisterFeedResult, 0, len(results))
	for _, result := range results {
		mapped = append(mapped, register_feed_port.RegisterFeedResult{
			FeedID:  result.FeedID,
			Created: result.Created,
		})
	}

	return mapped, nil
}
