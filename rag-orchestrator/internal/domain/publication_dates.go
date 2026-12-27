package domain

import (
	"context"
	"time"
)

// PublicationDates looks up when articles were published at their source.
//
// The result holds only the articles whose publication date is known. A missing
// entry means "unknown" and must stay unknown: the save time and the index time
// are not publication dates (ADR-001212).
type PublicationDates interface {
	PublicationDates(ctx context.Context, articleIDs []string) map[string]time.Time
}
