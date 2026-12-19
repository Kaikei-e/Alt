package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt-butterfly-facade/config"
	"alt-butterfly-facade/internal/server"
)

// TestBuildServerConfig_WiresBFFConfigFromAppConfig locks down the wiring
// bug in main.go: serverCfg := server.Config{...} never sets BFFConfig, so
// cfg.EnableCache / EnableCircuitBreaker / EnableDedup /
// EnableErrorNormalization (all true by default, config/config.go:84-97)
// never reach server.NewServerWithTransports.
func TestBuildServerConfig_WiresBFFConfigFromAppConfig(t *testing.T) {
	cfg := config.NewConfig()

	serverCfg := buildServerConfig(cfg, "http://alt-backend:9101", "http://alt-backend:9102", "", nil, nil, testPublicKey, "")

	assert.True(t, serverCfg.BFFConfig.EnableCache, "cfg.EnableCache must reach serverCfg.BFFConfig")
	assert.True(t, serverCfg.BFFConfig.EnableCircuitBreaker, "cfg.EnableCircuitBreaker must reach serverCfg.BFFConfig")
	assert.True(t, serverCfg.BFFConfig.EnableDedup, "cfg.EnableDedup must reach serverCfg.BFFConfig")
	assert.True(t, serverCfg.BFFConfig.EnableErrorNormalization, "cfg.EnableErrorNormalization must reach serverCfg.BFFConfig")
	assert.Equal(t, cfg.CacheMaxSize, serverCfg.BFFConfig.CacheMaxSize)
	assert.Equal(t, cfg.CacheDefaultTTL, serverCfg.BFFConfig.CacheDefaultTTL)
	assert.Equal(t, cfg.CBFailureThreshold, serverCfg.BFFConfig.CBFailureThreshold)
	assert.Equal(t, cfg.CBSuccessThreshold, serverCfg.BFFConfig.CBSuccessThreshold)
	assert.Equal(t, cfg.CBOpenTimeout, serverCfg.BFFConfig.CBOpenTimeout)
	assert.Equal(t, cfg.CBExternalContentFailureThreshold, serverCfg.BFFConfig.CBExternalContentFailureThreshold)
	assert.Equal(t, cfg.CBExternalContentOpenTimeout, serverCfg.BFFConfig.CBExternalContentOpenTimeout)
	assert.Equal(t, cfg.DedupWindow, serverCfg.BFFConfig.DedupWindow)
}

func TestBuildServerConfig_WiresAcolyteTransport(t *testing.T) {
	cfg := config.NewConfig()
	acolyteTr := &http.Transport{}

	serverCfg := buildServerConfig(
		cfg,
		"http://alt-backend:9101",
		"http://alt-backend:9102",
		"https://acolyte-orchestrator:9443",
		nil,
		acolyteTr,
		testPublicKey,
		"",
	)

	assert.Same(t, acolyteTr, serverCfg.AcolyteTransport)
}

// TestBuildServerConfig_ResultingServer_UsesBFFHandler proves the wiring gap
// end-to-end: a server built from buildServerConfig's output must serve
// /v1/bff/stats with populated cache/circuit_breaker stats (proof that
// internal/server/server.go's feature switch picked the BFFHandler branch),
// not the empty `{}` it returns when bffHandler stays nil (legacy
// ProxyHandler branch, the current behavior with BFFConfig unset).
func TestBuildServerConfig_ResultingServer_UsesBFFHandler(t *testing.T) {
	cfg := config.NewConfig()

	serverCfg := buildServerConfig(cfg, "http://127.0.0.1:1", "http://127.0.0.1:1", "", nil, nil, testPublicKey, "")
	handler := server.NewServerWithTransport(serverCfg, nil, http.DefaultTransport)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/bff/stats", nil)
	req.Header.Set("X-Alt-Backend-Token", adminToken(t, testPrivateKey, cfg.BackendTokenIssuer, cfg.BackendTokenAudience))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"cache"`, "expected BFFHandler cache stats; got %s", rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"circuit_breaker"`, "expected BFFHandler circuit breaker stats; got %s", rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"external_content"`, "every dependency class must be observable on /stats; got %s", rec.Body.String())
}

// adminToken creates a valid admin-role JWT for the /v1/bff/stats auth check.
func adminToken(t *testing.T, key ed25519.PrivateKey, issuer, audience string) string {
	t.Helper()

	claims := jwt.MapClaims{
		"sub":  uuid.New().String(),
		"role": "admin",
		"iss":  issuer,
		"aud":  []string{audience},
		"exp":  time.Now().Add(time.Hour).Unix(),
		"iat":  time.Now().Unix(),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	signed, err := token.SignedString(key)
	require.NoError(t, err)
	return signed
}

// TestLogBFFFeatureWiring_TTSProxy pins requirement 4(e) and S2:
// Startup log bff.tts_proxy.wiring is emitted with enabled, url, transport=mtls, and reason.
func TestLogBFFFeatureWiring_TTSProxy(t *testing.T) {
	t.Run("enabled logs url, transport, and reason", func(t *testing.T) {
		oldLogger := slog.Default()
		t.Cleanup(func() { slog.SetDefault(oldLogger) })

		buf := &bytes.Buffer{}
		logger := slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
		slog.SetDefault(logger)

		cfg := config.NewConfig()
		cfg.TTSProxy = "enabled"
		cfg.TTSConnectURL = "https://tts-speaker:9443"

		logBFFFeatureWiring(context.Background(), cfg)

		logOutput := buf.String()
		assert.Contains(t, logOutput, `"msg":"bff.tts_proxy.wiring"`, "log line bff.tts_proxy.wiring must be emitted")
		assert.Contains(t, logOutput, `"enabled":true`)
		assert.Contains(t, logOutput, `"url":"https://tts-speaker:9443"`)
		assert.Contains(t, logOutput, `"transport":"mtls"`)
		assert.Contains(t, logOutput, `"reason":`)
	})

	t.Run("disabled logs false and reason", func(t *testing.T) {
		oldLogger := slog.Default()
		t.Cleanup(func() { slog.SetDefault(oldLogger) })

		buf := &bytes.Buffer{}
		logger := slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
		slog.SetDefault(logger)

		cfg := config.NewConfig()
		cfg.TTSProxy = "disabled"
		cfg.TTSConnectURL = ""

		logBFFFeatureWiring(context.Background(), cfg)

		logOutput := buf.String()
		assert.Contains(t, logOutput, `"msg":"bff.tts_proxy.wiring"`, "log line bff.tts_proxy.wiring must be emitted")
		assert.Contains(t, logOutput, `"enabled":false`)
		assert.Contains(t, logOutput, `"reason":`)
	})
}
