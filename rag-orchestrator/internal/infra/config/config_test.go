package config

import (
	"os"
	"strconv"
	"testing"

	"rag-orchestrator/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	if err := os.Setenv("DB_PASSWORD", "test-password"); err != nil {
		panic(err)
	}
	if err := os.Setenv("PEER_IDENTITY_MODE", "disabled"); err != nil {
		panic(err)
	}
	if err := os.Setenv("RAG_API_AUTH", "disabled"); err != nil {
		panic(err)
	}
	if err := os.Setenv("INFERENCE_AUTH", "disabled"); err != nil {
		panic(err)
	}
	// Load() fail-fasts without these (ADR-000954 D7): alt-data-hub is the
	// only route to alt_db and it accepts nothing but a client certificate,
	// so there is no configuration in which they are optional.
	for k, v := range map[string]string{
		"DATAHUB_MTLS_URL": "https://alt-data-hub:9443",
		"MTLS_CERT_FILE":   "/certs/svc-cert.pem",
		"MTLS_KEY_FILE":    "/certs/svc-key.pem",
		"MTLS_CA_FILE":     "/trust/ca-bundle.pem",
		"LLM_NUM_CTX":      "12288",
	} {
		if err := os.Setenv(k, v); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}

func TestLoad_DataHub_MTLSURLUnsetPanics(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	unsetEnv(t, "DATAHUB_MTLS_URL")

	assert.Panics(t, func() { Load() },
		"unset DATAHUB_MTLS_URL must fail startup; the plaintext surface it replaces no longer exists")
}

func TestLoad_DataHub_PlaintextURLPanics(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("DATAHUB_MTLS_URL", "http://alt-backend:9102")

	assert.Panics(t, func() { Load() },
		"an http:// data-hub URL is the dead pre-split endpoint and must never be accepted")
}

func TestLoad_DataHub_MissingCertMaterialPanics(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("DATAHUB_MTLS_URL", "https://alt-data-hub:9443")
	unsetEnv(t, "MTLS_CERT_FILE")
	unsetEnv(t, "MTLS_KEY_FILE")
	unsetEnv(t, "MTLS_CA_FILE")

	assert.Panics(t, func() { Load() },
		"the client certificate is the only credential alt-data-hub accepts")
}

func TestLoad_DataHub_FullyConfigured(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("DATAHUB_MTLS_URL", "https://alt-data-hub:9443")
	t.Setenv("DATAHUB_MTLS_SERVER_NAME", "alt-data-hub")
	t.Setenv("DATAHUB_TIMEOUT", "45")
	t.Setenv("MTLS_CERT_FILE", "/certs/svc-cert.pem")
	t.Setenv("MTLS_KEY_FILE", "/certs/svc-key.pem")
	t.Setenv("MTLS_CA_FILE", "/trust/ca-bundle.pem")

	cfg := Load()

	assert.Equal(t, "https://alt-data-hub:9443", cfg.DataHub.MTLSURL)
	assert.Equal(t, "alt-data-hub", cfg.DataHub.ServerName)
	assert.Equal(t, "/certs/svc-cert.pem", cfg.DataHub.CertFile)
	assert.Equal(t, "/certs/svc-key.pem", cfg.DataHub.KeyFile)
	assert.Equal(t, "/trust/ca-bundle.pem", cfg.DataHub.CAFile)
	assert.Equal(t, 45, cfg.DataHub.Timeout)
}

// ServerName is the one data-hub setting that may legitimately be empty:
// crypto/tls then derives it from the URL host, which is what makes the
// compose default (https://alt-data-hub:9443 against CERT_SANS=alt-data-hub)
// work without an extra variable. Empty must therefore NOT be a startup
// failure — but it must also not be quietly rewritten to something else.
func TestLoad_DataHub_ServerNameOptional(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("DATAHUB_MTLS_URL", "https://alt-data-hub:9443")
	unsetEnv(t, "DATAHUB_MTLS_SERVER_NAME")

	cfg := Load()

	assert.Empty(t, cfg.DataHub.ServerName)
}

// unsetEnv removes key for the duration of the test, restoring the prior
// value afterwards (t.Setenv registers the restore; os.Unsetenv then clears).
func unsetEnv(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "")
	_ = os.Unsetenv(key)
}

func TestLoad_PeerIdentityMode_UnsetPanics(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	unsetEnv(t, "PEER_IDENTITY_MODE")

	assert.Panics(t, func() { Load() },
		"unset PEER_IDENTITY_MODE must fail startup, never be inferred as disabled")
}

func TestLoad_PeerIdentityMode_InvalidValuePanics(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("PEER_IDENTITY_MODE", "yes-please")

	assert.Panics(t, func() { Load() })
}

