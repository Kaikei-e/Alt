package config

import (
	"os"
	"path/filepath"
	"testing"

	"mq-hub/internal/fsperm"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewConfig_OTelValidation(t *testing.T) {
	setBaseRequiredEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("REDIS_AUTH", "disabled")
		t.Setenv("MQHUB_AUTH_TOKEN", "valid-test-token-123456")
		t.Setenv("RASK_INGEST_TOKEN", "")
		t.Setenv("MTLS_LISTEN", "false")
	}

	t.Run("rejects invalid OTEL_ENABLED value fail-fast", func(t *testing.T) {
		setBaseRequiredEnv(t)
		t.Setenv("OTEL_ENABLED", "maybe")

		_, err := NewConfig()
		require.Error(t, err, "unrecognized OTEL_ENABLED must fail fast instead of silently disabling telemetry")
		assert.Contains(t, err.Error(), "OTEL_ENABLED")
	})

	t.Run("rejects missing RASK_INGEST_TOKEN_FILE when OTEL_ENABLED is true", func(t *testing.T) {
		setBaseRequiredEnv(t)
		t.Setenv("OTEL_ENABLED", "true")
		t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://rask-log-aggregator:4318")
		t.Setenv("RASK_INGEST_TOKEN_FILE", filepath.Join(t.TempDir(), "missing_rask_token"))

		_, err := NewConfig()
		require.Error(t, err, "missing RASK_INGEST_TOKEN_FILE must fail fast when OTel is enabled")
		assert.Contains(t, err.Error(), "RASK_INGEST_TOKEN")
	})

	t.Run("rejects empty RASK_INGEST_TOKEN_FILE when OTEL_ENABLED is true", func(t *testing.T) {
		setBaseRequiredEnv(t)
		emptyPath := filepath.Join(t.TempDir(), "empty_rask_token")
		require.NoError(t, os.WriteFile(emptyPath, []byte("   \n"), fsperm.SecretFile))

		t.Setenv("OTEL_ENABLED", "true")
		t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://rask-log-aggregator:4318")
		t.Setenv("RASK_INGEST_TOKEN_FILE", emptyPath)

		_, err := NewConfig()
		require.Error(t, err, "empty RASK_INGEST_TOKEN_FILE must fail fast when OTel is enabled")
		assert.Contains(t, err.Error(), "RASK_INGEST_TOKEN")
	})

	t.Run("rejects invalid OTEL_EXPORTER_OTLP_ENDPOINT when OTEL_ENABLED is true", func(t *testing.T) {
		setBaseRequiredEnv(t)
		tokenPath := filepath.Join(t.TempDir(), "rask_token")
		require.NoError(t, os.WriteFile(tokenPath, []byte("ValidRaskIngestToken123456"), fsperm.SecretFile))

		t.Setenv("OTEL_ENABLED", "true")
		t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "not-a-valid-endpoint")
		t.Setenv("RASK_INGEST_TOKEN_FILE", tokenPath)

		_, err := NewConfig()
		require.Error(t, err, "invalid OTEL_EXPORTER_OTLP_ENDPOINT must fail fast when OTel is enabled")
		assert.Contains(t, err.Error(), "OTEL_EXPORTER_OTLP_ENDPOINT")
	})

	t.Run("allows explicit OTEL_ENABLED=false without RASK_INGEST_TOKEN_FILE", func(t *testing.T) {
		setBaseRequiredEnv(t)
		t.Setenv("OTEL_ENABLED", "false")
		t.Setenv("RASK_INGEST_TOKEN_FILE", filepath.Join(t.TempDir(), "missing_rask_token"))

		_, err := NewConfig()
		require.NoError(t, err)
	})
}
