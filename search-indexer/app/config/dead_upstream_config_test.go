package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setBaseSearchIndexerEnvWithoutBackendURL(t *testing.T) {
	t.Helper()
	unsetEnv(t, "BACKEND_API_URL")
	unsetEnv(t, "BACKEND_API_URL_FILE")
	unsetEnv(t, "BACKEND_API_MTLS_URL")
	unsetEnv(t, "MTLS_ENFORCE")
	t.Setenv("USER_JWT_INTROSPECTION_URL", "https://auth-hub:9443/internal/token/introspect")
	t.Setenv("MEILISEARCH_HOST", "http://localhost:7700")
	t.Setenv("MEILISEARCH_API_KEY", "test-master-key")
	t.Setenv("INFERENCE_AUTH", "disabled")
}

func TestLoad_UsesOnlyBackendAPIMTLSURL(t *testing.T) {
	t.Run("loads BACKEND_API_MTLS_URL without BACKEND_API_URL", func(t *testing.T) {
		setBaseSearchIndexerEnvWithoutBackendURL(t)
		t.Setenv("MTLS_ENFORCE", "true")
		t.Setenv("BACKEND_API_MTLS_URL", "https://alt-data-hub:9443")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, "https://alt-data-hub:9443", cfg.BackendAPI.URL)
	})

	t.Run("ignores leftover BACKEND_API_URL when BACKEND_API_MTLS_URL is set", func(t *testing.T) {
		setBaseSearchIndexerEnvWithoutBackendURL(t)
		t.Setenv("MTLS_ENFORCE", "true")
		t.Setenv("BACKEND_API_MTLS_URL", "https://alt-data-hub:9443")
		t.Setenv("BACKEND_API_URL", "http://alt-backend:9102")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, "https://alt-data-hub:9443", cfg.BackendAPI.URL)
	})

	t.Run("rejects missing BACKEND_API_MTLS_URL under MTLS_ENFORCE=true even when BACKEND_API_URL is set", func(t *testing.T) {
		setBaseSearchIndexerEnvWithoutBackendURL(t)
		t.Setenv("MTLS_ENFORCE", "true")
		t.Setenv("BACKEND_API_URL", "http://alt-backend:9102")

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_API_MTLS_URL")
	})

	t.Run("rejects missing BACKEND_API_MTLS_URL under MTLS_ENFORCE=false even when BACKEND_API_URL is set", func(t *testing.T) {
		setBaseSearchIndexerEnvWithoutBackendURL(t)
		t.Setenv("MTLS_ENFORCE", "false")
		t.Setenv("BACKEND_API_URL", "http://alt-backend:9102")

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_API_MTLS_URL")
	})

	t.Run("rejects plaintext BACKEND_API_MTLS_URL when MTLS_ENFORCE=true", func(t *testing.T) {
		setBaseSearchIndexerEnvWithoutBackendURL(t)
		t.Setenv("MTLS_ENFORCE", "true")
		t.Setenv("BACKEND_API_MTLS_URL", "http://alt-backend:9102")

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "https://")
	})

	t.Run("allows http BACKEND_API_MTLS_URL when MTLS_ENFORCE=false", func(t *testing.T) {
		setBaseSearchIndexerEnvWithoutBackendURL(t)
		t.Setenv("MTLS_ENFORCE", "false")
		t.Setenv("BACKEND_API_MTLS_URL", "http://stub-backend")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, "http://stub-backend", cfg.BackendAPI.URL)
	})
}
