package datahub_gateway

import (
	"context"
	"testing"

	datahubv1 "alt/gen/proto/services/datahub/v1"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubFeedLinkDomainClient struct {
	feedLinkDataHubClient
	gotIncludeRecent bool
}

func (s *stubFeedLinkDomainClient) ListFeedLinkDomains(_ context.Context, req *connect.Request[datahubv1.ListFeedLinkDomainsRequest]) (*connect.Response[datahubv1.ListFeedLinkDomainsResponse], error) {
	s.gotIncludeRecent = req.Msg.GetIncludeRecentContent()
	return connect.NewResponse(&datahubv1.ListFeedLinkDomainsResponse{
		Domains: []*datahubv1.FeedLinkDomain{{Domain: "example.com", Scheme: "https"}},
	}), nil
}

func TestFeedLinkGateway_ListFeedLinkDomains_ForwardsFlag(t *testing.T) {
	for _, include := range []bool{false, true} {
		client := &stubFeedLinkDomainClient{}
		gw := &FeedLinkGateway{client: client}

		domains, err := gw.ListFeedLinkDomains(t.Context(), include)
		require.NoError(t, err)
		require.Len(t, domains, 1)
		assert.Equal(t, include, client.gotIncludeRecent)
	}
}
