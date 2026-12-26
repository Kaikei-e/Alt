package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"auth-hub/internal/adapter/gateway"
	adapterhandler "auth-hub/internal/adapter/handler"
	infracache "auth-hub/internal/infrastructure/cache"
	infratoken "auth-hub/internal/infrastructure/token"
	"auth-hub/internal/usecase"
	"auth-hub/utils/otel"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sessionBurstPerBucket = 5

// newSessionRouter uses a Kratos that accepts only cookies starting with "reader-".
func newSessionRouter(t *testing.T) *echo.Echo {
	t.Helper()
	return newSessionRouterWithRevocation(t, new(atomic.Bool))
}

func newSessionRouterWithRevocation(t *testing.T, revoked *atomic.Bool) *echo.Echo {
	t.Helper()
	kratos := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if revoked.Load() || !strings.Contains(r.Header.Get("Cookie"), "ory_kratos_session=reader-") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, err := fmt.Fprintf(w, `{"id":"sess","active":true,"expires_at":%q,"identity":{"id":"user","schema_id":"default","schema_url":"http://x/schema","traits":{"email":"reader@example.com"}}}`,
			time.Now().Add(time.Hour).Format(time.RFC3339))
		if err != nil {
			t.Errorf("write kratos response: %v", err)
		}
	}))
	t.Cleanup(kratos.Close)

	cfg := separatedSecretsConfig()
	cfg.TrustedProxiesDisabled = true
	cfg.ValidateRateLimit = 100.0 / 60.0
	cfg.SessionRateLimit = 30.0 / 60.0
	cfg.CSRFRateLimit = 100.0

	log := slog.New(slog.DiscardHandler)
	issuer := infratoken.NewJWTIssuer(infratoken.JWTConfig{
		PrivateKey: cfg.BackendTokenSigningKey,
		Issuer:     "auth-hub",
		Audience:   "alt-backend",
		TTL:        5 * time.Minute,
	})
	sessions := infracache.NewSessionCache(time.Minute)
	getSession := usecase.NewGetSession(gateway.NewKratosGateway(kratos.URL, "", 5*time.Second), sessions, issuer, log)

	e := echo.New()
	configureAuthHubEcho(t.Context(), e, cfg, otel.Config{}, log, authHubHandlers{
		validate: adapterhandler.NewValidateHandler(nil, issuer),
		session:  adapterhandler.NewSessionHandler(getSession, usecase.NewInvalidateSession(sessions, log)),
		csrf:     adapterhandler.NewCSRFHandler(nil),
		health:   adapterhandler.NewHealthHandler(),
		internal: adapterhandler.NewInternalHandler(nil, nil, nil),
	})
	return e
}

// sendFromFrontend sends every reader from one address, as the frontend server does.
func sendFromFrontend(t *testing.T, e *echo.Echo, method, path, cookie string) int {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
	req.RemoteAddr = "172.18.0.7:40000"
	req.Header.Set("Cookie", "ory_kratos_session="+cookie)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec.Code
}

func TestSessionLimit_OneReaderDoesNotSpendAnothersAllowance(t *testing.T) {
	e := newSessionRouter(t)
	require.Equal(t, http.StatusOK, sendFromFrontend(t, e, http.MethodGet, "/session", "reader-a"))
	require.Equal(t, http.StatusOK, sendFromFrontend(t, e, http.MethodGet, "/session", "reader-b"))

	for range 2 * sessionBurstPerBucket {
		sendFromFrontend(t, e, http.MethodGet, "/session", "reader-a")
	}

	assert.Equal(t, http.StatusOK, sendFromFrontend(t, e, http.MethodGet, "/session", "reader-b"))
	assert.Equal(t, http.StatusOK, sendFromFrontend(t, e, http.MethodPost, "/session/invalidate", "reader-b"),
		"logging out must reach the session cache")
}

func TestSessionLimit_GuessesDoNotLockOutASignedInReader(t *testing.T) {
	e := newSessionRouter(t)
	require.Equal(t, http.StatusOK, sendFromFrontend(t, e, http.MethodGet, "/session", "reader-a"))

	for i := range 2 * sessionBurstPerBucket {
		sendFromFrontend(t, e, http.MethodGet, "/session", fmt.Sprintf("guess-%d", i))
	}

	assert.Equal(t, http.StatusOK, sendFromFrontend(t, e, http.MethodGet, "/session", "reader-a"))
}

func TestSessionLimit_OneSessionStaysLimited(t *testing.T) {
	e := newSessionRouter(t)

	var last int
	for range 2*sessionBurstPerBucket + 1 {
		last = sendFromFrontend(t, e, http.MethodGet, "/session", "reader-a")
	}

	assert.Equal(t, http.StatusTooManyRequests, last)
}

func TestSessionLimit_EveryNewCookieIsChargedToTheCaller(t *testing.T) {
	e := newSessionRouter(t)

	for i := range sessionBurstPerBucket {
		require.Equal(t, http.StatusUnauthorized,
			sendFromFrontend(t, e, http.MethodGet, "/session", fmt.Sprintf("guess-%d", i)))
	}

	assert.Equal(t, http.StatusTooManyRequests, sendFromFrontend(t, e, http.MethodGet, "/session", "guess-last"),
		"a new cookie must not bring a new allowance")
}

func TestSessionLimit_InvalidationProvesNothingAboutACookie(t *testing.T) {
	e := newSessionRouter(t)

	require.Equal(t, http.StatusOK, sendFromFrontend(t, e, http.MethodPost, "/session/invalidate", "guess"),
		"invalidation accepts any cookie")
	for range sessionBurstPerBucket - 1 {
		require.Equal(t, http.StatusUnauthorized, sendFromFrontend(t, e, http.MethodGet, "/session", "guess"))
	}

	assert.Equal(t, http.StatusTooManyRequests, sendFromFrontend(t, e, http.MethodGet, "/session", "guess"))
}

func TestSessionLimit_AnEndedSessionLosesItsAllowance(t *testing.T) {
	revoked := new(atomic.Bool)
	e := newSessionRouterWithRevocation(t, revoked)
	require.Equal(t, http.StatusOK, sendFromFrontend(t, e, http.MethodGet, "/session", "reader-a"))
	require.Equal(t, http.StatusOK, sendFromFrontend(t, e, http.MethodPost, "/session/invalidate", "reader-a"))
	revoked.Store(true)

	for range sessionBurstPerBucket {
		sendFromFrontend(t, e, http.MethodGet, "/session", "reader-a")
	}

	assert.Equal(t, http.StatusTooManyRequests, sendFromFrontend(t, e, http.MethodGet, "/session", "guess"),
		"an ended session is charged to the caller like any other unproven cookie")
}
