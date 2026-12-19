package config

import (
	"os"
	"path/filepath"
	"testing"

	"mq-hub/internal/fsperm"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeTempSecretFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(p, []byte(content), fsperm.SecretFile))
	return p
}

func setValidMTLSListenerEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	certFile := writeTempSecretFile(t, dir, "svc-cert.pem", "stub-cert")
	keyFile := writeTempSecretFile(t, dir, "svc-key.pem", "stub-key")
	caFile := writeTempSecretFile(t, dir, "ca-bundle.pem", "stub-ca")
	pwFile := writeTempSecretFile(t, dir, "pki-agent-mq-hub-jwk", "test-jwk-password\n")

	t.Setenv("REDIS_AUTH", "disabled")
	t.Setenv("MQHUB_AUTH_TOKEN", "valid-test-token-123456")
	t.Setenv("MTLS_LISTEN", "true")
	t.Setenv("MTLS_PORT", "9443")
	t.Setenv("MTLS_CERT_FILE", certFile)
	t.Setenv("MTLS_KEY_FILE", keyFile)
	t.Setenv("MTLS_CA_FILE", caFile)
	t.Setenv("MTLS_ALLOWED_PEERS", "alt-backend,alt-data-hub")
	t.Setenv("PKI_ENROLLMENT", "disabled")
	t.Setenv("CERT_SUBJECT", "mq-hub")
	t.Setenv("CERT_SANS", "mq-hub,localhost")
	t.Setenv("CERT_PATH", certFile)
	t.Setenv("KEY_PATH", keyFile)
	t.Setenv("STEP_CA_URL", "https://step-ca:9000")
	t.Setenv("STEP_CA_ROOT_FILE", caFile)
	t.Setenv("STEP_CA_PROVISIONER", "pki-agent-mq-hub")
	t.Setenv("STEP_CA_PROVISIONER_PASSWORD_FILE", pwFile)
	return dir
}

func TestNewConfig_MTLSListenerFailsFastWhenMisconfigured(t *testing.T) {
	t.Run("missing MTLS_ALLOWED_PEERS fails startup", func(t *testing.T) {
		setValidMTLSListenerEnv(t)
		t.Setenv("MTLS_ALLOWED_PEERS", "")

		_, err := NewConfig()
		require.Error(t, err, "empty allow-list would fail open and accept any CA-issued peer cert")
		assert.Contains(t, err.Error(), "MTLS_ALLOWED_PEERS")
	})

	t.Run("blank-only MTLS_ALLOWED_PEERS fails startup", func(t *testing.T) {
		setValidMTLSListenerEnv(t)
		t.Setenv("MTLS_ALLOWED_PEERS", " , , ")

		_, err := NewConfig()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MTLS_ALLOWED_PEERS")
	})

	missingTLSFiles := []struct {
		name string
		key  string
	}{
		{name: "missing MTLS_CERT_FILE", key: "MTLS_CERT_FILE"},
		{name: "missing MTLS_KEY_FILE", key: "MTLS_KEY_FILE"},
		{name: "missing MTLS_CA_FILE", key: "MTLS_CA_FILE"},
	}
	for _, tc := range missingTLSFiles {
		t.Run(tc.name+" fails startup", func(t *testing.T) {
			setValidMTLSListenerEnv(t)
			t.Setenv(tc.key, "")

			_, err := NewConfig()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.key)
		})
	}

	t.Run("unparseable MTLS_LISTEN fails startup", func(t *testing.T) {
		setValidMTLSListenerEnv(t)
		t.Setenv("MTLS_LISTEN", "maybe")

		_, err := NewConfig()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MTLS_LISTEN")
	})

	t.Run("unparseable MTLS_PORT fails startup", func(t *testing.T) {
		setValidMTLSListenerEnv(t)
		t.Setenv("MTLS_PORT", "not-a-port")

		_, err := NewConfig()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MTLS_PORT")
	})

	t.Run("enrollment enabled with non-https STEP_CA_URL fails startup", func(t *testing.T) {
		setValidMTLSListenerEnv(t)
		t.Setenv("PKI_ENROLLMENT", "enabled")
		t.Setenv("STEP_CA_URL", "http://step-ca:9000")

		_, err := NewConfig()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "STEP_CA_URL")
	})

	t.Run("enrollment enabled with shared pki-agent provisioner fails startup", func(t *testing.T) {
		setValidMTLSListenerEnv(t)
		t.Setenv("PKI_ENROLLMENT", "enabled")
		t.Setenv("STEP_CA_PROVISIONER", "pki-agent")

		_, err := NewConfig()
		require.Error(t, err, "shared JWK provisioner is forbidden by ADR-000978")
	})

	t.Run("enrollment enabled with wrong subject provisioner fails startup", func(t *testing.T) {
		setValidMTLSListenerEnv(t)
		t.Setenv("PKI_ENROLLMENT", "enabled")
		t.Setenv("STEP_CA_PROVISIONER", "pki-agent-alt-backend")

		_, err := NewConfig()
		require.Error(t, err)
	})

	t.Run("enrollment enabled with step_ca_root_password fails startup", func(t *testing.T) {
		setValidMTLSListenerEnv(t)
		t.Setenv("PKI_ENROLLMENT", "enabled")
		t.Setenv("STEP_CA_PROVISIONER_PASSWORD_FILE", "/run/secrets/step_ca_root_password")

		_, err := NewConfig()
		require.Error(t, err, "CA root password must never be mounted into a workload")
	})

	t.Run("enrollment enabled with missing provisioner password file fails startup", func(t *testing.T) {
		setValidMTLSListenerEnv(t)
		t.Setenv("PKI_ENROLLMENT", "enabled")
		t.Setenv("STEP_CA_PROVISIONER_PASSWORD_FILE", "")

		_, err := NewConfig()
		require.Error(t, err)
	})

	t.Run("invalid PKI_ENROLLMENT mode fails startup", func(t *testing.T) {
		setValidMTLSListenerEnv(t)
		t.Setenv("PKI_ENROLLMENT", "auto")

		_, err := NewConfig()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "PKI_ENROLLMENT")
	})
}
