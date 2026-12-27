// Package middleware provides Connect-RPC interceptors for authentication and other cross-cutting concerns.
package middleware

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"alt-butterfly-facade/internal/domain"
)

const (
	// BackendTokenHeader is the header name for the backend authentication token.
	// #nosec G101 -- HTTP header name constant, not a credential.
	BackendTokenHeader = "X-Alt-Backend-Token"
)

var (
	errMissingToken    = errors.New("missing backend token")
	errInvalidToken    = errors.New("invalid backend token")
	errInvalidClaims   = errors.New("invalid claims")
	errInvalidIssuer   = errors.New("invalid issuer")
	errInvalidAudience = errors.New("invalid audience")
)

// BackendClaims represents the JWT claims for backend authentication.
type BackendClaims struct {
	Email    string `json:"email"`
	Role     string `json:"role"`
	Sid      string `json:"sid"`
	TenantID string `json:"tenant_id,omitempty"`
	jwt.RegisteredClaims
}

// AuthInterceptor provides JWT authentication for Connect-RPC handlers.
type AuthInterceptor struct {
	logger   *slog.Logger
	key      ed25519.PublicKey
	issuer   string
	audience string
}

// NewAuthInterceptor creates a new authentication interceptor.
//
// The verify key is mandatory: a missing key is indistinguishable from a
// missing wiring/config step (vs. "auth intentionally disabled"), so this
// fails closed at startup instead of constructing an interceptor that would
// silently reject every request. The issuer and the audience are mandatory too:
// an empty one would accept a token that names no issuer or audience.
func NewAuthInterceptor(logger *slog.Logger, key ed25519.PublicKey, issuer, audience string) *AuthInterceptor {
	if len(key) != ed25519.PublicKeySize {
		if logger != nil {
			logger.Error("JWT verify key is missing or not an Ed25519 public key; refusing to start (fail-closed)")
		}
		panic("alt-butterfly-facade: JWT backend token verify key is missing or not Ed25519; refusing to start auth interceptor (fail-closed)")
	}
	if strings.TrimSpace(issuer) == "" || strings.TrimSpace(audience) == "" {
		panic("alt-butterfly-facade: BACKEND_TOKEN_ISSUER and BACKEND_TOKEN_AUDIENCE must not be blank; refusing to start auth interceptor (fail-closed)")
	}
	return &AuthInterceptor{
		logger:   logger,
		key:      key,
		issuer:   issuer,
		audience: audience,
	}
}

func parseClaimID(name, value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return uuid.Nil, fmt.Errorf("invalid %s in token: %w", name, err)
	}
	if id == uuid.Nil {
		return uuid.Nil, fmt.Errorf("invalid %s in token: nil UUID", name)
	}
	return id, nil
}

// ValidateToken validates the JWT token and returns user context.
// Token expiry is enforced by jwt.ParseWithClaims (RegisteredClaims.ExpiresAt);
// callers do not need a separate domain.UserContext expiry re-check.
func (a *AuthInterceptor) ValidateToken(tokenStr string) (*domain.UserContext, error) {
	if tokenStr == "" {
		return nil, errMissingToken
	}

	// Parse and validate token
	parsed, err := jwt.ParseWithClaims(
		tokenStr,
		&BackendClaims{},
		func(token *jwt.Token) (interface{}, error) {
			if _, ok := token.Method.(*jwt.SigningMethodEd25519); !ok {
				return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
			}
			return a.key, nil
		},
		jwt.WithExpirationRequired(),
		jwt.WithValidMethods([]string{"EdDSA"}),
	)

	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidToken, err)
	}

	if !parsed.Valid {
		return nil, errInvalidToken
	}

	claims, ok := parsed.Claims.(*BackendClaims)
	if !ok {
		return nil, errInvalidClaims
	}

	// Verify issuer
	if claims.Issuer != a.issuer {
		return nil, errInvalidIssuer
	}

	// Verify audience
	audienceMatch := false
	for _, aud := range claims.Audience {
		if aud == a.audience {
			audienceMatch = true
			break
		}
	}
	if !audienceMatch {
		return nil, errInvalidAudience
	}

	// Parse user ID
	userID, err := parseClaimID("user ID", claims.Subject)
	if err != nil {
		return nil, err
	}

	tenantID := userID
	if claims.TenantID != "" {
		if tenantID, err = parseClaimID("tenant ID", claims.TenantID); err != nil {
			return nil, err
		}
	}

	// Get expiration and issued-at times
	var expiresAt, loginAt time.Time
	if claims.ExpiresAt != nil {
		expiresAt = claims.ExpiresAt.Time
	}
	if claims.IssuedAt != nil {
		loginAt = claims.IssuedAt.Time
	}

	return &domain.UserContext{
		UserID:    userID,
		Email:     claims.Email,
		Role:      claims.Role,
		TenantID:  tenantID,
		SessionID: claims.Sid,
		LoginAt:   loginAt,
		ExpiresAt: expiresAt,
	}, nil
}

// GetRawToken extracts the raw token from the request header.
func (a *AuthInterceptor) GetRawToken(header http.Header) string {
	return header.Get(BackendTokenHeader)
}

// Interceptor returns a connect.ServerInterceptor for use with Connect handlers.
func (a *AuthInterceptor) Interceptor() connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			var rawToken string
			if callInfo, ok := connect.CallInfoForServerContext(ctx); ok {
				rawToken = callInfo.RequestHeader().Get(BackendTokenHeader)
			}

			userCtx, err := a.ValidateToken(rawToken)
			if err != nil {
				a.logError("rpc auth failed", err)
				return a.toConnectError(err)
			}

			ctx = domain.SetUserContext(ctx, userCtx)
			return next(ctx, spec, stream)
		}
	}
}

// toConnectError converts authentication errors to Connect errors.
func (a *AuthInterceptor) toConnectError(err error) *connect.Error {
	switch {
	case errors.Is(err, errMissingToken):
		return connect.NewError(connect.CodeUnauthenticated, "missing backend token")
	case errors.Is(err, errInvalidToken), errors.Is(err, errInvalidClaims):
		return connect.NewError(connect.CodeUnauthenticated, "invalid backend token")
	case errors.Is(err, errInvalidIssuer), errors.Is(err, errInvalidAudience):
		return connect.NewError(connect.CodeUnauthenticated, "invalid token issuer or audience")
	default:
		return connect.NewError(connect.CodeUnauthenticated, "authentication failed")
	}
}

// logError logs authentication errors.
func (a *AuthInterceptor) logError(msg string, err error) {
	if a.logger != nil {
		a.logger.Error(msg, "error", err)
	}
}
