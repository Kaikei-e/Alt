package altdb

import (
	"context"
	"errors"
	"testing"

	datahubv1 "alt/gen/proto/services/datahub/v1"
	"alt/gen/proto/services/datahub/v1/datahubv1connect"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubAIMaterialHostsClient struct {
	datahubv1connect.DataHubServiceClient
	response *datahubv1.ListAIMaterialHostsResponse
	err      error
	called   bool
}

func (s *stubAIMaterialHostsClient) ListAIMaterialHosts(
	_ context.Context,
	_ *connect.Request[datahubv1.ListAIMaterialHostsRequest],
) (*connect.Response[datahubv1.ListAIMaterialHostsResponse], error) {
	s.called = true
	if s.err != nil {
		return nil, s.err
	}
	return connect.NewResponse(s.response), nil
}

func TestNewDataHubAIMaterialHostsClient_PanicsOnNilDeps(t *testing.T) {
	assert.Panics(t, func() {
		NewDataHubAIMaterialHostsClient(nil, testLogger())
	})
	assert.Panics(t, func() {
		NewDataHubAIMaterialHostsClient(&stubAIMaterialHostsClient{}, nil)
	})
}

func TestDataHubAIMaterialHostsClient_ListAIMaterialHosts(t *testing.T) {
	stub := &stubAIMaterialHostsClient{
		response: &datahubv1.ListAIMaterialHostsResponse{
			Hosts: []string{"example.com", "news.example.org"},
		},
	}
	client := NewDataHubAIMaterialHostsClient(stub, testLogger())

	hosts, err := client.ListAIMaterialHosts(context.Background())
	require.NoError(t, err)
	assert.True(t, stub.called)
	assert.Equal(t, []string{"example.com", "news.example.org"}, hosts)
}

func TestDataHubAIMaterialHostsClient_ListAIMaterialHosts_PropagatesError(t *testing.T) {
	wantErr := errors.New("rpc unavailable")
	stub := &stubAIMaterialHostsClient{err: wantErr}
	client := NewDataHubAIMaterialHostsClient(stub, testLogger())

	hosts, err := client.ListAIMaterialHosts(context.Background())
	require.ErrorIs(t, err, wantErr)
	assert.Nil(t, hosts)
}