func TestLoad_PeerIdentityMode_DisabledIsExplicit(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("PEER_IDENTITY_MODE", "disabled")

	cfg := Load()

	assert.Equal(t, PeerIdentityDisabled, cfg.PeerIdentity.Mode)
}

// MTLS_CERT_FILE/KEY/CA back both directions — the inbound Connect-RPC
// listener and the outbound alt-data-hub client — so unsetting them fails
// startup whichever loader reaches them first. The invariant under test is
// that the process refuses to start, not which loader reports it.
func TestLoad_PeerIdentityMode_MTLSRequiresCerts(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("PEER_IDENTITY_MODE", "mtls")
	unsetEnv(t, "MTLS_CERT_FILE")
	unsetEnv(t, "MTLS_KEY_FILE")
	unsetEnv(t, "MTLS_CA_FILE")

	assert.Panics(t, func() { Load() },
		"mtls mode without cert paths must fail startup")
}

func TestLoad_PeerIdentityMode_MTLSRequiresAllowlist(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("PEER_IDENTITY_MODE", "mtls")
	t.Setenv("MTLS_CERT_FILE", "/certs/svc-cert.pem")
	t.Setenv("MTLS_KEY_FILE", "/certs/svc-key.pem")
	t.Setenv("MTLS_CA_FILE", "/trust/ca-bundle.pem")
	unsetEnv(t, "PEER_IDENTITY_ALLOWED_PEERS")

	assert.Panics(t, func() { Load() },
		"mtls mode without a peer allowlist must fail startup")
}

func TestLoad_PeerIdentityMode_MTLSFullyConfigured(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("PEER_IDENTITY_MODE", "mtls")
	t.Setenv("MTLS_CERT_FILE", "/certs/rag-orchestrator/cert.pem")
	t.Setenv("MTLS_KEY_FILE", "/certs/rag-orchestrator/key.pem")
	t.Setenv("MTLS_CA_FILE", "/certs/ca/ca.pem")
	t.Setenv("PEER_IDENTITY_ALLOWED_PEERS", "alt-backend, alt-butterfly-facade")

	cfg := Load()

	assert.Equal(t, PeerIdentityMTLS, cfg.PeerIdentity.Mode)
	assert.Equal(t, "/certs/rag-orchestrator/cert.pem", cfg.PeerIdentity.CertFile)
	assert.Equal(t, "/certs/rag-orchestrator/key.pem", cfg.PeerIdentity.KeyFile)
	assert.Equal(t, "/certs/ca/ca.pem", cfg.PeerIdentity.CAFile)
	assert.Equal(t, []string{"alt-backend", "alt-butterfly-facade"}, cfg.PeerIdentity.AllowedPeers)
}

func TestLoad_RAGRetrievalParameters_Defaults(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	envVars := []string{
		"RAG_SEARCH_LIMIT",
		"RAG_QUOTA_ORIGINAL",
		"RAG_QUOTA_EXPANDED",
		"RAG_RRF_K",
	}
	for _, key := range envVars {
		_ = os.Unsetenv(key)
	}

	cfg := Load()

	assert.Equal(t, 50, cfg.RAG.SearchLimit, "searchLimit should default to 50")
	assert.Equal(t, 5, cfg.RAG.QuotaOriginal, "quotaOriginal should default to 5")
	assert.Equal(t, 5, cfg.RAG.QuotaExpanded, "quotaExpanded should default to 5")
	assert.InDelta(t, 60.0, cfg.RAG.RRFK, 1e-9, "rrfK should default to 60.0")
}

func TestLoad_RAGRetrievalParameters_FromEnv(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("RAG_SEARCH_LIMIT", "100")
	t.Setenv("RAG_QUOTA_ORIGINAL", "7")
	t.Setenv("RAG_QUOTA_EXPANDED", "3")
	t.Setenv("RAG_RRF_K", "50.0")

	cfg := Load()

	assert.Equal(t, 100, cfg.RAG.SearchLimit)
	assert.Equal(t, 7, cfg.RAG.QuotaOriginal)
	assert.Equal(t, 3, cfg.RAG.QuotaExpanded)
	assert.InDelta(t, 50.0, cfg.RAG.RRFK, 1e-9)
}

func TestLoad_TemporalBoostParameters_Defaults(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	envVars := []string{
		"TEMPORAL_BOOST_6H",
		"TEMPORAL_BOOST_12H",
		"TEMPORAL_BOOST_18H",
	}
	for _, key := range envVars {
		_ = os.Unsetenv(key)
	}

	cfg := Load()

	assert.InDelta(t, float32(1.3), cfg.Temporal.Boost6h, 1e-6)
	assert.InDelta(t, float32(1.15), cfg.Temporal.Boost12h, 1e-6)
	assert.InDelta(t, float32(1.05), cfg.Temporal.Boost18h, 1e-6)
}

