package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewConfig_ReplyStreamSweepEnabled(t *testing.T) {
	t.Setenv("REDIS_AUTH", "disabled")
	t.Setenv("MQHUB_AUTH_TOKEN", "valid-test-token-123456")
	t.Setenv("MTLS_LISTEN", "false")
	t.Setenv("OTEL_ENABLED", "false")

	t.Run("defaults to enabled when unset", func(t *testing.T) {
		t.Setenv("REPLY_STREAM_SWEEP_ENABLED", "")
		cfg, err := NewConfig()
		require.NoError(t, err)
		assert.True(t, cfg.ReplyStreamSweepEnabled)
	})

	t.Run("can be explicitly disabled", func(t *testing.T) {
		t.Setenv("REPLY_STREAM_SWEEP_ENABLED", "false")
		cfg, err := NewConfig()
		require.NoError(t, err)
		assert.False(t, cfg.ReplyStreamSweepEnabled)
	})

	t.Run("fails fast on an unparseable value", func(t *testing.T) {
		t.Setenv("REPLY_STREAM_SWEEP_ENABLED", "sometimes")
		_, err := NewConfig()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "REPLY_STREAM_SWEEP_ENABLED")
	})
}

func TestNewConfig_MTLSListenExplicitOptOutRequired(t *testing.T) {
	t.Setenv("REDIS_AUTH", "disabled")
	t.Setenv("MQHUB_AUTH_TOKEN", "valid-test-token-123456")
	t.Setenv("OTEL_ENABLED", "false")

	t.Run("unset MTLS_LISTEN fails fast instead of silently running plaintext-only", func(t *testing.T) {
		t.Setenv("MTLS_LISTEN", "")
		_, err := NewConfig()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MTLS_LISTEN")
	})

	t.Run("explicit MTLS_LISTEN=false allows plaintext-only startup", func(t *testing.T) {
		t.Setenv("MTLS_LISTEN", "false")
		cfg, err := NewConfig()
		require.NoError(t, err)
		assert.False(t, cfg.MTLSListen)
	})
}
