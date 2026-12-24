package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewConfig_ReplyStreamSweepEnabled(t *testing.T) {
	setValidMTLSListenerEnv(t)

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

func TestNewConfig_MTLSAlwaysRequiredAndTokenRetired(t *testing.T) {
	t.Run("MTLS_LISTEN=false is rejected", func(t *testing.T) {
		setValidMTLSListenerEnv(t)
		t.Setenv("MTLS_LISTEN", "false")

		_, err := NewConfig()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MTLS_LISTEN")
	})

	t.Run("unset MTLS_LISTEN still requires mTLS config", func(t *testing.T) {
		setValidMTLSListenerEnv(t)
		t.Setenv("MTLS_LISTEN", "")
		t.Setenv("MTLS_ALLOWED_PEERS", "")

		_, err := NewConfig()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MTLS_ALLOWED_PEERS")
	})

	t.Run("succeeds without MQHUB_AUTH_TOKEN or MQHUB_AUTH_TOKEN_FILE", func(t *testing.T) {
		setValidMTLSListenerEnv(t)
		t.Setenv("MTLS_LISTEN", "")

		cfg, err := NewConfig()
		require.NoError(t, err)
		assert.Equal(t, []string{"alt-backend", "alt-data-hub"}, cfg.MTLSAllowedPeers)
	})

	t.Run("ignores leftover MQHUB_AUTH_TOKEN and MQHUB_AUTH_TOKEN_FILE", func(t *testing.T) {
		setValidMTLSListenerEnv(t)
		t.Setenv("MQHUB_AUTH_TOKEN", "retired-token")
		t.Setenv("MQHUB_AUTH_TOKEN_FILE", "/nonexistent/retired-token-file")

		_, err := NewConfig()
		require.NoError(t, err)
	})
}
