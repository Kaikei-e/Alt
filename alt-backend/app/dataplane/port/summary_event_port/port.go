// Package summary_event_port is the summary event relay's view of summary_versions.
package summary_event_port

import (
	"context"

	"alt/domain"

	"github.com/google/uuid"
)

// OwedSummaryVersionPort reads and clears the summary events still to be sent.
type OwedSummaryVersionPort interface {
	// ListOwedSummaryVersions returns, newest first, only the newest version of an article that has a saved summary.
	ListOwedSummaryVersions(ctx context.Context, limit int) ([]domain.OwedSummaryVersion, error)
	// SettleSummaryVersionEvent is the last step: a settled version is never offered again.
	SettleSummaryVersionEvent(ctx context.Context, summaryVersionID uuid.UUID) error
}
