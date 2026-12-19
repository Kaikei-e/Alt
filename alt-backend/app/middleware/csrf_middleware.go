package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"
)

// CSRFTokenUsecase defines the interface for CSRF token operations
type CSRFTokenUsecase interface {
	GenerateToken(ctx context.Context) (string, error)
	ValidateToken(ctx context.Context, token string) (bool, error)
}

// CSRFMiddleware creates middleware for CSRF protection
func CSRFMiddleware(usecase CSRFTokenUsecase) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			// Skip CSRF protection for non-state-changing methods and exempt endpoints
			if !isCSRFProtectedEndpoint(c.Request().Method, c.Request().URL.Path) {
				return next(c)
			}

			// Get CSRF token from header
			csrfToken := c.Request().Header.Get("X-CSRF-Token")
			if csrfToken == "" {
				return NewStructuredHTTPError(http.StatusForbidden, "CSRF token is required", map[string]any{
					"error":   "csrf_token_missing",
					"message": "CSRF token is required",
				})
			}

			// Validate CSRF token
			valid, err := usecase.ValidateToken(c.Request().Context(), csrfToken)
			if err != nil {
				return NewStructuredHTTPError(http.StatusInternalServerError, "Failed to validate CSRF token", map[string]any{
					"error":   "csrf_validation_error",
					"message": "Failed to validate CSRF token",
				})
			}

			if !valid {
				return NewStructuredHTTPError(http.StatusForbidden, "Invalid CSRF token", map[string]any{
					"error":   "csrf_token_invalid",
					"message": "Invalid CSRF token",
				})
			}

			// Token is valid, proceed with request
			return next(c)
		}
	}
}

// CSRFTokenHandler creates a handler for CSRF token generation endpoint
func CSRFTokenHandler(usecase CSRFTokenUsecase) echo.HandlerFunc {
	return func(c *echo.Context) error {
		token, err := usecase.GenerateToken(c.Request().Context())
		if err != nil {
			return NewStructuredHTTPError(http.StatusInternalServerError, "Failed to generate CSRF token", map[string]any{
				"error":   "csrf_token_generation_error",
				"message": "Failed to generate CSRF token",
			})
		}

		return c.JSON(http.StatusOK, map[string]interface{}{
			"csrf_token": token,
		})
	}
}

// isCSRFProtectedEndpoint determines if the endpoint requires CSRF protection
func isCSRFProtectedEndpoint(method, path string) bool {
	// Only protect POST, PUT, PATCH, DELETE methods
	if method == "GET" || method == "HEAD" || method == "OPTIONS" {
		return false
	}

	// Exempt specific endpoints. /v1/dashboard/sovereign/ is authenticated
	// strictly by the explicit X-Alt-Backend-Token header (never cookies), and
	// the SvelteKit server route enforces browser double-submit CSRF before
	// calling the BFF.
	exemptEndpoints := []string{
		"/v1/health",
		"/v1/csrf-token",
		"/security/csp-report",
		"/v1/dashboard/sovereign/",
	}

	if matchesEndpoint(path, exemptEndpoints) {
		return false
	}

	// Protect all other state-changing endpoints
	protectedEndpoints := []string{
		"/v1/feeds/read",
		"/v1/feeds/search",
		"/v1/feeds/fetch/details",
		"/v1/feeds/tags",
		"/v1/rss-feed-link/register",
		"/v1/feeds/register/favorite",
	}

	if matchesEndpoint(path, protectedEndpoints) {
		return true
	}

	// Default to protecting all POST/PUT/PATCH/DELETE endpoints not explicitly exempted
	return true
}

// matchesEndpoint reports whether path matches one of endpoints. An entry
// ending with `/` is treated as a prefix; everything else must match exactly.
// Substring matching (strings.Contains) is not used here because it lets a
// future route accidentally match an unrelated exempt/protected entry (the
// same M-005 class of bug fixed for the DoS-protection whitelist).
func matchesEndpoint(path string, endpoints []string) bool {
	for _, endpoint := range endpoints {
		if strings.HasSuffix(endpoint, "/") {
			if strings.HasPrefix(path, endpoint) {
				return true
			}
			continue
		}
		if path == endpoint {
			return true
		}
	}
	return false
}
