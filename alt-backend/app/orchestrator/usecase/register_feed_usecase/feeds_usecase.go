package register_feed_usecase

import (
	"alt/domain"
	"alt/orchestrator/port/feed_link_availability_port"
	"alt/orchestrator/port/register_feed_port"
	"alt/orchestrator/port/subscription_port"
	"alt/orchestrator/port/validate_fetch_rss_port"
	"alt/utils/logger"
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// FeedLinkIDResolver resolves a feed URL to its feed_link_id.
type FeedLinkIDResolver interface {
	FetchFeedLinkIDByURL(ctx context.Context, feedURL string) (*string, error)
}

// FeedPageInvalidator invalidates cached feed pages.
type FeedPageInvalidator interface {
	InvalidateFeedPage(ctx context.Context, feedLinkID uuid.UUID) error
}

// URLSecurityValidator validates URLs for RSS feed registration.
type URLSecurityValidator interface {
	ValidateRSSURL(rawURL string) error
}

// RegisterFeedsOpts holds optional dependencies for RegisterFeedsUsecase.
//
// No event publisher belongs here. Registration writes feeds rows, so the only
// identifier it can produce is a feeds.id; ArticleCreated / ArticleUpdated are
// published by the internal CreateArticle RPC once an articles row — and
// therefore a real articles.id — exists (ADR-000953).
type RegisterFeedsOpts struct {
	FeedLinkIDResolver   FeedLinkIDResolver
	FeedLinkAvailability feed_link_availability_port.FeedLinkAvailabilityPort
	FeedPageInvalidator  FeedPageInvalidator
	SubscriptionPort     subscription_port.SubscriptionPort
	URLValidator         URLSecurityValidator
}

type RegisterFeedsUsecase struct {
	validateAndFetchPort validate_fetch_rss_port.ValidateAndFetchRSSPort
	registerFeedLinkPort register_feed_port.RegisterFeedLinkPort
	registerFeedsGateway register_feed_port.RegisterFeedsPort
	feedLinkIDResolver   FeedLinkIDResolver
	subscriptionPort     subscription_port.SubscriptionPort
	availabilityPort     feed_link_availability_port.FeedLinkAvailabilityPort
	feedPageInvalidator  FeedPageInvalidator
	urlValidator         URLSecurityValidator
}

func NewRegisterFeedsUsecase(
	validateAndFetchPort validate_fetch_rss_port.ValidateAndFetchRSSPort,
	registerFeedLinkPort register_feed_port.RegisterFeedLinkPort,
	registerFeedsGateway register_feed_port.RegisterFeedsPort,
	opts *RegisterFeedsOpts,
) *RegisterFeedsUsecase {
	if opts == nil || opts.URLValidator == nil {
		panic("register_feed_usecase: urlValidator must not be nil")
	}
	return &RegisterFeedsUsecase{
		validateAndFetchPort: validateAndFetchPort,
		registerFeedLinkPort: registerFeedLinkPort,
		registerFeedsGateway: registerFeedsGateway,
		feedLinkIDResolver:   opts.FeedLinkIDResolver,
		availabilityPort:     opts.FeedLinkAvailability,
		feedPageInvalidator:  opts.FeedPageInvalidator,
		subscriptionPort:     opts.SubscriptionPort,
		urlValidator:         opts.URLValidator,
	}
}

func (r *RegisterFeedsUsecase) Execute(ctx context.Context, link string) error {
	// 1. Validate URL + fetch RSS (single external HTTP call)
	parsedFeed, err := r.validateAndFetchPort.ValidateAndFetch(ctx, link)
	if err != nil {
		logger.Logger.ErrorContext(ctx, "Failed to validate and fetch RSS feed", "error", err)
		return fmt.Errorf("failed to register RSS feed link: %w", err)
	}

	// Validate rel="self" URL before persisting. If validation fails, fall back to
	// the original registered link and log a warning rather than failing the entire fetch.
	targetFeedLink := parsedFeed.FeedLink
	if targetFeedLink == "" {
		targetFeedLink = link
	} else if targetFeedLink != link {
		if valErr := r.urlValidator.ValidateRSSURL(targetFeedLink); valErr != nil {
			logger.Logger.WarnContext(ctx, "Feed rel=self link failed validation, keeping original registered URL",
				"self_link", targetFeedLink,
				"original_link", link,
				"error", valErr.Error())
			targetFeedLink = link
		}
	}
	parsedFeed.FeedLink = targetFeedLink

	// 2. Register feed_link in DB (DB-only operation)
	err = r.registerFeedLinkPort.RegisterFeedLink(ctx, parsedFeed.FeedLink)
	if err != nil {
		logger.Logger.ErrorContext(ctx, "Failed to register feed link", "error", err)
		return errors.New("failed to register RSS feed link")
	}

	// 3. Look up feed_link_id for this URL to associate feeds with their source
	var feedLinkID *string
	if r.feedLinkIDResolver != nil {
		feedLinkID, err = r.feedLinkIDResolver.FetchFeedLinkIDByURL(ctx, parsedFeed.FeedLink)
		if err != nil {
			logger.Logger.ErrorContext(ctx, "Failed to resolve feed link ID", "feed_link", parsedFeed.FeedLink, "error", err)
			return fmt.Errorf("failed to resolve feed link id: %w", err)
		}
		if feedLinkID == nil {
			logger.Logger.ErrorContext(ctx, "Registered feed link cannot be found", "feed_link", parsedFeed.FeedLink)
			return errors.New("registered feed link cannot be found")
		}
	}

	// 4. Set FeedLinkID on all items
	for _, item := range parsedFeed.Items {
		item.FeedLinkID = feedLinkID
	}

	if feedLinkID != nil && r.feedPageInvalidator != nil {
		if parsedID, parseErr := uuid.Parse(*feedLinkID); parseErr == nil {
			_ = r.feedPageInvalidator.InvalidateFeedPage(ctx, parsedID)
		}
	}

	logger.Logger.InfoContext(ctx, "Feed items", "count", len(parsedFeed.Items))

	// 5. Register feed items in DB
	results, err := r.registerFeedsGateway.RegisterFeeds(ctx, parsedFeed.Items)
	if err != nil {
		logger.Logger.ErrorContext(ctx, "Failed to register feeds", "error", err)
		return errors.New("failed to register feeds")
	}

	created := 0
	for _, result := range results {
		if result.Created {
			created++
		}
	}
	logger.Logger.InfoContext(ctx, "Feed items registered",
		"count", len(parsedFeed.Items), "created", created, "updated", len(results)-created)

	// 6. Initialize feed availability state from the successful registration fetch.
	if r.availabilityPort != nil {
		if err := r.availabilityPort.ResetFeedLinkFailures(ctx, parsedFeed.FeedLink); err != nil {
			logger.Logger.ErrorContext(ctx, "Failed to initialize feed link availability", "feed_link", parsedFeed.FeedLink, "error", err)
			return errors.New("failed to initialize feed link availability")
		}
	}

	// 7. Subscribe synchronously so "registered" guarantees the reader sees the feed.
	if err := r.autoSubscribeUser(ctx, feedLinkID); err != nil {
		return err
	}

	return nil
}

func (r *RegisterFeedsUsecase) autoSubscribeUser(ctx context.Context, feedLinkID *string) error {
	if r.subscriptionPort == nil || feedLinkID == nil {
		return nil
	}
	userCtx, err := domain.GetUserFromContext(ctx)
	if err == nil {
		parsedID, parseErr := uuid.Parse(*feedLinkID)
		if parseErr != nil {
			logger.Logger.ErrorContext(ctx, "Invalid feed link ID for auto-subscribe", "feed_link_id", *feedLinkID, "error", parseErr)
			return fmt.Errorf("failed to subscribe user to feed: invalid feed link id: %w", parseErr)
		}
		if subErr := r.subscriptionPort.Subscribe(ctx, userCtx.UserID, parsedID); subErr != nil {
			logger.Logger.ErrorContext(ctx, "Auto-subscribe failed", "user_id", userCtx.UserID, "feed_link_id", parsedID, "error", subErr)
			return fmt.Errorf("failed to subscribe user to feed: %w", subErr)
		}
	}
	return nil
}
