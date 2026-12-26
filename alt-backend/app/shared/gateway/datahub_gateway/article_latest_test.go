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

type fakeLatestArticleClient struct {
	articleDataHubClient
	gotUserHeader string
	gotFeedID     string
}

func (f *fakeLatestArticleClient) GetLatestArticleByFeedID(_ context.Context, req *connect.Request[datahubv1.GetLatestArticleByFeedIDRequest]) (*connect.Response[datahubv1.GetLatestArticleByFeedIDResponse], error) {
	f.gotUserHeader = req.Header().Get("X-Alt-User-Id")
	f.gotFeedID = req.Msg.GetFeedId()
	return connect.NewResponse(&datahubv1.GetLatestArticleByFeedIDResponse{}), nil
}

func TestLatestArticleGateway_FetchLatestArticleByFeedID_SendsUserHeaderAndRequiresUser(t *testing.T) {
	feedID := uuid.New()
	userID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	client := &fakeLatestArticleClient{}
	gw := &LatestArticleGateway{client: client}

	_, err := gw.FetchLatestArticleByFeedID(context.Background(), feedID)
	require.Error(t, err)
	assert.Empty(t, client.gotFeedID)

	ctx := domain.SetUserContext(context.Background(), &domain.UserContext{
		UserID:    userID,
		Email:     "u@example.com",
		Role:      domain.UserRoleUser,
		TenantID:  userID,
		ExpiresAt: time.Now().Add(time.Hour),
	})
	_, err = gw.FetchLatestArticleByFeedID(ctx, feedID)
	require.NoError(t, err)
	assert.Equal(t, feedID.String(), client.gotFeedID)
	assert.Equal(t, userID.String(), client.gotUserHeader)
}
