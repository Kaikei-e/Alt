package bootstrap

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func unsetBootstrapEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		t.Setenv(key, "")
		require.NoError(t, os.Unsetenv(key))
	}
}

func TestBuildDependencies_RequiresBackendAPIMTLSURL(t *testing.T) {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	t.Run("MTLS_ENFORCE=false does not fall back to BACKEND_API_URL when BACKEND_API_MTLS_URL is unset", func(t *testing.T) {
		unsetBootstrapEnv(t, "BACKEND_API_MTLS_URL", "ALT_BACKEND_HOST")
		t.Setenv("MTLS_ENFORCE", "false")
		t.Setenv("BACKEND_API_URL", "http://alt-backend:9102")
		t.Setenv("NEWS_CREATOR_HOST", "http://news-creator:11434")
		t.Setenv("INOREADER_SYNC", "disabled")
		// Invalid DB port fails pgxpool.ParseConfig immediately if URL validation wrongly passes.
		t.Setenv("PP_DB_PORT", "invalid")

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		deps, cleanup, err := BuildDependencies(ctx, log, false)
		require.Error(t, err)
		assert.Nil(t, deps)
		assert.Nil(t, cleanup)
		assert.Contains(t, err.Error(), "service URL validation failed (fail-closed)")
		assert.Contains(t, err.Error(), "BACKEND_API_MTLS_URL")
	})

	t.Run("MTLS_ENFORCE=false requires BACKEND_API_MTLS_URL when unset", func(t *testing.T) {
		unsetBootstrapEnv(t, "BACKEND_API_URL", "BACKEND_API_MTLS_URL", "ALT_BACKEND_HOST")
		t.Setenv("MTLS_ENFORCE", "false")
		t.Setenv("NEWS_CREATOR_HOST", "http://news-creator:11434")
		t.Setenv("INOREADER_SYNC", "disabled")
		t.Setenv("PP_DB_PORT", "invalid")

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		deps, cleanup, err := BuildDependencies(ctx, log, false)
		require.Error(t, err)
		assert.Nil(t, deps)
		assert.Nil(t, cleanup)
		assert.Contains(t, err.Error(), "service URL validation failed (fail-closed)")
		assert.Contains(t, err.Error(), "BACKEND_API_MTLS_URL")
	})

	t.Run("MTLS_ENFORCE=true rejects plaintext BACKEND_API_MTLS_URL", func(t *testing.T) {
		unsetBootstrapEnv(t, "BACKEND_API_URL", "ALT_BACKEND_HOST")
		t.Setenv("MTLS_ENFORCE", "true")
		t.Setenv("BACKEND_API_MTLS_URL", "http://alt-backend:9102")
		t.Setenv("NEWS_CREATOR_HOST", "https://news-creator:9443")
		t.Setenv("INOREADER_SYNC", "disabled")
		t.Setenv("PP_DB_PORT", "invalid")

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		deps, cleanup, err := BuildDependencies(ctx, log, false)
		require.Error(t, err)
		assert.Nil(t, deps)
		assert.Nil(t, cleanup)
		assert.Contains(t, err.Error(), "service URL validation failed (fail-closed)")
		assert.Contains(t, err.Error(), "https")
	})

	t.Run("MTLS_ENFORCE=true accepts valid BACKEND_API_MTLS_URL even with leftover BACKEND_API_URL", func(t *testing.T) {
		unsetBootstrapEnv(t, "ALT_BACKEND_HOST")
		t.Setenv("MTLS_ENFORCE", "true")
		t.Setenv("BACKEND_API_URL", "http://alt-backend:9102")
		t.Setenv("BACKEND_API_MTLS_URL", "https://alt-data-hub:9443")
		t.Setenv("NEWS_CREATOR_HOST", "https://news-creator:9443")
		t.Setenv("INOREADER_SYNC", "disabled")
		// URL validation must pass and proceed to DB init, which fails immediately on invalid port.
		t.Setenv("PP_DB_PORT", "invalid")

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		deps, cleanup, err := BuildDependencies(ctx, log, false)
		require.Error(t, err)
		assert.Nil(t, deps)
		assert.Nil(t, cleanup)
		assert.NotContains(t, err.Error(), "service URL validation failed")
	})
}
