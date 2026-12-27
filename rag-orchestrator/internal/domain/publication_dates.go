package domain

import (
	"context"
	"time"
)

// PublicationDates looks up source publication dates. A missing entry means unknown and must stay so: save and index times are not dates (ADR-001212).
type PublicationDates interface {
	PublicationDates(ctx context.Context, articleIDs []string) map[string]time.Time
}
