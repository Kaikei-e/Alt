package job

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"alt/domain"
	"alt/orchestrator/driver/models"
	"alt/utils/logger"

	"github.com/google/uuid"
	"github.com/mmcdole/gofeed"
	"github.com/stretchr/testify/require"
)

// dataHubLikeStore refuses a whole request the way alt-data-hub does.
type dataHubLikeStore struct {
	FeedCollectorStore
	saved   []models.Feed
	refuses string
}

func (s *dataHubLikeStore) RegisterMultipleFeeds(_ context.Context, feeds []models.Feed) ([]string, error) {
	for _, feed := range feeds {
		if strings.TrimSpace(feed.WebsiteURL) == "" {
			return nil, errors.New("invalid_argument: website_url is required")
		}
		if feed.FeedLinkID != nil && *feed.FeedLinkID == s.refuses {
			return nil, errors.New("internal: constraint violated")
		}
	}
	s.saved = append(s.saved, feeds...)
	return make([]string, len(feeds)), nil
}

func (s *dataHubLikeStore) urls() []string {
	urls := make([]string, 0, len(s.saved))
	for _, feed := range s.saved {
		urls = append(urls, feed.WebsiteURL)
	}
	return urls
}

func collected(feedLinkID string, items ...*gofeed.Item) []*domain.FeedItem {
	converted := ConvertFeedToFeedItem([]*gofeed.Feed{{Items: items}})
	for _, item := range converted {
		item.FeedLinkID = &feedLinkID
	}
	return converted
}

func TestRegisterCollectedItems_AnItemWithoutALinkCostsOnlyItself(t *testing.T) {
	logger.InitLogger()
	feedA, feedB := uuid.NewString(), uuid.NewString()
	store := &dataHubLikeStore{}

	items := append(
		collected(feedA,
			&gofeed.Item{Title: "first", Link: "https://a.example.com/1"},
			&gofeed.Item{Title: "no link, opaque guid", GUID: "tag:a.example.com,2026:2"},
			&gofeed.Item{Title: "no link, permalink guid", GUID: "https://a.example.com/3"},
			&gofeed.Item{Title: "relative link", Link: "/4"},
		),
		collected(feedB, &gofeed.Item{Title: "other feed", Link: "https://b.example.com/1"})...)

	require.NoError(t, registerCollectedItems(t.Context(), store, items))
	require.Equal(t, []string{"https://a.example.com/1", "https://a.example.com/3", "https://b.example.com/1"}, store.urls())
}

func TestRegisterCollectedItems_OneFeedFailingLeavesTheOthersSaved(t *testing.T) {
	logger.InitLogger()
	broken, healthy := uuid.NewString(), uuid.NewString()
	store := &dataHubLikeStore{refuses: broken}

	items := append(
		collected(broken, &gofeed.Item{Title: "refused", Link: "https://a.example.com/1"}),
		collected(healthy, &gofeed.Item{Title: "kept", Link: "https://b.example.com/1"})...)

	err := registerCollectedItems(t.Context(), store, items)
	require.ErrorContains(t, err, broken, "the job still has to report the feed it could not save")
	require.Equal(t, []string{"https://b.example.com/1"}, store.urls())
}

func TestRegisterCollectedItems_DropsWhatTheStoreCannotHold(t *testing.T) {
	logger.InitLogger()
	store := &dataHubLikeStore{}
	items := collected(uuid.NewString(), &gofeed.Item{
		Title: "nul\x00 and broken \xff byte", Description: "body\x00\xfe", Link: "https://a.example.com/1",
	})

	require.NoError(t, registerCollectedItems(t.Context(), store, items))
	require.Equal(t, "nul and broken  byte", store.saved[0].Title)
	require.Equal(t, "body", store.saved[0].Description)
	require.WithinDuration(t, time.Now(), store.saved[0].PubDate, time.Minute)
}

func TestRegisterCollectedItems_StopsWhenTheJobIsCancelled(t *testing.T) {
	logger.InitLogger()
	store := &dataHubLikeStore{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := registerCollectedItems(ctx, store, collected(uuid.NewString(), &gofeed.Item{Title: "late", Link: "https://a.example.com/1"}))
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, store.saved)
}
