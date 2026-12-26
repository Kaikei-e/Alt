package datahub_gateway

import (
	"context"
	"testing"
	"time"

	"alt/domain"
	datahubv1 "alt/gen/proto/services/datahub/v1"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeInoreaderSummariesClient struct {
	feedDataHubClient
	gotUserHeader string
	gotURLs       []string
}

func (f *fakeInoreaderSummariesClient) GetInoreaderSummariesByURLs(_ context.Context, req *connect.Request[datahubv1.GetInoreaderSummariesByURLsRequest]) (*connect.Response[datahubv1.GetInoreaderSummariesByURLsResponse], error) {
	f.gotUserHeader = req.Header().Get("X-Alt-User-Id")
	f.gotURLs = req.Msg.GetUrls()
	return connect.NewResponse(&datahubv1.GetInoreaderSummariesByURLsResponse{}), nil
}

func TestFeedGateway_FetchInoreaderSummariesByURLs_SendsUserHeaderAndRequiresUser(t *testing.T) {
	userID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	urls := []string{"https://example.com/post"}
	client := &fakeInoreaderSummariesClient{}
	gw := &FeedGateway{client: client}

	_, err := gw.FetchInoreaderSummariesByURLs(context.Background(), urls)
	require.Error(t, err)
	assert.Empty(t, client.gotURLs)

	ctx := domain.SetUserContext(context.Background(), &domain.UserContext{
		UserID:    userID,
		Email:     "u@example.com",
		Role:      domain.UserRoleUser,
		TenantID:  userID,
		ExpiresAt: time.Now().Add(time.Hour),
	})
	_, err = gw.FetchInoreaderSummariesByURLs(ctx, urls)
	require.NoError(t, err)
	assert.Equal(t, urls, client.gotURLs)
	assert.Equal(t, userID.String(), client.gotUserHeader)
}
