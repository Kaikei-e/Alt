// Package reading_connections_read_port holds the read-side ports for the
// article-connection feature: the sovereign read model of proposed
// connections and the recently read articles that seed them. Producers of
// connection events live elsewhere; this package only reads.
package reading_connections_read_port

import (
	"context"
	"time"

	"github.com/google/uuid"

	"alt/domain"
)

// ListReadingConnectionsPort reads proposed connections for origin articles at
// one threshold version.
type ListReadingConnectionsPort interface {
	ListReadingConnections(ctx context.Context, userID uuid.UUID, originArticleIDs []uuid.UUID, thresholdVersion int) (domain.ReadingConnectionsSnapshot, error)
}

// ListRecentReadsPort lists the articles that counted as read in [from, to],
// newest first, capped at limit.
type ListRecentReadsPort interface {
	ListRecentReads(ctx context.Context, userID uuid.UUID, from, to time.Time, limit int32) ([]domain.ReadingSourceEntry, error)
}
