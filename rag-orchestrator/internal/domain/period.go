package domain

import (
	"context"
	"time"
)

// Period is a span of publication time: From is inside it, To is not.
type Period struct {
	From time.Time
	To   time.Time
}

// Contains reports whether at falls in the period.
func (p Period) Contains(at time.Time) bool {
	return !at.Before(p.From) && at.Before(p.To)
}

// PeriodSearcher runs the lexical search over the articles published within a
// period only.
type PeriodSearcher interface {
	SearchPeriod(ctx context.Context, query string, period Period, limit int, userID string) ([]BM25SearchResult, error)
}
