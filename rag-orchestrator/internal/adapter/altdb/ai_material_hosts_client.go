package altdb

import (
	"context"
	"fmt"
	"log/slog"

	datahubv1 "alt/gen/proto/services/datahub/v1"
	"alt/gen/proto/services/datahub/v1/datahubv1connect"

	"rag-orchestrator/internal/domain"

	"connectrpc.com/connect"
)

// DataHubAIMaterialHostsClient implements domain.AIMaterialHostsClient over DataHubService.
type DataHubAIMaterialHostsClient struct {
	client datahubv1connect.DataHubServiceClient
	logger *slog.Logger
}

var _ domain.AIMaterialHostsClient = (*DataHubAIMaterialHostsClient)(nil)

// NewDataHubAIMaterialHostsClient creates a client for ListAIMaterialHosts.
func NewDataHubAIMaterialHostsClient(client datahubv1connect.DataHubServiceClient, logger *slog.Logger) *DataHubAIMaterialHostsClient {
	if client == nil {
		panic("NewDataHubAIMaterialHostsClient: client must not be nil")
	}
	if logger == nil {
		panic("NewDataHubAIMaterialHostsClient: logger must not be nil")
	}
	return &DataHubAIMaterialHostsClient{client: client, logger: logger}
}

// ListAIMaterialHosts returns the hosts whose text AI features may use.
func (c *DataHubAIMaterialHostsClient) ListAIMaterialHosts(ctx context.Context) ([]string, error) {
	resp, err := c.client.ListAIMaterialHosts(ctx, connect.NewRequest(&datahubv1.ListAIMaterialHostsRequest{}))
	if err != nil {
		return nil, fmt.Errorf("ListAIMaterialHosts RPC failed: %w", err)
	}
	return resp.Msg.GetHosts(), nil
}