func TestLoad_TemporalBoostParameters_FromEnv(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("TEMPORAL_BOOST_6H", "1.5")
	t.Setenv("TEMPORAL_BOOST_12H", "1.25")
	t.Setenv("TEMPORAL_BOOST_18H", "1.1")

	cfg := Load()

	assert.InDelta(t, float32(1.5), cfg.Temporal.Boost6h, 1e-6)
	assert.InDelta(t, float32(1.25), cfg.Temporal.Boost12h, 1e-6)
	assert.InDelta(t, float32(1.1), cfg.Temporal.Boost18h, 1e-6)
}

func TestGetEnvFloat64(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	tests := []struct {
		name     string
		envValue string
		fallback float64
		expected float64
	}{
		{
			name:     "valid value",
			envValue: "75.5",
			fallback: 60.0,
			expected: 75.5,
		},
		{
			name:     "invalid value uses fallback",
			envValue: "not-a-number",
			fallback: 60.0,
			expected: 60.0,
		},
		{
			name:     "empty uses fallback",
			envValue: "",
			fallback: 60.0,
			expected: 60.0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.envValue != "" {
				t.Setenv("TEST_FLOAT", tt.envValue)
			} else {
				_ = os.Unsetenv("TEST_FLOAT")
			}

			result := getEnvFloat64("TEST_FLOAT", tt.fallback)
			assert.InDelta(t, tt.expected, result, 1e-9)
		})
	}
}

func TestGetEnvFloat32(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	tests := []struct {
		name     string
		envValue string
		fallback float32
		expected float32
	}{
		{
			name:     "valid value",
			envValue: "1.5",
			fallback: 1.3,
			expected: 1.5,
		},
		{
			name:     "invalid value uses fallback",
			envValue: "invalid",
			fallback: 1.3,
			expected: 1.3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TEST_FLOAT32", tt.envValue)

			result := getEnvFloat32("TEST_FLOAT32", tt.fallback)
			assert.InDelta(t, tt.expected, result, 1e-6)
		})
	}
}

func TestLoad_DynamicLanguageAllocation_Default(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	_ = os.Unsetenv("RAG_DYNAMIC_LANGUAGE_ALLOCATION")

	cfg := Load()

	assert.True(t, cfg.RAG.DynamicLanguageAllocationEnabled, "dynamic language allocation should be enabled by default")
}

func TestLoad_DynamicLanguageAllocation_Disabled(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("RAG_DYNAMIC_LANGUAGE_ALLOCATION", "false")

	cfg := Load()

	assert.False(t, cfg.RAG.DynamicLanguageAllocationEnabled, "dynamic language allocation should be disabled when env var is false")
}

func TestDBConfig_DSN(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	db := DBConfig{
		Host:     "localhost",
		Port:     "5432",
		User:     "testuser",
		Password: "testpass",
		Name:     "testdb",
		SSLMode:  "disable",
	}

	expected := "postgres://" + db.User + ":" + db.Password + "@localhost:5432/testdb?sslmode=disable"
	assert.Equal(t, expected, db.DSN())
}

func TestLoad_ServerConfig_Defaults(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	_ = os.Unsetenv("PORT")
	_ = os.Unsetenv("CONNECT_PORT")

	cfg := Load()

	assert.Equal(t, "9010", cfg.Server.Port)
	assert.Equal(t, "9011", cfg.Server.ConnectPort)
}

func TestLoad_DBPoolConfig_Defaults(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	_ = os.Unsetenv("DB_MAX_CONNS")
	_ = os.Unsetenv("DB_MIN_CONNS")

	cfg := Load()

	assert.Equal(t, int32(20), cfg.DB.MaxConns)
	assert.Equal(t, int32(5), cfg.DB.MinConns)
}

func TestLoad_MorningLetterMaxTokens_Default(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	_ = os.Unsetenv("MORNING_LETTER_MAX_TOKENS")

	cfg := Load()

	assert.Equal(t, 4096, cfg.RAG.MorningLetterMaxTokens, "morning letter max tokens should default to 4096")
}

func TestLoad_MorningLetterMaxTokens_FromEnv(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("MORNING_LETTER_MAX_TOKENS", "6144")

	cfg := Load()

	assert.Equal(t, 6144, cfg.RAG.MorningLetterMaxTokens)
}

func TestLoad_RAGDefaultMaxTokens_UpdatedDefault(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	_ = os.Unsetenv("RAG_DEFAULT_MAX_TOKENS")

	cfg := Load()

	assert.Equal(t, 3072, cfg.RAG.MaxTokens, "RAG default max tokens should default to 3072")
}

