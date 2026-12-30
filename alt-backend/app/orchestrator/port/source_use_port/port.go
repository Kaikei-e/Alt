package source_use_port

import (
	"context"
	"errors"
	"fmt"

	"alt/domain"
)

var (
	ErrReadingOnly       = errors.New("this source is for reading only")
	ErrPolicyUnavailable = errors.New("source policy unavailable")
)

const (
	RefusalHeader   = "X-Alt-Refusal"
	RefusalReadOnly = "reading-only"
	ReadingOnlyMsg  = "this source is for reading only"
)

type PolicyUnavailableError struct {
	Host  string
	Cause error
}

func (e *PolicyUnavailableError) Error() string {
	return fmt.Sprintf("source policy lookup failed for %s: %v", e.Host, e.Cause)
}

func (e *PolicyUnavailableError) Unwrap() error {
	return ErrPolicyUnavailable
}

type DomainPolicyReader interface {
	GetByDomain(ctx context.Context, domain string) (*domain.ScrapingDomain, error)
}

type SourceUsePort interface {
	CheckRequestedSummary(ctx context.Context, rawURL string) error
	IsSummaryUnavailable(ctx context.Context, rawURL string) (bool, error)
}
