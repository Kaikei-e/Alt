package config

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	"alt-butterfly-facade/internal/fsperm"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewConfig_Defaults(t *testing.T) {
	// Clear environment
	os.Clearenv()

	cfg := NewConfig()

	assert.Equal(t, "9200", cfg.Port)
	assert.Equal(t, "http://alt-backend:9101", cfg.BackendConnectURL)
	assert.Equal(t, "auth-hub", cfg.BackendTokenIssuer)
	assert.Equal(t, "alt-backend", cfg.BackendTokenAudience)
	assert.Equal(t, 30*time.Second, cfg.RequestTimeout)
	assert.Equal(t, 40*time.Minute, cfg.StreamingTimeout)
}

func TestNewConfig_FromEnvironment(t *testing.T) {
	// Set environment variables
	require.NoError(t, os.Setenv("BFF_PORT", "8080"))
	require.NoError(t, os.Setenv("BACKEND_CONNECT_URL", "http://localhost:9101"))
	require.NoError(t, os.Setenv("BACKEND_TOKEN_ISSUER", "custom-issuer"))
	require.NoError(t, os.Setenv("BACKEND_TOKEN_AUDIENCE", "custom-audience"))
	require.NoError(t, os.Setenv("BFF_REQUEST_TIMEOUT", "60s"))
	require.NoError(t, os.Setenv("BFF_STREAMING_TIMEOUT", "10m"))
	defer os.Clearenv()

	cfg := NewConfig()

	assert.Equal(t, "8080", cfg.Port)
	assert.Equal(t, "http://localhost:9101", cfg.BackendConnectURL)
	assert.Equal(t, "custom-issuer", cfg.BackendTokenIssuer)
	assert.Equal(t, "custom-audience", cfg.BackendTokenAudience)
	assert.Equal(t, 60*time.Second, cfg.RequestTimeout)
	assert.Equal(t, 10*time.Minute, cfg.StreamingTimeout)
}

func TestNewConfig_InvalidDuration_UsesDefault(t *testing.T) {
	require.NoError(t, os.Setenv("BFF_REQUEST_TIMEOUT", "invalid"))
	require.NoError(t, os.Setenv("BFF_STREAMING_TIMEOUT", "also-invalid"))
	defer os.Clearenv()

	cfg := NewConfig()

	assert.Equal(t, 30*time.Second, cfg.RequestTimeout)
	assert.Equal(t, 40*time.Minute, cfg.StreamingTimeout)
}

func writeKeyFile(t *testing.T, blockType string, der []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key.pem")
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}), fsperm.SecretFile))
	return path
}

func TestConfig_LoadBackendTokenVerifyKey_Ed25519(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(pub)
	require.NoError(t, err)
	require.NoError(t, os.Setenv("BACKEND_TOKEN_VERIFY_KEY_FILE", writeKeyFile(t, "PUBLIC KEY", der)))
	defer os.Clearenv()

	cfg := NewConfig()
	key, err := cfg.LoadBackendTokenVerifyKey()

	require.NoError(t, err)
	assert.Equal(t, pub, key)
}

func TestConfig_LoadBackendTokenVerifyKey_RSARejected(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(&rsaKey.PublicKey)
	require.NoError(t, err)
	require.NoError(t, os.Setenv("BACKEND_TOKEN_VERIFY_KEY_FILE", writeKeyFile(t, "PUBLIC KEY", der)))
	defer os.Clearenv()

	cfg := NewConfig()
	_, err = cfg.LoadBackendTokenVerifyKey()

	assert.Error(t, err)
}

func TestConfig_LoadBackendTokenVerifyKey_NotPEM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key.pem")
	require.NoError(t, os.WriteFile(path, []byte("not a pem file"), fsperm.SecretFile))
	require.NoError(t, os.Setenv("BACKEND_TOKEN_VERIFY_KEY_FILE", path))
	defer os.Clearenv()

	cfg := NewConfig()
	_, err := cfg.LoadBackendTokenVerifyKey()

	assert.Error(t, err)
}

func TestConfig_LoadBackendTokenVerifyKey_FileNotFound(t *testing.T) {
	require.NoError(t, os.Setenv("BACKEND_TOKEN_VERIFY_KEY_FILE", "/nonexistent/path"))
	defer os.Clearenv()

	cfg := NewConfig()
	_, err := cfg.LoadBackendTokenVerifyKey()

	assert.Error(t, err)
}

func TestConfig_LoadBackendTokenVerifyKey_NotConfigured(t *testing.T) {
	os.Clearenv()

	cfg := NewConfig()
	_, err := cfg.LoadBackendTokenVerifyKey()

	assert.Error(t, err)
}

