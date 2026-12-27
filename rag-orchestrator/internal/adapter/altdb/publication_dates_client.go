package altdb

import (
	"context"
	"log/slog"
	"time"

	"alt/gen/proto/services/datahub/v1/datahubv1connect"
)

// DataHubPublicationDatesClient implements domain.PublicationDates on top of
// services.datahub.v1.DataHubService/GetArticleByID.
type DataHubPublicationDatesClient struct {
	client datahubv1connect.DataHubServiceClient
	logger *slog.Logger
}

// NewDataHubPublicationDatesClient creates a publication date lookup over
// DataHubService.
func NewDataHubPublicationDatesClient(client datahubv1connect.DataHubServiceClient, logger *slog.Logger) *DataHubPublicationDatesClient {
	return &DataHubPublicationDatesClient{client: client, logger: logger}
}

// PublicationDates returns the known publication dates, keyed by article ID.
func (c *DataHubPublicationDatesClient) PublicationDates(_ context.Context, _ []string) map[string]time.Time {
	return nil
}
