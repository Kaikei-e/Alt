package rest

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"alt/config"
	"alt/di"
	"alt/orchestrator/driver/csrf_token_driver"
	"alt/orchestrator/gateway/csrf_token_gateway"
	"alt/orchestrator/usecase/csrf_token_usecase"
	"alt/utils/logger"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"
)

// alt-frontend-sv takes a token from GET /v1/csrf-token before every REST write.
func TestCSRFHandshake_OnlyTokensThisServiceIssuedPass(t *testing.T) {
	logger.InitLogger()
	verifyKey, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	cfg := &config.Config{}
	cfg.Auth.BackendTokenPublicKey = verifyKey
	cfg.Server.CORSAllowedOrigins = []string{"http://localhost:3000"}
	e := echo.New()
	RegisterRoutes(context.Background(), e, &di.ApplicationComponents{
		CSRFTokenUsecase: csrf_token_usecase.NewCSRFTokenUsecase(
			csrf_token_gateway.NewCSRFTokenGateway(csrf_token_driver.NewInMemoryCSRFTokenDriver())),
		UserQuotaLimiter: newTestQuotaLimiter(t),
	}, cfg)

	do := func(method, path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
		if token != "" {
			req.Header.Set("X-CSRF-Token", token)
		}
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		return rec
	}

	var issued struct {
		CSRFToken string `json:"csrf_token"`
	}
	require.NoError(t, json.Unmarshal(do(http.MethodGet, "/v1/csrf-token", "").Body.Bytes(), &issued))
	require.NotEmpty(t, issued.CSRFToken)

	for _, path := range []string{
		"/v1/rss-feed-link/import/opml",
		"/v1/dashboard/generate/recaps/3days",
		"/v1/dashboard/generate/topic-cards",
	} {
		require.Equal(t, http.StatusForbidden, do(http.MethodPost, path, "").Code, path)
		require.Equal(t, http.StatusForbidden, do(http.MethodPost, path, "issued-by-auth-hub").Code, path)
		require.Equal(t, http.StatusUnauthorized, do(http.MethodPost, path, issued.CSRFToken).Code,
			"%s: an issued token passes the CSRF check and leaves the reader's identity to be proven", path)
	}
}