func TestConfig_LoadOperatorToken_RequiredWhenInternalURLSet(t *testing.T) {
	os.Clearenv()
	defer os.Clearenv()

	cfg := NewConfig() // BackendInternalConnectURL defaults to http://alt-backend:9102
	token, enabled, err := cfg.LoadOperatorToken()

	require.Error(t, err)
	assert.Empty(t, token)
	assert.False(t, enabled)
}

func TestConfig_LoadOperatorToken_FromFile(t *testing.T) {
	tmpFile, err := os.CreateTemp("", "backend_operator_token")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, os.Remove(tmpFile.Name())) })

	_, err = tmpFile.WriteString("a-valid-operator-token-0123\n")
	require.NoError(t, err)
	require.NoError(t, tmpFile.Close())

	os.Clearenv()
	require.NoError(t, os.Setenv("BACKEND_OPERATOR_TOKEN_FILE", tmpFile.Name()))
	defer os.Clearenv()

	cfg := NewConfig()
	token, enabled, err := cfg.LoadOperatorToken()

	require.NoError(t, err)
	assert.Equal(t, "a-valid-operator-token-0123", token)
	assert.True(t, enabled)
}

func TestConfig_LoadOperatorToken_FromEnv(t *testing.T) {
	os.Clearenv()
	require.NoError(t, os.Setenv("BACKEND_OPERATOR_TOKEN", "an-env-supplied-operator-token"))
	defer os.Clearenv()

	cfg := NewConfig()
	token, enabled, err := cfg.LoadOperatorToken()

	require.NoError(t, err)
	assert.Equal(t, "an-env-supplied-operator-token", token)
	assert.True(t, enabled)
}

func TestConfig_LoadOperatorToken_FileNotFound(t *testing.T) {
	os.Clearenv()
	require.NoError(t, os.Setenv("BACKEND_OPERATOR_TOKEN_FILE", "/nonexistent/path"))
	defer os.Clearenv()

	cfg := NewConfig()
	_, _, err := cfg.LoadOperatorToken()

	assert.Error(t, err)
}

func TestConfig_LoadOperatorToken_EmptyFile(t *testing.T) {
	tmpFile, err := os.CreateTemp("", "backend_operator_token_empty")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, os.Remove(tmpFile.Name())) })
	require.NoError(t, tmpFile.Close())

	os.Clearenv()
	require.NoError(t, os.Setenv("BACKEND_OPERATOR_TOKEN_FILE", tmpFile.Name()))
	defer os.Clearenv()

	cfg := NewConfig()
	_, _, err = cfg.LoadOperatorToken()

	assert.Error(t, err)
}

func TestConfig_LoadOperatorToken_DisabledExplicitly(t *testing.T) {
	os.Clearenv()
	require.NoError(t, os.Setenv("BACKEND_OPERATOR_AUTH", "disabled"))
	defer os.Clearenv()

	cfg := NewConfig()
	token, enabled, err := cfg.LoadOperatorToken()

	require.NoError(t, err)
	assert.Empty(t, token)
	assert.False(t, enabled)
}

// TestConfig_LoadOperatorToken_DisabledViaGenericOperatorAuth guards the
// getEnv("BACKEND_OPERATOR_AUTH", getEnv("OPERATOR_AUTH", "")) fallback in
// NewConfig — the dev/staging compose overlays disable the whole operator
// auth story with a single OPERATOR_AUTH=disabled shared across the alt-backend
// and BFF services in the same file, and BACKEND_OPERATOR_AUTH is not required
// on top of it.
func TestConfig_LoadOperatorToken_DisabledViaGenericOperatorAuth(t *testing.T) {
	os.Clearenv()
	require.NoError(t, os.Setenv("OPERATOR_AUTH", "disabled"))
	defer os.Clearenv()

	cfg := NewConfig()
	token, enabled, err := cfg.LoadOperatorToken()

	require.NoError(t, err)
	assert.Empty(t, token)
	assert.False(t, enabled)
}

func TestConfig_LoadOperatorToken_NotRequiredWhenInternalURLEmpty(t *testing.T) {
	os.Clearenv()
	defer os.Clearenv()

	cfg := NewConfig()
	// getEnv falls back to the non-empty default for an unset variable, so
	// the only way to exercise "no internal listener configured" is to pin
	// the field directly rather than through the environment.
	cfg.BackendInternalConnectURL = ""
	token, enabled, err := cfg.LoadOperatorToken()

	require.NoError(t, err)
	assert.Empty(t, token)
	assert.False(t, enabled)
}

