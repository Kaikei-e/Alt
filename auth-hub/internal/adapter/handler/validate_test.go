package handler

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"auth-hub/internal/domain"
	"auth-hub/internal/infrastructure/cache"
	"auth-hub/internal/usecase"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
)

type stubTokenIssuer struct {
	token string
	err   error
}

func (s stubTokenIssuer) IssueBackendToken(*domain.Identity, string) (string, error) {
	return s.token, s.err
}

// An auth_request proxy lets the request through on any 200.
func TestValidateHandler(t *testing.T) {
	signedIn := &stubSessionValidator{identity: &domain.Identity{UserID: "user-1", Email: "user@example.com", SessionID: "session-1"}}
	issued := stubTokenIssuer{token: "signed-token"}

	tests := []struct {
		name      string
		cookie    string
		validator *stubSessionValidator
		issuer    stubTokenIssuer
		wantCode  int
	}{
		{"valid session", "ory_kratos_session=abc", signedIn, issued, http.StatusOK},
		{"token cannot be issued", "ory_kratos_session=abc", signedIn, stubTokenIssuer{err: errors.New("signing failed")}, http.StatusInternalServerError},
		{"session refused", "ory_kratos_session=abc", &stubSessionValidator{err: domain.ErrAuthFailed}, issued, http.StatusUnauthorized},
		{"identity provider down", "ory_kratos_session=abc", &stubSessionValidator{err: domain.ErrKratosUnavailable}, issued, http.StatusBadGateway},
		{"no session cookie", "", signedIn, issued, http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := usecase.NewValidateSession(tt.validator, cache.NewSessionCache(time.Minute), slog.New(slog.DiscardHandler))
			e := echo.New()
			e.GET("/validate", NewValidateHandler(uc, tt.issuer).Handle)

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/validate", nil)
			if tt.cookie != "" {
				req.Header.Set("Cookie", tt.cookie)
			}
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantCode, rec.Code)
			wantToken, wantUser := "", ""
			if tt.wantCode == http.StatusOK {
				wantToken, wantUser = "signed-token", "user-1"
			}
			assert.Equal(t, wantToken, rec.Header().Get("X-Alt-Backend-Token"))
			assert.Equal(t, wantUser, rec.Header().Get("X-Alt-User-Id"))
		})
	}
}