func TestLoad_AugurKnowledgeModel_Default(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	_ = os.Unsetenv("AUGUR_KNOWLEDGE_MODEL")

	cfg := Load()

	assert.Equal(t, "gemma4-e4b-12k", cfg.Augur.Model, "AUGUR_KNOWLEDGE_MODEL should default to gemma4-e4b-12k (RAG-dedicated local-first)")
}

func TestLoad_AugurKnowledgeModel_FromEnv(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("AUGUR_KNOWLEDGE_MODEL", "swallow-8b-rag")

	cfg := Load()

	assert.Equal(t, "swallow-8b-rag", cfg.Augur.Model)
}

func TestLoad_MaxPromptTokens_Default(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	_ = os.Unsetenv("RAG_MAX_PROMPT_TOKENS")

	cfg := Load()

	assert.Equal(t, 6000, cfg.RAG.MaxPromptTokens, "MaxPromptTokens should default to 6000")
}

func TestLoad_MaxPromptTokens_FromEnv(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("RAG_MAX_PROMPT_TOKENS", "10000")

	cfg := Load()

	assert.Equal(t, 10000, cfg.RAG.MaxPromptTokens)
}

func TestLoad_ArticleContextTokens_Default(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	_ = os.Unsetenv("RAG_ARTICLE_CONTEXT_TOKENS")

	cfg := Load()

	assert.Equal(t, 1800, cfg.RAG.ArticleContextTokens)
}

func TestLoad_ArticleContextTokens_FromEnv(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("RAG_ARTICLE_CONTEXT_TOKENS", "2400")

	cfg := Load()

	assert.Equal(t, 2400, cfg.RAG.ArticleContextTokens)
}

func TestLoad_CacheConfig_Defaults(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	_ = os.Unsetenv("RAG_CACHE_SIZE")
	_ = os.Unsetenv("RAG_CACHE_TTL_MINUTES")

	cfg := Load()

	assert.Equal(t, 256, cfg.Cache.Size)
	assert.Equal(t, 10, cfg.Cache.TTL)
}

func TestLoad_Backend_RecapWorkerURL_DefaultAndFromEnv(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	// Unset: Load() must resolve the default from config, not leave the field
	// empty for a downstream silent fallback (CLAUDE.md rule 8/9). The default
	// must be recap-worker's real listen port (9005) — the port every other
	// consumer and the compose service definition use.
	_ = os.Unsetenv("RECAP_WORKER_URL")
	cfg := Load()
	assert.Equal(t, "http://recap-worker:9005", cfg.Backend.RecapWorkerURL)

	t.Setenv("RECAP_WORKER_URL", "http://recap-worker:9999")
	cfg = Load()
	assert.Equal(t, "http://recap-worker:9999", cfg.Backend.RecapWorkerURL)
}

func TestLoad_LLMBackend_DefaultAndFromEnv(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	_ = os.Unsetenv("LLM_BACKEND")

	cfg := Load()
	assert.Equal(t, "ollama", cfg.LLMBackend)

	t.Setenv("LLM_BACKEND", "eino")
	cfg = Load()
	assert.Equal(t, "eino", cfg.LLMBackend)
}

// TestLoad_RerankWindow_Defaults pins the two numbers apart: TopK shapes the
// output of the rerank stage, MaxCandidates shapes its input. Reusing TopK for
// both made reranking unable to promote anything it had not already ranked.
func TestLoad_RerankWindow_Defaults(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	for _, key := range []string{"RERANK_TOP_K", "RERANK_MAX_CANDIDATES", "RERANK_TIMEOUT"} {
		_ = os.Unsetenv(key)
	}

	cfg := Load()

	assert.Equal(t, 10, cfg.Rerank.TopK)
	assert.Equal(t, 40, cfg.Rerank.MaxCandidates)
}

// TestLoad_RerankTimeout_OutlastsTheServer: the rerank server enforces its own
// total budget (RERANK_SERVER_TIMEOUT, 10s including semaphore wait). A client
// that gives up first turns a slow-but-successful rerank into a silent fallback
// to retrieval order, and the reason never reaches either log.
func TestLoad_RerankTimeout_OutlastsTheServer(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	_ = os.Unsetenv("RERANK_TIMEOUT")

	cfg := Load()

	assert.Greater(t, cfg.Rerank.Timeout, rerankServerTimeoutSeconds,
		"the client deadline must outlast the server's own")
}

func TestLoad_RerankWindow_FromEnv(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("RERANK_TOP_K", "8")
	t.Setenv("RERANK_MAX_CANDIDATES", "15")
	t.Setenv("RERANK_TIMEOUT", "20")

	cfg := Load()

	assert.Equal(t, 8, cfg.Rerank.TopK)
	assert.Equal(t, 15, cfg.Rerank.MaxCandidates)
	assert.Equal(t, 20, cfg.Rerank.Timeout)
}

