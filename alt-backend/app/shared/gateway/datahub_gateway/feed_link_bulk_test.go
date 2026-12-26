package datahub_gateway

import (
	"context"
	"testing"
	"time"

	"alt/domain"
	datahubv1 "alt/gen/proto/services/datahub/v1"
	"alt/utils/safeconv"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeBulkFeedLinkClient struct {
	feedLinkDataHubClient
	gotUserHeader string
	gotURLs       []string
}

func (f *fakeBulkFeedLinkClient) BulkRegisterFeedLinks(_ context.Context, req *connect.Request[datahubv1.BulkRegisterFeedLinksRequest]) (*connect.Response[datahubv1.BulkRegisterFeedLinksResponse], error) {
	f.gotUserHeader = req.Header().Get("X-Alt-User-Id")
	f.gotURLs = req.Msg.GetUrls()
	return connect.NewResponse(&datahubv1.BulkRegisterFeedLinksResponse{
		Registered: safeconv.Int32(len(f.gotURLs)),
	}), nil
}

func TestFeedLinkGateway_RegisterFeedLinkBulk_SendsUserHeaderAndRequiresUser(t *testing.T) {
	userID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	urls := []string{"https://example.com/feed.xml"}
	client := &fakeBulkFeedLinkClient{}
	gw := &FeedLinkGateway{client: client}

	_, err := gw.RegisterFeedLinkBulk(context.Background(), urls)
	require.Error(t, err)
	assert.Empty(t, client.gotURLs)

	ctx := domain.SetUserContext(context.Background(), &domain.UserContext{
		UserID:    userID,
		Email:     "u@example.com",
		Role:      domain.UserRoleUser,
		TenantID:  userID,
		ExpiresAt: time.Now().Add(time.Hour),
	})
	result, err := gw.RegisterFeedLinkBulk(ctx, urls)
	require.NoError(t, err)
	assert.Equal(t, urls, client.gotURLs)
	assert.Equal(t, userID.String(), client.gotUserHeader)
	assert.Equal(t, 1, result.Imported)
}
