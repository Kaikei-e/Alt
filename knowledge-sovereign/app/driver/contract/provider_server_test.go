//go:build contract

package contract

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sovereignv1 "knowledge-sovereign/gen/proto/services/sovereign/v1"
	sovereignv1connect "knowledge-sovereign/gen/proto/services/sovereign/v1/sovereignv1connect"
)

func TestStartProviderServer_AcceptsWithAndWithoutBearer(t *testing.T) {
	port := startProviderServer(t, &fakeRepo{})
	client := sovereignv1connect.NewKnowledgeSovereignServiceClient(
		&http.Client{},
		fmt.Sprintf("http://127.0.0.1:%d", port),
	)

	withBearer := connect.NewRequest(&sovereignv1.GetActiveProjectionVersionRequest{})
	withBearer.Header().Set("Authorization", "Bearer test-sovereign-event-token")
	resp, err := client.GetActiveProjectionVersion(context.Background(), withBearer)
	require.NoError(t, err)
	assert.Equal(t, int32(1), resp.Msg.GetVersion().GetVersion())

	withoutBearer := connect.NewRequest(&sovereignv1.GetActiveProjectionVersionRequest{})
	resp, err = client.GetActiveProjectionVersion(context.Background(), withoutBearer)
	require.NoError(t, err)
	assert.Equal(t, int32(1), resp.Msg.GetVersion().GetVersion())

	wrongBearer := connect.NewRequest(&sovereignv1.GetActiveProjectionVersionRequest{})
	wrongBearer.Header().Set("Authorization", "Bearer wrong-token")
	_, err = client.GetActiveProjectionVersion(context.Background(), wrongBearer)
	require.Error(t, err)
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}
