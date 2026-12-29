package source_use_usecase

import (
	"context"
	"errors"
	"testing"

	"alt/domain"
	"alt/orchestrator/port/source_use_port"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubDomainReader struct {
	sd  *domain.ScrapingDomain
	err error
}

func (s stubDomainReader) GetByDomain(_ context.Context, _ string) (*domain.ScrapingDomain, error) {
	return s.sd, s.err
}

func TestUsecase_CheckRequestedSummary(t *testing.T) {
	t.Run("no record means available", func(t *testing.T) {
		uc := NewUsecase(stubDomainReader{})
		require.NoError(t, uc.CheckRequestedSummary(t.Context(), "https://example.com/a"))
	})

	t.Run("follow_site and on_request are available", func(t *testing.T) {
		for _, use := range []domain.AIUse{domain.AIUseFollowSite, domain.AIUseOnRequest} {
			uc := NewUsecase(stubDomainReader{sd: &domain.ScrapingDomain{AIUse: use}})
			require.NoError(t, uc.CheckRequestedSummary(t.Context(), "https://example.com/a"))
		}
	})

	t.Run("off returns ErrReadingOnly", func(t *testing.T) {
		uc := NewUsecase(stubDomainReader{sd: &domain.ScrapingDomain{AIUse: domain.AIUseOff}})
		err := uc.CheckRequestedSummary(t.Context(), "https://example.com/a")
		require.ErrorIs(t, err, source_use_port.ErrReadingOnly)
	})

	t.Run("lookup error returns ErrPolicyUnavailable", func(t *testing.T) {
		uc := NewUsecase(stubDomainReader{err: errors.New("db down")})
		err := uc.CheckRequestedSummary(t.Context(), "https://example.com/a")
		require.ErrorIs(t, err, source_use_port.ErrPolicyUnavailable)
	})
}

func TestUsecase_IsSummaryUnavailable(t *testing.T) {
	t.Run("no record returns false", func(t *testing.T) {
		uc := NewUsecase(stubDomainReader{})
		got, err := uc.IsSummaryUnavailable(t.Context(), "https://example.com/a")
		require.NoError(t, err)
		assert.False(t, got)
	})

	t.Run("off returns true", func(t *testing.T) {
		uc := NewUsecase(stubDomainReader{sd: &domain.ScrapingDomain{AIUse: domain.AIUseOff}})
		got, err := uc.IsSummaryUnavailable(t.Context(), "https://example.com/a")
		require.NoError(t, err)
		assert.True(t, got)
	})

	t.Run("lookup error is surfaced", func(t *testing.T) {
		uc := NewUsecase(stubDomainReader{err: errors.New("timeout")})
		got, err := uc.IsSummaryUnavailable(t.Context(), "https://example.com/a")
		require.Error(t, err)
		assert.False(t, got)
	})
}

func TestNewUsecase_PanicsWhenReaderNil(t *testing.T) {
	assert.Panics(t, func() { NewUsecase(nil) })
}
