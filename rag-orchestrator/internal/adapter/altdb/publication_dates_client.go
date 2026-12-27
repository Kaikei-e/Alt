package altdb

import (
	"context"
	"log/slog"
	"sync"
	"time"

	datahubv1 "alt/gen/proto/services/datahub/v1"
	"alt/gen/proto/services/datahub/v1/datahubv1connect"

	"connectrpc.com/connect"
	"golang.org/x/sync/errgroup"
)

const (
	publicationDatesConcurrency = 4
	publicationDatesTimeout     = 3 * time.Second
)

// DataHubPublicationDatesClient implements domain.PublicationDates on top of
// services.datahub.v1.DataHubService/GetArticleByID, the RPC whose published_at
// is the source publication date. BatchGetArticlesByIDs and ListRecentArticles
// put the save time in the same field.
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
// A failed lookup is logged and leaves its article undated.
func (c *DataHubPublicationDatesClient) PublicationDates(ctx context.Context, articleIDs []string) map[string]time.Time {
	ctx, cancel := context.WithTimeout(ctx, publicationDatesTimeout)
	defer cancel()

	var (
		mu       sync.Mutex
		firstErr error
		failed   int
		dates    = make(map[string]time.Time, len(articleIDs))
		asked    = make(map[string]struct{}, len(articleIDs))
		g        errgroup.Group
	)
	g.SetLimit(publicationDatesConcurrency)
	for _, id := range articleIDs {
		if _, dup := asked[id]; dup || id == "" {
			continue
		}
		asked[id] = struct{}{}
		g.Go(func() error {
			resp, err := c.client.GetArticleByID(ctx, connect.NewRequest(&datahubv1.GetArticleByIDRequest{ArticleId: id}))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case connect.CodeOf(err) == connect.CodeNotFound:
			case err != nil:
				failed++
				if firstErr == nil {
					firstErr = err
				}
			case resp.Msg.GetArticle().GetPublishedAt() != nil:
				dates[id] = resp.Msg.GetArticle().GetPublishedAt().AsTime()
			}
			return nil
		})
	}
	_ = g.Wait()

	if failed > 0 {
		c.logger.Warn("publication_dates_lookup_failed",
			slog.Int("failed", failed),
			slog.Int("asked", len(asked)),
			slog.String("error", firstErr.Error()))
	}
	return dates
}
