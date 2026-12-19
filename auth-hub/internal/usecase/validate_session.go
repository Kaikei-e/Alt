package usecase

import (
	"context"
	"fmt"
	"log/slog"

	"auth-hub/internal/domain"
)

// ValidateSession orchestrates session validation with cache-through strategy.
type ValidateSession struct {
	validator domain.SessionValidator
	cache     domain.SessionCache
	logger    *slog.Logger
}

// NewValidateSession creates a new ValidateSession usecase.
func NewValidateSession(v domain.SessionValidator, c domain.SessionCache, l *slog.Logger) *ValidateSession {
	return &ValidateSession{validator: v, cache: c, logger: l}
}

// Execute validates the session identified by cookieValue.
// Returns the identity with TenantID set (single-tenant: TenantID == UserID).
// cookieValue is the bearer credential and is used only as the in-process cache
// key; the SessionID that leaves this usecase is the identity provider's stable
// session id, because it ends up in the sid claim of a token downstream services
// can read.
func (uc *ValidateSession) Execute(ctx context.Context, cookieValue string) (*domain.Identity, error) {
	// Check cache first
	if cached, found := uc.cache.Get(cookieValue); found {
		return &domain.Identity{
			UserID:    cached.UserID,
			TenantID:  cached.TenantID,
			Email:     cached.Email,
			Role:      cached.Role,
			SessionID: cached.SessionID,
			ExpiresAt: cached.ExpiresAt,
		}, nil
	}

	// Cache miss – validate with Kratos
	fullCookie := fmt.Sprintf("ory_kratos_session=%s", cookieValue)
	identity, err := uc.validator.ValidateSession(ctx, fullCookie)
	if err != nil {
		return nil, err
	}

	// Store in cache (single-tenant: TenantID == UserID). Role must be cached
	// too, otherwise the next cache-hit call silently drops it and downgrades
	// an admin's backend JWT to the default "user" role (see
	// TestValidateSession_AdminRole_CacheHit).
	uc.cache.Set(cookieValue, domain.CachedSession{
		UserID:    identity.UserID,
		TenantID:  identity.UserID,
		Email:     identity.Email,
		Role:      identity.Role,
		SessionID: identity.SessionID,
		CreatedAt: identity.CreatedAt,
		ExpiresAt: identity.ExpiresAt,
	})

	identity.TenantID = identity.UserID // Single-tenant fallback
	return identity, nil
}
