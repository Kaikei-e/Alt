package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMQHubAuth_RetiredBearerNotRequired(t *testing.T) {
	_, verifyPEM := marshalTestEd25519SPKIPEM(t)
	verifyKeyFile := writeBackendVerifyKeyFile(t, verifyPEM)
	t.Setenv("BACKEND_TOKEN_VERIFY_KEY_FILE", "")

	t.Run("ValidateBackendConfig succeeds when MQHUB_ENABLED=true without token", func(t *testing.T) {
		t.Setenv("BACKEND_TOKEN_VERIFY_KEY_FILE", verifyKeyFile)
		cfg := &Config{
			AppEnv:        "development",
			Server:        ServerConfig{CORSAllowedOrigins: []string{"http://localhost:3000"}},
			Sovereign:     SovereignConfig{URL: "http://sovereign:9500", AdminAuth: "disabled"},
			SearchIndexer: SearchIndexerConfig{ConnectURL: "https://search-indexer:9443"},
			Rag: RAGConfig{
				OrchestratorURL:        "http://rag:8000",
				OrchestratorConnectURL: "http://rag:8001",
				APIAuth:                "disabled",
			},
			PreProcessor: PreProcessorConfig{
				URL:        "https://pre-processor:9443",
				ConnectURL: "https://pre-processor:9443",
			},
			WebPush:            WebPushConfig{PublicKey: "vapid-key"},
			ReadingQueue:       ReadingQueueConfig{Cap: 7, TTLHours: 48},
			ReadingConnections: ReadingConnectionsConfig{Mode: "disabled"},
			MQHub: MQHubConfig{
				Enabled:    true,
				ConnectURL: "https://mq-hub:9443",
			},
		}
		require.NoError(t, ValidateBackendConfig(cfg))
	})

	t.Run("ValidateDataHubConfig succeeds when MQHUB_ENABLED=true without token", func(t *testing.T) {
		cfg := &Config{
			AppEnv:  "development",
			AuthHub: AuthHubConfig{URL: "https://auth-hub:9443"},
			Auth: AuthConfig{
				InternalAuthSecret: "internal-123456789012345678901234",
			},
			Sovereign: SovereignConfig{
				URL:       "http://sovereign:9500",
				EventAuth: "disabled",
			},
			MQHub: MQHubConfig{
				Enabled:    true,
				ConnectURL: "https://mq-hub:9443",
			},
		}
		require.NoError(t, ValidateDataHubConfig(cfg))
	})

	t.Run("ValidateHarvesterConfig succeeds when MQHUB_ENABLED=true without token", func(t *testing.T) {
		cfg := &Config{
			AppEnv: "development",
			Sovereign: SovereignConfig{
				URL:       "http://sovereign:9500",
				EventAuth: "disabled",
			},
			Rag: RAGConfig{
				OrchestratorURL:        "http://rag:8000",
				OrchestratorConnectURL: "http://rag:8001",
				APIAuth:                "disabled",
			},
			MQHub: MQHubConfig{
				Enabled:    true,
				ConnectURL: "https://mq-hub:9443",
			},
		}
		require.NoError(t, ValidateHarvesterConfig(cfg))
	})
}
