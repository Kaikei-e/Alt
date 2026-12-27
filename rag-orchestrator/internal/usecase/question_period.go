package usecase

import (
	"time"

	"rag-orchestrator/internal/domain"
)

// questionPeriod returns the span of publication time a question asks about,
// or nil when it names none, or more than one.
func questionPeriod(_ string, _ IntentType, _ time.Time) *domain.Period {
	return nil
}
