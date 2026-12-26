//go:build integration

package datahub_capability_gateway

import (
	"fmt"
	"testing"
	"time"

	"alt/shared/driver/alt_db"
	"alt/test_utils/pgtest"
	"alt/utils/logger"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFeedLinkGateway_BulkRegister_500FeedsPG(t *testing.T) {
	logger.InitLogger()
	pool := pgtest.NewDB(t)
	gw := NewFeedLinkGateway(alt_db.NewAltDBRepository(pool))
	userID := uuid.New()
	ctx := feedLinkUserCtx(userID)

	urls := make([]string, 500)
	for i := range urls {
		urls[i] = fmt.Sprintf("https://example.com/feed-%03d.xml", i)
	}

	firstStart := time.Now()
	registered, skipped, failed, err := gw.BulkRegister(ctx, urls)
	firstElapsed := time.Since(firstStart)
	require.NoError(t, err)
	assert.Equal(t, 500, registered)
	assert.Equal(t, 0, skipped)
	assert.Empty(t, failed)

	secondStart := time.Now()
	registered, skipped, failed, err = gw.BulkRegister(ctx, urls)
	secondElapsed := time.Since(secondStart)
	require.NoError(t, err)
	assert.Equal(t, 0, registered)
	assert.Equal(t, 500, skipped)
	assert.Empty(t, failed)

	var subCount int
	err = pool.QueryRow(t.Context(), `SELECT COUNT(*) FROM user_feed_subscriptions WHERE user_id = $1`, userID).Scan(&subCount)
	require.NoError(t, err)
	assert.Equal(t, 500, subCount)

	t.Logf("BulkRegister 500 feeds: first=%s second=%s", firstElapsed, secondElapsed)
}
