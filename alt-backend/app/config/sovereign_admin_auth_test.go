package config

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/internal/fsperm"
)

func writeTempTokenFile(t *testing.T, filename, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, filename)
	require.NoError(t, os.WriteFile(path, []byte(content), fsperm.SecretFile))
	return path
}

func newValidBackendConfigForSovereignAdminTest(t *testing.T, appEnv string) *Config {
	t.Helper()

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	spki, err := x509.MarshalPKIXPublicKey(pub)
	require.NoError(t, err)
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: spki})
	keyFile := filepath.Join(t.TempDir(), "verify.pub.pem")
	require.NoError(t, os.WriteFile(keyFile, pubPEM, fsperm.SecretFile))
	t.Setenv("BACKEND_TOKEN_VERIFY_KEY_FILE", keyFile)

	return &Config{
		AppEnv: appEnv,
		Server: ServerConfig{
			CORSAllowedOrigins: []string{"http://localhost:4173"},
		},
		Auth: AuthConfig{
			BackendTokenPublicKey: pub,
		},
		Sovereign: SovereignConfig{
			URL:        "http://knowledge-sovereign:9500",
			MetricsURL: "http://knowledge-sovereign:9501",
		},
		SearchIndexer: SearchIndexerConfig{
			ConnectURL: "https://search-indexer:9443",
		},
		MQHub: MQHubConfig{
			Enabled:    false,
			ConnectURL: "http://mq-hub:9500",
		},
		Rag: RAGConfig{
			OrchestratorURL:        "https://rag-orchestrator:9010",
			OrchestratorConnectURL: "https://rag-orchestrator:9011",
			APIToken:               "valid-rag-api-token-with-24-plus-chars",
		},
		PreProcessor: PreProcessorConfig{
			URL:        "https://pre-processor:9443",
			ConnectURL: "https://pre-processor:9443",
		},
		WebPush: WebPushConfig{
			PublicKey: "test-vapid-public-key",
		},
		ReadingQueue: ReadingQueueConfig{
			Cap:      7,
			TTLHours: 48,
		},
		ReadingConnections: ReadingConnectionsConfig{
			Mode: "disabled",
		},
	}
}

func TestValidateBackendConfig_SovereignAdminTokenFailFast(t *testing.T) {
	const validToken = "valid-sovereign-admin-token-12345"

	t.Run("fails fast when neither SOVEREIGN_ADMIN_TOKEN_FILE nor SOVEREIGN_ADMIN_TOKEN is set", func(t *testing.T) {
		t.Setenv("SOVEREIGN_ADMIN_TOKEN_FILE", "")
		t.Setenv("SOVEREIGN_ADMIN_TOKEN", "")
		t.Setenv("SOVEREIGN_ADMIN_AUTH", "")

		err := ValidateBackendConfig(newValidBackendConfigForSovereignAdminTest(t, "development"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "SOVEREIGN_ADMIN_TOKEN_FILE")
	})

	t.Run("fails fast when SOVEREIGN_ADMIN_TOKEN_FILE cannot be read", func(t *testing.T) {
		t.Setenv("SOVEREIGN_ADMIN_TOKEN_FILE", "/nonexistent/sovereign_admin_token")
		t.Setenv("SOVEREIGN_ADMIN_TOKEN", "")
		t.Setenv("SOVEREIGN_ADMIN_AUTH", "")

		err := ValidateBackendConfig(newValidBackendConfigForSovereignAdminTest(t, "development"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "SOVEREIGN_ADMIN_TOKEN_FILE")
	})

	t.Run("fails fast when SOVEREIGN_ADMIN_TOKEN_FILE is empty", func(t *testing.T) {
		path := writeTempTokenFile(t, "sovereign_admin_token", "   \n")
		t.Setenv("SOVEREIGN_ADMIN_TOKEN_FILE", path)
		t.Setenv("SOVEREIGN_ADMIN_TOKEN", "")
		t.Setenv("SOVEREIGN_ADMIN_AUTH", "")

		err := ValidateBackendConfig(newValidBackendConfigForSovereignAdminTest(t, "development"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "SOVEREIGN_ADMIN_TOKEN_FILE")
	})

	t.Run("refuses SOVEREIGN_ADMIN_AUTH=disabled in production", func(t *testing.T) {
		t.Setenv("SOVEREIGN_ADMIN_TOKEN_FILE", "")
		t.Setenv("SOVEREIGN_ADMIN_TOKEN", "")
		t.Setenv("SOVEREIGN_ADMIN_AUTH", "disabled")

		err := ValidateBackendConfig(newValidBackendConfigForSovereignAdminTest(t, "production"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "SOVEREIGN_ADMIN_AUTH=disabled")
	})

	t.Run("accepts explicit SOVEREIGN_ADMIN_AUTH=disabled outside production", func(t *testing.T) {
		t.Setenv("SOVEREIGN_ADMIN_TOKEN_FILE", "")
		t.Setenv("SOVEREIGN_ADMIN_TOKEN", "")
		t.Setenv("SOVEREIGN_ADMIN_AUTH", "disabled")

		err := ValidateBackendConfig(newValidBackendConfigForSovereignAdminTest(t, "development"))
		require.NoError(t, err)
	})

	t.Run("accepts valid SOVEREIGN_ADMIN_TOKEN_FILE in production", func(t *testing.T) {
		path := writeTempTokenFile(t, "sovereign_admin_token", validToken+"\n")
		t.Setenv("SOVEREIGN_ADMIN_TOKEN_FILE", path)
		t.Setenv("SOVEREIGN_ADMIN_TOKEN", "")
		t.Setenv("SOVEREIGN_ADMIN_AUTH", "")

		err := ValidateBackendConfig(newValidBackendConfigForSovereignAdminTest(t, "production"))
		require.NoError(t, err)
	})
}
