package source_use_usecase

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"alt/orchestrator/port/source_use_port"
)

type Usecase struct {
	domains source_use_port.DomainPolicyReader
}

func NewUsecase(domains source_use_port.DomainPolicyReader) *Usecase {
	if domains == nil {
		panic("source_use_usecase: domain policy reader is required")
	}
	return &Usecase{domains: domains}
}

var _ source_use_port.SourceUsePort = (*Usecase)(nil)

func (u *Usecase) CheckRequestedSummary(ctx context.Context, rawURL string) error {
	host, err := parseHost(rawURL)
	if err != nil {
		return &source_use_port.PolicyUnavailableError{Host: rawURL, Cause: err}
	}
	sd, err := u.domains.GetByDomain(ctx, host)
	if err != nil {
		return &source_use_port.PolicyUnavailableError{Host: host, Cause: err}
	}
	if !sd.AcceptsRequestedSummary() {
		return source_use_port.ErrReadingOnly
	}
	return nil
}

func (u *Usecase) IsSummaryUnavailable(ctx context.Context, rawURL string) (bool, error) {
	host, err := parseHost(rawURL)
	if err != nil {
		return false, err
	}
	sd, err := u.domains.GetByDomain(ctx, host)
	if err != nil {
		return false, err
	}
	return !sd.AcceptsRequestedSummary(), nil
}

func parseHost(rawURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", fmt.Errorf("parse url: %w", err)
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return "", fmt.Errorf("url has no hostname")
	}
	return host, nil
}
