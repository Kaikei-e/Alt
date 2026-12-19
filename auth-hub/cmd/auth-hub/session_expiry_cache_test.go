package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"auth-hub/internal/adapter/gateway"
	"auth-hub/internal/infrastructure/cache"
	"auth-hub/internal/infrastructure/token"
	"auth-hub/internal/usecase"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetSession_CacheEntryBoundedBySessionExpiry(t *testing.T) {
	var calls atomic.Int32
	expiresAt := time.Now().Add(250 * time.Millisecond).UTC().Format(time.RFC3339Nano)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Content-Type", "application/json")
			body := `{"id":"sess-exp-1","active":true,"expires_at":"` + expiresAt + `","identity":{"id":"user-1","schema_id":"default","schema_url":"http://x/schema","traits":{"email":"a@example.com"}}}`
			if _, err := w.Write([]byte(body)); err != nil {
				t.Errorf("write response: %v", err)
			}
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	gw := gateway.NewKratosGateway(server.URL, "", 5*time.Second)
	sessionCache := cache.NewSessionCache(60 * time.Second)
	issuer := token.NewJWTIssuer(token.JWTConfig{
		PrivateKey: priv,
		Issuer:     "auth-hub",
		Audience:   "alt-backend",
		TTL:        5 * time.Minute,
	})
	uc := usecase.NewGetSession(gw, sessionCache, issuer, slog.Default())

	const rawCookie = "short-lived-cookie"
	res, err := uc.Execute(context.Background(), rawCookie)
	require.NoError(t, err)
	assert.NotEmpty(t, res.BackendToken)

	time.Sleep(350 * time.Millisecond)

	resAfterExpiry, err := uc.Execute(context.Background(), rawCookie)
	assert.Nil(t, resAfterExpiry)
	require.Error(t, err, "cached session must expire at Kratos expires_at instead of staying valid until cache TTL")
}