func TestLoad_DefaultMaxChunksMatchesRerankTopK(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	unsetEnv(t, "RAG_DEFAULT_MAX_CHUNKS")
	unsetEnv(t, "RERANK_TOP_K")

	cfg := Load()

	assert.Equal(t, cfg.Rerank.TopK, cfg.RAG.MaxChunks,
		"every hit the reranker keeps must reach the prompt; a smaller MaxChunks silently drops the tail")
}

func TestLoad_SovereignEventAuth(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Run("defaults to empty", func(t *testing.T) {
		unsetEnv(t, "SOVEREIGN_EVENT_TOKEN_FILE")
		unsetEnv(t, "SOVEREIGN_EVENT_AUTH")

		cfg := Load()
		assert.Empty(t, cfg.SovereignEventTokenFile)
		assert.Empty(t, cfg.SovereignEventAuth)
	})

	t.Run("loads from env", func(t *testing.T) {
		t.Setenv("SOVEREIGN_EVENT_TOKEN_FILE", "/run/secrets/sovereign_event_token")
		t.Setenv("SOVEREIGN_EVENT_AUTH", "disabled")

		cfg := Load()
		assert.Equal(t, "/run/secrets/sovereign_event_token", cfg.SovereignEventTokenFile)
		assert.Equal(t, "disabled", cfg.SovereignEventAuth)
	})
}

func TestLoad_APIAuth_UnsetPanics(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	unsetEnv(t, "RAG_API_AUTH")
	unsetEnv(t, "RAG_API_TOKEN_FILE")
	unsetEnv(t, "RAG_API_TOKEN")

	assert.Panics(t, func() { Load() },
		"missing RAG_API_TOKEN_FILE and RAG_API_TOKEN without RAG_API_AUTH=disabled must fail startup")
}

func TestLoad_APIAuth_Disabled(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("RAG_API_AUTH", "disabled")
	unsetEnv(t, "RAG_API_TOKEN_FILE")
	unsetEnv(t, "RAG_API_TOKEN")

	cfg := Load()
	assert.False(t, cfg.APIAuth.Enabled)
	assert.Empty(t, cfg.APIAuth.Token)
}

func TestLoad_APIAuth_TokenEnv(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	unsetEnv(t, "RAG_API_AUTH")
	unsetEnv(t, "RAG_API_TOKEN_FILE")
	token := "this-is-a-valid-token-with-at-least-24-characters"
	t.Setenv("RAG_API_TOKEN", token)

	cfg := Load()
	assert.True(t, cfg.APIAuth.Enabled)
	assert.Equal(t, token, cfg.APIAuth.Token)
}

func TestLoad_APIAuth_TokenEnvTooShortPanics(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	unsetEnv(t, "RAG_API_AUTH")
	unsetEnv(t, "RAG_API_TOKEN_FILE")
	t.Setenv("RAG_API_TOKEN", "too-short")

	assert.Panics(t, func() { Load() },
		"RAG_API_TOKEN shorter than 24 characters must panic")
}

func TestLoad_APIAuth_TokenFile(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	unsetEnv(t, "RAG_API_AUTH")
	unsetEnv(t, "RAG_API_TOKEN")
	token := "this-is-a-valid-token-from-file-at-least-24-chars"
	tmpFile, err := os.CreateTemp(t.TempDir(), "rag_token_*")
	require.NoError(t, err)
	_, err = tmpFile.WriteString(token + "\n")
	require.NoError(t, err)
	_ = tmpFile.Close()

	t.Setenv("RAG_API_TOKEN_FILE", tmpFile.Name())

	cfg := Load()
	assert.True(t, cfg.APIAuth.Enabled)
	assert.Equal(t, token, cfg.APIAuth.Token)
}

func TestLoad_APIAuth_TokenFileMissingPanics(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	unsetEnv(t, "RAG_API_AUTH")
	unsetEnv(t, "RAG_API_TOKEN")
	t.Setenv("RAG_API_TOKEN_FILE", "/non/existent/path/rag_api_token.txt")

	assert.Panics(t, func() { Load() },
		"unreadable RAG_API_TOKEN_FILE must panic")
}

func TestLoad_APIAuth_TokenFileTooShortPanics(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	unsetEnv(t, "RAG_API_AUTH")
	unsetEnv(t, "RAG_API_TOKEN")
	tmpFile, err := os.CreateTemp(t.TempDir(), "rag_token_*")
	require.NoError(t, err)
	_, err = tmpFile.WriteString("short\n")
	require.NoError(t, err)
	_ = tmpFile.Close()

	t.Setenv("RAG_API_TOKEN_FILE", tmpFile.Name())

	assert.Panics(t, func() { Load() },
		"RAG_API_TOKEN_FILE with token shorter than 24 chars must panic")
}

