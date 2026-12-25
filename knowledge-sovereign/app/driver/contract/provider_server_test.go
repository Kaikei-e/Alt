//go:build contract

package contract

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sovereignv1 "knowledge-sovereign/gen/proto/services/sovereign/v1"
	sovereignv1connect "knowledge-sovereign/gen/proto/services/sovereign/v1/sovereignv1connect"
)

func TestStartProviderServer_Stage3cRejectsBearerAndAcceptsWithoutAuth(t *testing.T) {
	port := startProviderServer(t, &fakeRepo{})
	client := sovereignv1connect.NewKnowledgeSovereignServiceClient(
		&http.Client{},
		fmt.Sprintf("http://127.0.0.1:%d", port),
	)

	withoutBearer := connect.NewRequest(&sovereignv1.GetActiveProjectionVersionRequest{})
	resp, err := client.GetActiveProjectionVersion(context.Background(), withoutBearer)
	require.NoError(t, err)
	assert.Equal(t, int32(1), resp.Msg.GetVersion().GetVersion())

	withOldBearer := connect.NewRequest(&sovereignv1.GetActiveProjectionVersionRequest{})
	withOldBearer.Header().Set("Authorization", "Bearer test-sovereign-event-token")
	_, err = client.GetActiveProjectionVersion(context.Background(), withOldBearer)
	require.Error(t, err)
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))

	withAnyBearer := connect.NewRequest(&sovereignv1.GetActiveProjectionVersionRequest{})
	withAnyBearer.Header().Set("Authorization", "Bearer wrong-token")
	_, err = client.GetActiveProjectionVersion(context.Background(), withAnyBearer)
	require.Error(t, err)
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))

	src, err := os.ReadFile("provider_server.go")
	require.NoError(t, err)
	assert.NotContains(t, string(src), "NewEventAuthInterceptor")
	assert.NotContains(t, string(src), "providerEventToken")
}