func TestConfig_Validate(t *testing.T) {
	tests := []struct {
		name    string
		modify  func(*Config)
		wantErr bool
	}{
		{
			name:    "valid config",
			modify:  func(c *Config) { c.TTSProxy = "disabled" },
			wantErr: false,
		},
		{
			name:    "empty port",
			modify:  func(c *Config) { c.Port = "" },
			wantErr: true,
		},
		{
			name:    "empty backend URL",
			modify:  func(c *Config) { c.BackendConnectURL = "" },
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			os.Clearenv()
			cfg := NewConfig()
			cfg.AcolyteConnectURL = "https://acolyte-orchestrator:9443"
			cfg.MTLSCertFile = "/certs/svc-cert.pem"
			cfg.MTLSKeyFile = "/certs/svc-key.pem"
			cfg.MTLSCAFile = "/trust/ca-bundle.pem"
			tt.modify(cfg)

			err := cfg.Validate()
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestNewConfig_BFFFeatureFlags_Defaults(t *testing.T) {
	os.Clearenv()

	cfg := NewConfig()

	// All features enabled by default
	assert.True(t, cfg.EnableCache)
	assert.True(t, cfg.EnableCircuitBreaker)
	assert.True(t, cfg.EnableDedup)
	assert.True(t, cfg.EnableErrorNormalization)

	// Hardcoded cache configuration
	assert.Equal(t, 1000, cfg.CacheMaxSize)
	assert.Equal(t, 30*time.Second, cfg.CacheDefaultTTL)

	// Hardcoded circuit breaker configuration
	assert.Equal(t, 5, cfg.CBFailureThreshold)
	assert.Equal(t, 2, cfg.CBSuccessThreshold)
	assert.Equal(t, 30*time.Second, cfg.CBOpenTimeout)

	// Third-party content fetches carry their own, deliberately looser budget
	assert.Equal(t, 20, cfg.CBExternalContentFailureThreshold)
	assert.Equal(t, 5*time.Second, cfg.CBExternalContentOpenTimeout)
	assert.Greater(t, cfg.CBExternalContentFailureThreshold, cfg.CBFailureThreshold,
		"a publisher outage is not an alt-backend outage: it must take more failures to trip")
	assert.Less(t, cfg.CBExternalContentOpenTimeout, cfg.CBOpenTimeout,
		"the next article is usually a different publisher, so re-probe sooner")

	// Hardcoded dedup configuration
	assert.Equal(t, 100*time.Millisecond, cfg.DedupWindow)
}

func TestConfig_TTSProxy_Validation(t *testing.T) {
	tests := []struct {
		name    string
		proxy   string
		url     string
		wantErr bool
		errMsg  string
	}{
		{
			name:    "missing TTS_PROXY fails validation (no default)",
			proxy:   "",
			url:     "",
			wantErr: true,
			errMsg:  "TTS_PROXY is required",
		},
		{
			name:    "invalid TTS_PROXY value fails validation",
			proxy:   "invalid",
			url:     "",
			wantErr: true,
			errMsg:  "TTS_PROXY must be 'enabled' or 'disabled'",
		},
		{
			name:    "arbitrary string like true fails validation",
			proxy:   "true",
			url:     "",
			wantErr: true,
			errMsg:  "TTS_PROXY must be 'enabled' or 'disabled'",
		},
		{
			name:    "disabled mode succeeds without URL",
			proxy:   "disabled",
			url:     "",
			wantErr: false,
		},
		{
			name:    "disabled mode succeeds even with URL",
			proxy:   "disabled",
			url:     "http://tts-speaker:9700",
			wantErr: false,
		},
		{
			name:    "enabled mode without URL fails validation",
			proxy:   "enabled",
			url:     "",
			wantErr: true,
			errMsg:  "TTS_CONNECT_URL is required when TTS_PROXY is enabled",
		},
		{
			name:    "enabled mode with http URL fails validation",
			proxy:   "enabled",
			url:     "http://tts-speaker:9700",
			wantErr: true,
			errMsg:  "TTS_CONNECT_URL must be https:// when TTS_PROXY is enabled",
		},
		{
			name:    "enabled mode with https URL succeeds",
			proxy:   "enabled",
			url:     "https://tts-speaker:9443",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			os.Clearenv()
			cfg := NewConfig()
			cfg.TTSProxy = tt.proxy
			cfg.TTSConnectURL = tt.url
			cfg.AcolyteConnectURL = "https://acolyte-orchestrator:9443"
			cfg.MTLSCertFile = "/certs/svc-cert.pem"
			cfg.MTLSKeyFile = "/certs/svc-key.pem"
			cfg.MTLSCAFile = "/trust/ca-bundle.pem"

			err := cfg.Validate()
			if tt.wantErr {
				require.Error(t, err)
				if tt.errMsg != "" {
					assert.Contains(t, err.Error(), tt.errMsg)
				}
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
