package reading_connections_read_gateway

import (
	"context"
	"time"

	"github.com/google/uuid"

	"alt/domain"
	"alt/orchestrator/port/reading_connections_read_port"
	"alt/shared/driver/sovereign_client"
	"alt/utils/safeconv"
)

type sovereignConnectionsClient interface {
	ListReadingConnections(ctx context.Context, userID uuid.UUID, originArticleIDs []uuid.UUID, thresholdVersion int32) (sovereign_client.ReadingConnectionsResult, error)
	ListRecentReadingSources(ctx context.Context, userID uuid.UUID, from, to time.Time, limit int32, newestFirst bool) ([]domain.ReadingSourceEntry, error)
}

// Gateway maps sovereign read-model rows to domain connection models.
type Gateway struct {
	client sovereignConnectionsClient
}

var (
	_ reading_connections_read_port.ListReadingConnectionsPort = (*Gateway)(nil)
	_ reading_connections_read_port.ListRecentReadsPort        = (*Gateway)(nil)
)

func NewGateway(client sovereignConnectionsClient) *Gateway {
	if client == nil {
		panic("reading_connections_read_gateway: sovereign client is required")
	}
	return &Gateway{client: client}
}

func (g *Gateway) ListReadingConnections(ctx context.Context, userID uuid.UUID, originArticleIDs []uuid.UUID, thresholdVersion int) (domain.ReadingConnectionsSnapshot, error) {
	res, err := g.client.ListReadingConnections(ctx, userID, originArticleIDs, safeconv.Int32(thresholdVersion))
	if err != nil {
		return domain.ReadingConnectionsSnapshot{}, err
	}
	snap := domain.ReadingConnectionsSnapshot{EvaluatedOriginArticleIDs: res.EvaluatedOriginArticleIDs}
	for _, r := range res.Connections {
		snap.Connections = append(snap.Connections, domain.ReadingConnection{
			OriginArticleID:  r.OriginArticleID,
			TargetArticleID:  r.TargetArticleID,
			ThresholdVersion: r.ThresholdVersion,
			Similarity:       r.Similarity,
			Representation:   r.Representation,
			Rank:             r.Rank,
			ProposedAt:       r.ProposedAt,
			Judgment:         r.Judgment,
			JudgedAt:         r.JudgedAt,
		})
	}
	return snap, nil
}

func (g *Gateway) ListRecentReads(ctx context.Context, userID uuid.UUID, from, to time.Time, limit int32) ([]domain.ReadingSourceEntry, error) {
	return g.client.ListRecentReadingSources(ctx, userID, from, to, limit, true)
}
