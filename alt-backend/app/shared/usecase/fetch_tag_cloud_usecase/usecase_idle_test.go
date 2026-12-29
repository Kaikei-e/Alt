package fetch_tag_cloud_usecase

import (
	"alt/domain"
	"alt/utils/logger"
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchTagCloudUsecase_AnswersAtOnceAfterDaysUnused(t *testing.T) {
	logger.InitLogger()
	ctx := domain.SetUserContext(context.Background(), &domain.UserContext{
		UserID: uuid.New(), Email: "test@example.com", Role: domain.UserRoleUser, ExpiresAt: time.Now().Add(time.Hour),
	})
	recomputed := make(chan struct{})
	port := &mockFetchTagCloudPort{}
	port.fetchFn = func(context.Context, int) ([]*domain.TagCloudItem, error) {
		if port.callCount.Load() == 1 {
			return []*domain.TagCloudItem{{TagName: "AI", ArticleCount: 100}}, nil
		}
		defer close(recomputed)
		return []*domain.TagCloudItem{{TagName: "AI", ArticleCount: 200}}, nil
	}
	var clock atomic.Int64
	usecase := NewFetchTagCloudUsecase(port, 30*time.Minute)
	usecase.now = func() time.Time { return time.Unix(clock.Load(), 0) }

	_, _, err := usecase.Execute(ctx, 300)
	require.NoError(t, err)
	clock.Store(int64((6 * 24 * time.Hour).Seconds()))

	items, _, err := usecase.Execute(ctx, 300)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, 100, items[0].ArticleCount, "the stored cloud is shown while a new one is computed")
	<-recomputed
}