// writeTokenFile writes token followed by suffix to a fresh file and returns
// its path.
func writeTokenFile(t *testing.T, token, suffix string) string {
	t.Helper()
	tmpFile, err := os.CreateTemp(t.TempDir(), "inference_token_*")
	require.NoError(t, err)
	_, err = tmpFile.WriteString(token + suffix)
	require.NoError(t, err)
	require.NoError(t, tmpFile.Close())
	return tmpFile.Name()
}

// embedding-proxy, rerank-local and the generation proxy all reject a request
// without the bearer, so an unset token file is a misconfiguration, never a
// way to opt out.
func TestLoad_InferenceAuth_UnsetTokenFilePanics(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	unsetEnv(t, "INFERENCE_AUTH")
	unsetEnv(t, "INFERENCE_SERVICE_TOKEN_FILE")

	assert.Panics(t, func() { Load() },
		"missing INFERENCE_SERVICE_TOKEN_FILE without INFERENCE_AUTH=disabled must fail startup")
}

func TestLoad_InferenceAuth_EmptyTokenFilePathPanics(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	unsetEnv(t, "INFERENCE_AUTH")
	t.Setenv("INFERENCE_SERVICE_TOKEN_FILE", "")

	assert.Panics(t, func() { Load() },
		"an empty INFERENCE_SERVICE_TOKEN_FILE must fail startup, not silently drop the header")
}

func TestLoad_InferenceAuth_UnreadableTokenFilePanics(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	unsetEnv(t, "INFERENCE_AUTH")
	t.Setenv("INFERENCE_SERVICE_TOKEN_FILE", "/non/existent/inference_service_token")

	assert.Panics(t, func() { Load() })
}

// The same secret is rerank-local's credential, and rerank-server refuses to
// boot on one shorter than 16 characters.
func TestLoad_InferenceAuth_ShortTokenPanics(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	unsetEnv(t, "INFERENCE_AUTH")
	t.Setenv("INFERENCE_SERVICE_TOKEN_FILE", writeTokenFile(t, "short-token-15c", "\n"))

	assert.Panics(t, func() { Load() },
		"an inference token shorter than 16 chars must panic")
}

func TestLoad_InferenceAuth_OneTokenForEveryInferenceProxy(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "true")
	unsetEnv(t, "INFERENCE_AUTH")
	token := "1234567890abcdef"
	t.Setenv("INFERENCE_SERVICE_TOKEN_FILE", writeTokenFile(t, token, "\n"))

	cfg := Load()

	assert.True(t, cfg.InferenceAuth.Enabled)
	assert.Equal(t, token, cfg.InferenceAuth.Token)
	assert.Equal(t, token, cfg.Embedder.InferenceToken, "embedding-proxy")
	assert.Equal(t, token, cfg.Rerank.AuthToken, "rerank-local")
	assert.Equal(t, token, cfg.Augur.InferenceToken, "generation proxy")
}

func TestLoad_InferenceAuth_TerminalPadding(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "true")
	unsetEnv(t, "INFERENCE_AUTH")
	token := "valid-token-with-padding=="
	t.Setenv("INFERENCE_SERVICE_TOKEN_FILE", writeTokenFile(t, token, "\r\n"))

	cfg := Load()

	assert.Equal(t, token, cfg.Rerank.AuthToken)
}

func TestLoad_InferenceAuth_DisabledIsExplicit(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "true")
	t.Setenv("INFERENCE_AUTH", "disabled")
	unsetEnv(t, "INFERENCE_SERVICE_TOKEN_FILE")

	cfg := Load()

	assert.False(t, cfg.InferenceAuth.Enabled)
	assert.Empty(t, cfg.Embedder.InferenceToken)
	assert.Empty(t, cfg.Rerank.AuthToken)
	assert.Empty(t, cfg.Augur.InferenceToken)
}

// An unset upstream variable has to land on the service compose actually
// runs, not on a retired route that is unreachable or unauthenticated.
func TestLoad_UpstreamDefaultsMatchCompose(t *testing.T) {
	for _, key := range []string{
		"EMBEDDER_EXTERNAL", "EMBEDDER_EXTERNAL_URL",
		"AUGUR_EXTERNAL", "AUGUR_EXTERNAL_URL",
		"RERANK_URL", "SEARCH_INDEXER_URL",
	} {
		unsetEnv(t, key)
	}

	cfg := Load()

	assert.Equal(t, "http://embedding-proxy:11436", cfg.Embedder.URL)
	assert.Equal(t, "https://news-creator:9443", cfg.Augur.URL)
	assert.Equal(t, "http://rerank-local:8080", cfg.Rerank.URL)
	assert.Equal(t, "https://search-indexer:9443", cfg.Search.IndexerURL)
}

