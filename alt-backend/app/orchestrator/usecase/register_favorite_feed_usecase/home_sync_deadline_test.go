package register_favorite_feed_usecase

import (
	"alt/domain"
	"alt/mocks"
	"alt/utils/logger"
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestRegisterFavoriteFeedUsecase_SavedFavoriteDoesNotWaitForHome(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		userID := uuid.New()
		mockGateway := mocks.NewMockRegisterFavoriteFeedPort(gomock.NewController(t))
		mockGateway.EXPECT().RegisterFavoriteFeed(gomock.Any(), "https://example.com/post-1", userID).Return(nil)
		origLogger := logger.Logger
		logger.Logger = slog.New(slog.DiscardHandler)
		defer func() { logger.Logger = origLogger }()

		u := NewRegisterFavoriteFeedUsecase(mockGateway).
			WithHomeOpen(&stubArticleLookup{article: &domain.ArticleContent{ID: "art-fav-1"}}, func(ctx context.Context, _, _ uuid.UUID, _ string) error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(time.Hour):
					return nil
				}
			})

		start := time.Now()
		require.NoError(t, u.Execute(authedContext(userID), "https://example.com/post-1"))
		assert.Equal(t, 2*time.Second, time.Since(start))
	})
}