// search-indexer answers /v1/search only on its mTLS listener; plaintext :9300
// is health-only, so an http:// URL can only ever produce 404s.
func TestLoad_Search_PlaintextURLPanics(t *testing.T) {
	t.Setenv("SEARCH_INDEXER_URL", "http://search-indexer:9300")

	assert.Panics(t, func() { Load() })
}

func TestLoad_Search_CarriesClientCertMaterial(t *testing.T) {
	t.Setenv("SEARCH_INDEXER_URL", "https://search-indexer:9443")
	t.Setenv("SEARCH_INDEXER_TIMEOUT", "7")

	cfg := Load()

	assert.Equal(t, "https://search-indexer:9443", cfg.Search.IndexerURL)
	assert.Equal(t, 7, cfg.Search.Timeout)
	assert.Equal(t, "/certs/svc-cert.pem", cfg.Search.CertFile)
	assert.Equal(t, "/certs/svc-key.pem", cfg.Search.KeyFile)
	assert.Equal(t, "/trust/ca-bundle.pem", cfg.Search.CAFile)
}

func TestLoadDBConfig_FailFastAndLoadsServerEnv(t *testing.T) {
	t.Run("missing DB_PASSWORD and DB_PASSWORD_FILE returns error", func(t *testing.T) {
		unsetEnv(t, "DB_PASSWORD")
		unsetEnv(t, "DB_PASSWORD_FILE")

		_, err := LoadDBConfig()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "DB_PASSWORD")
	})

	t.Run("reads DB_PASSWORD and server defaults", func(t *testing.T) {
		t.Setenv("DB_PASSWORD", "secret-pw")
		unsetEnv(t, "DB_PASSWORD_FILE")
		unsetEnv(t, "DB_HOST")
		unsetEnv(t, "DB_PORT")
		unsetEnv(t, "DB_USER")
		unsetEnv(t, "DB_NAME")
		unsetEnv(t, "DB_SSL_MODE")

		db, err := LoadDBConfig()
		require.NoError(t, err)
		assert.Equal(t, "postgres://rag_user:secret-pw@rag-db:5432/rag_db?sslmode=disable", db.DSN())
	})

	t.Run("reads DB_PASSWORD_FILE", func(t *testing.T) {
		unsetEnv(t, "DB_PASSWORD")
		t.Setenv("DB_PASSWORD_FILE", writeTokenFile(t, "file-pw", "\n"))
		t.Setenv("DB_HOST", "127.0.0.1")
		t.Setenv("DB_PORT", "5436")

		db, err := LoadDBConfig()
		require.NoError(t, err)
		assert.Equal(t, "postgres://rag_user:file-pw@127.0.0.1:5436/rag_db?sslmode=disable", db.DSN())
	})
}

func TestLoadEmbedderConfig_FailFastAndLoadsServerEnv(t *testing.T) {
	t.Run("missing inference auth fails fast", func(t *testing.T) {
		unsetEnv(t, "INFERENCE_AUTH")
		unsetEnv(t, "INFERENCE_SERVICE_TOKEN_FILE")

		_, err := LoadEmbedderConfig()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "INFERENCE_SERVICE_TOKEN_FILE")
	})

	t.Run("loads server embedder settings", func(t *testing.T) {
		t.Setenv("INFERENCE_AUTH", "disabled")
		t.Setenv("EMBEDDER_EXTERNAL", "http://localhost:11436")
		t.Setenv("EMBEDDING_MODEL", "bge-m3")
		t.Setenv("EMBEDDER_TIMEOUT", "45")

		emb, err := LoadEmbedderConfig()
		require.NoError(t, err)
		assert.Equal(t, "http://localhost:11436", emb.URL)
		assert.Equal(t, "bge-m3", emb.Model)
		assert.Equal(t, 45, emb.Timeout)
	})
}

func TestLoad_LLMNumCtx_UnsetPanics(t *testing.T) {
	t.Setenv("RERANK_ENABLED", "false")
	unsetEnv(t, "LLM_NUM_CTX")

	assert.Panics(t, func() { Load() },
		"unset LLM_NUM_CTX must fail startup rather than guessing a context window")
}

func TestLoad_LLMNumCtx_EmptyOrInvalidPanics(t *testing.T) {
	cases := []struct {
		name  string
		value string
	}{
		{name: "empty", value: ""},
		{name: "whitespace", value: "   "},
		{name: "non_numeric", value: "twelve-k"},
		{name: "float", value: "12288.5"},
		{name: "zero", value: "0"},
		{name: "negative", value: "-4096"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RERANK_ENABLED", "false")
			t.Setenv("LLM_NUM_CTX", tc.value)

			assert.Panics(t, func() { Load() },
				"LLM_NUM_CTX=%q must fail startup", tc.value)
		})
	}
}

func TestLoad_LLMNumCtx_MustExceedMaxOutputLimitPlusSafetyMargin(t *testing.T) {
	t.Run("defaults_corrective_retry_4608_plus_safety_margin", func(t *testing.T) {
		t.Setenv("RERANK_ENABLED", "false")
		unsetEnv(t, "RAG_DEFAULT_MAX_TOKENS")
		unsetEnv(t, "MORNING_LETTER_MAX_TOKENS")

		// Defaults: RAG_DEFAULT_MAX_TOKENS=3072 -> corrective retry 4608 (> MORNING_LETTER_MAX_TOKENS=4096).
		// Floor = max(4608, 4096) + 1024 = 5632.
		limit := max(domain.CorrectiveRetryMaxTokens(3072), 4096) + domain.PromptBudgetSafetyMargin
		require.Equal(t, 5632, limit)

		t.Setenv("LLM_NUM_CTX", "5121")
		assert.Panics(t, func() { Load() }, "LLM_NUM_CTX above morning letter floor but below corrective retry floor must panic")

		t.Setenv("LLM_NUM_CTX", strconv.Itoa(limit-1))
		assert.Panics(t, func() { Load() }, "LLM_NUM_CTX below max output + safety margin must panic")

		t.Setenv("LLM_NUM_CTX", strconv.Itoa(limit))
		assert.Panics(t, func() { Load() }, "LLM_NUM_CTX equal to max output + safety margin leaves zero prompt budget and must panic")

		t.Setenv("LLM_NUM_CTX", strconv.Itoa(limit+1))
		assert.NotPanics(t, func() {
			cfg := Load()
			require.NotNil(t, cfg)
			assert.Equal(t, limit+1, cfg.RAG.LLMNumCtx)
		}, "LLM_NUM_CTX one above max output + safety margin must succeed")
	})

	t.Run("custom_larger_default_max_tokens_retry_governs_minimum", func(t *testing.T) {
		t.Setenv("RERANK_ENABLED", "false")
		t.Setenv("RAG_DEFAULT_MAX_TOKENS", "6000")
		t.Setenv("MORNING_LETTER_MAX_TOKENS", "4096")

		// CorrectiveRetryMaxTokens(6000) = 9000; max(9000, 4096) + 1024 = 10024.
		limit := max(domain.CorrectiveRetryMaxTokens(6000), 4096) + domain.PromptBudgetSafetyMargin
		require.Equal(t, 10024, limit)

		t.Setenv("LLM_NUM_CTX", strconv.Itoa(limit))
		assert.Panics(t, func() { Load() })

		t.Setenv("LLM_NUM_CTX", strconv.Itoa(limit+1))
		assert.NotPanics(t, func() {
			cfg := Load()
			require.NotNil(t, cfg)
			assert.Equal(t, limit+1, cfg.RAG.LLMNumCtx)
		})
	})

	t.Run("custom_larger_morning_letter_max_tokens_governs_minimum", func(t *testing.T) {
		t.Setenv("RERANK_ENABLED", "false")
		t.Setenv("RAG_DEFAULT_MAX_TOKENS", "3072")
		t.Setenv("MORNING_LETTER_MAX_TOKENS", "8192")

		// max(CorrectiveRetryMaxTokens(3072)=4608, 8192) + 1024 = 9216.
		limit := max(domain.CorrectiveRetryMaxTokens(3072), 8192) + domain.PromptBudgetSafetyMargin
		require.Equal(t, 9216, limit)

		t.Setenv("LLM_NUM_CTX", strconv.Itoa(limit))
		assert.Panics(t, func() { Load() })

		t.Setenv("LLM_NUM_CTX", strconv.Itoa(limit+1))
		assert.NotPanics(t, func() {
			cfg := Load()
			require.NotNil(t, cfg)
			assert.Equal(t, limit+1, cfg.RAG.LLMNumCtx)
		})
	})

	t.Run("small_rag_max_tokens_uses_retry_floor_above_morning_letter", func(t *testing.T) {
		t.Setenv("RERANK_ENABLED", "false")
		t.Setenv("RAG_DEFAULT_MAX_TOKENS", "256")
		t.Setenv("MORNING_LETTER_MAX_TOKENS", "400")

		// CorrectiveRetryMaxTokens(256) = 512 (> 400); 512 + 1024 = 1536.
		limit := max(domain.CorrectiveRetryMaxTokens(256), 400) + domain.PromptBudgetSafetyMargin
		require.Equal(t, 1536, limit)

		t.Setenv("LLM_NUM_CTX", strconv.Itoa(limit))
		assert.Panics(t, func() { Load() })

		t.Setenv("LLM_NUM_CTX", strconv.Itoa(limit+1))
		assert.NotPanics(t, func() {
			cfg := Load()
			require.NotNil(t, cfg)
			assert.Equal(t, limit+1, cfg.RAG.LLMNumCtx)
		})
	})
}
