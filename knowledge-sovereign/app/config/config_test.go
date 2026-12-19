package config

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"knowledge-sovereign/internal/fsperm"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_RequiresDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	_, err := Load()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "DATABASE_URL")
}

func TestLoad_DefaultAddresses(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("LISTEN_ADDR", "")
	t.Setenv("METRICS_ADDR", "")
	t.Setenv("SERVICE_SECRET", "")
	t.Setenv("SERVICE_SECRET_FILE", "")
	t.Setenv("SNAPSHOT_DIR", "")
	t.Setenv("ARCHIVE_DIR", "")
	t.Setenv("BUILD_REF", "")
	t.Setenv("SCHEMA_VERSION", "")
	t.Setenv("ADMIN_TOKEN", "")
	t.Setenv("ADMIN_TOKEN_FILE", "")
	t.Setenv("ADMIN_AUTH", "disabled")
	t.Setenv("EVENT_TOKEN", "")
	t.Setenv("EVENT_TOKEN_FILE", "")
	t.Setenv("EVENT_AUTH", "disabled")
	t.Setenv("MTLS_LISTEN", "false")

	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, ":9500", cfg.ListenAddr)
	assert.Equal(t, ":9501", cfg.MetricsAddr)
	assert.Equal(t, "/data/snapshots", cfg.SnapshotDir)
	assert.Equal(t, "/tmp/archives", cfg.ArchiveDir)
	assert.Equal(t, "dev", cfg.BuildRef)
	assert.Equal(t, "00032", cfg.SchemaVersion)
	assert.Equal(t, 5*time.Second, cfg.ProjectorTickInterval)
}

// The admin surface writes snapshots to a host bind mount and exports whole
// partitions. An unset ADMIN_TOKEN used to disable that gate silently, which
// is exactly the "config omission is indistinguishable from intentional
// disable" shape CLAUDE.md Rule 9 forbids.
func TestLoad_RequiresAdminTokenUnlessExplicitlyDisabled(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_TOKEN", "")
	t.Setenv("ADMIN_TOKEN_FILE", "")
	t.Setenv("ADMIN_AUTH", "")

	_, err := Load()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ADMIN_TOKEN")
}

func TestLoad_AdminTokenFromEnv(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_TOKEN", "s3cret-admin-token-value-long")
	t.Setenv("ADMIN_TOKEN_FILE", "")
	t.Setenv("ADMIN_AUTH", "")
	t.Setenv("EVENT_AUTH", "disabled")
	t.Setenv("MTLS_LISTEN", "false")

	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "s3cret-admin-token-value-long", cfg.AdminToken)
	assert.True(t, cfg.AdminAuthEnabled)
}

func TestLoad_AdminTokenFromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "admin_token")
	require.NoError(t, os.WriteFile(path, []byte("  file-token-that-is-long-enough\n"), fsperm.SecretFile))

	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_TOKEN", "")
	t.Setenv("ADMIN_TOKEN_FILE", path)
	t.Setenv("ADMIN_AUTH", "")
	t.Setenv("EVENT_AUTH", "disabled")
	t.Setenv("MTLS_LISTEN", "false")

	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "file-token-that-is-long-enough", cfg.AdminToken)
	assert.True(t, cfg.AdminAuthEnabled)
}

// Disabling admin auth must be an explicit choice, never inferred.
func TestLoad_AdminAuthExplicitlyDisabled(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_TOKEN", "")
	t.Setenv("ADMIN_TOKEN_FILE", "")
	t.Setenv("ADMIN_AUTH", "disabled")
	t.Setenv("EVENT_AUTH", "disabled")
	t.Setenv("MTLS_LISTEN", "false")

	cfg, err := Load()
	require.NoError(t, err)
	assert.False(t, cfg.AdminAuthEnabled)
	assert.Empty(t, cfg.AdminToken)
}

func TestLoad_RejectsShortAdminToken(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_TOKEN", "short")
	t.Setenv("ADMIN_TOKEN_FILE", "")
	t.Setenv("ADMIN_AUTH", "")
	t.Setenv("EVENT_AUTH", "disabled")

	_, err := Load()
	require.Error(t, err)
}

func TestLoad_RequiresEventTokenUnlessExplicitlyDisabled(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_AUTH", "disabled")
	t.Setenv("EVENT_TOKEN", "")
	t.Setenv("EVENT_TOKEN_FILE", "")
	t.Setenv("EVENT_AUTH", "")

	_, err := Load()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "EVENT_TOKEN")
}

func TestLoad_EventTokenFromEnv(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_AUTH", "disabled")
	t.Setenv("EVENT_TOKEN", "s3cret-event-token-value-long")
	t.Setenv("EVENT_TOKEN_FILE", "")
	t.Setenv("EVENT_AUTH", "")
	t.Setenv("MTLS_LISTEN", "false")

	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "s3cret-event-token-value-long", cfg.EventToken)
	assert.True(t, cfg.EventAuthEnabled)
}

func TestLoad_EventTokenFromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "event_token")
	require.NoError(t, os.WriteFile(path, []byte("  file-event-token-that-is-long-enough\n"), fsperm.SecretFile))

	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_AUTH", "disabled")
	t.Setenv("EVENT_TOKEN", "")
	t.Setenv("EVENT_TOKEN_FILE", path)
	t.Setenv("EVENT_AUTH", "")
	t.Setenv("MTLS_LISTEN", "false")

	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "file-event-token-that-is-long-enough", cfg.EventToken)
	assert.True(t, cfg.EventAuthEnabled)
}

func TestLoad_EventAuthExplicitlyDisabled(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_AUTH", "disabled")
	t.Setenv("EVENT_TOKEN", "")
	t.Setenv("EVENT_TOKEN_FILE", "")
	t.Setenv("EVENT_AUTH", "disabled")
	t.Setenv("MTLS_LISTEN", "false")

	cfg, err := Load()
	require.NoError(t, err)
	assert.False(t, cfg.EventAuthEnabled)
	assert.Empty(t, cfg.EventToken)
}

func TestLoad_RejectsShortEventToken(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_AUTH", "disabled")
	t.Setenv("EVENT_TOKEN", "short")
	t.Setenv("EVENT_TOKEN_FILE", "")
	t.Setenv("EVENT_AUTH", "")

	_, err := Load()
	require.Error(t, err)
}

func TestLoad_EventAuthDisabledTakesPrecedenceOverTokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "event_token")
	require.NoError(t, os.WriteFile(path, []byte("file-event-token-that-is-long-enough"), fsperm.SecretFile))

	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_AUTH", "disabled")
	t.Setenv("EVENT_TOKEN", "")
	t.Setenv("EVENT_TOKEN_FILE", path)
	t.Setenv("EVENT_AUTH", "disabled")
	t.Setenv("MTLS_LISTEN", "false")

	cfg, err := Load()
	require.NoError(t, err)
	assert.False(t, cfg.EventAuthEnabled)
	assert.Empty(t, cfg.EventToken)
}

func TestReadSecretFile_RejectsEmptyAndRootPaths(t *testing.T) {
	for _, invalid := range []string{"", ".", "/"} {
		_, err := readSecretFile(invalid)
		require.Error(t, err, "path %q should be rejected", invalid)
	}
}

func TestLoad_RejectsDisabledAdminAuthInProduction(t *testing.T) {
	cases := []struct {
		name  string
		unset bool
		env   string
	}{
		{name: "APP_ENV unset", unset: true},
		{name: "APP_ENV empty", env: ""},
		{name: "APP_ENV whitespace", env: "   "},
		{name: "APP_ENV production", env: "production"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("APP_ENV", tc.env)
			if tc.unset {
				require.NoError(t, os.Unsetenv("APP_ENV"))
			}
			t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
			t.Setenv("ADMIN_AUTH", "disabled")
			t.Setenv("EVENT_TOKEN", "s3cret-event-token-value-long")
			t.Setenv("EVENT_AUTH", "")

			_, err := Load()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "ADMIN_AUTH")
			assert.Contains(t, err.Error(), "APP_ENV")
			assert.Contains(t, err.Error(), "development")
			assert.Contains(t, err.Error(), "test")
			assert.Contains(t, err.Error(), "staging")
		})
	}
}

func TestLoad_RejectsDisabledEventAuthInProduction(t *testing.T) {
	cases := []struct {
		name  string
		unset bool
		env   string
	}{
		{name: "APP_ENV unset", unset: true},
		{name: "APP_ENV empty", env: ""},
		{name: "APP_ENV whitespace", env: "   "},
		{name: "APP_ENV production", env: "production"},
	}

	for _, tc := range cases {
		t.Run("without policy file/"+tc.name, func(t *testing.T) {
			t.Setenv("APP_ENV", tc.env)
			if tc.unset {
				require.NoError(t, os.Unsetenv("APP_ENV"))
			}
			t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
			t.Setenv("ADMIN_TOKEN", "s3cret-admin-token-value-long")
			t.Setenv("ADMIN_AUTH", "")
			t.Setenv("EVENT_AUTH", "disabled")

			_, err := Load()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "EVENT_AUTH")
			assert.Contains(t, err.Error(), "APP_ENV")
			assert.Contains(t, err.Error(), "development")
			assert.Contains(t, err.Error(), "test")
			assert.Contains(t, err.Error(), "staging")
		})
	}

	t.Run("with policy file/APP_ENV production", func(t *testing.T) {
		tok := writeTempTokenFile(t, "tok", "service-token-that-is-long-enough-12345")
		policyJSON := `{
			"version": 1,
			"services": [{
				"name": "alt-backend",
				"token_file": "` + tok + `",
				"allowed_methods": ["/services.sovereign.v1.KnowledgeSovereignService/GetTrailFootprints"]
			}]
		}`
		policyFile := writeTempTokenFile(t, "policy.json", policyJSON)

		t.Setenv("APP_ENV", "production")
		t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
		t.Setenv("ADMIN_TOKEN", "s3cret-admin-token-value-long")
		t.Setenv("ADMIN_AUTH", "")
		t.Setenv("EVENT_AUTH_POLICY_FILE", policyFile)
		t.Setenv("EVENT_AUTH", "disabled")

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "EVENT_AUTH")
		assert.Contains(t, err.Error(), "APP_ENV")
		assert.Contains(t, err.Error(), "development")
		assert.Contains(t, err.Error(), "test")
		assert.Contains(t, err.Error(), "staging")
	})

	t.Run("with policy file/APP_ENV unset", func(t *testing.T) {
		tok := writeTempTokenFile(t, "tok", "service-token-that-is-long-enough-12345")
		policyJSON := `{
			"version": 1,
			"services": [{
				"name": "alt-backend",
				"token_file": "` + tok + `",
				"allowed_methods": ["/services.sovereign.v1.KnowledgeSovereignService/GetTrailFootprints"]
			}]
		}`
		policyFile := writeTempTokenFile(t, "policy.json", policyJSON)

		t.Setenv("APP_ENV", "placeholder")
		require.NoError(t, os.Unsetenv("APP_ENV"))
		t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
		t.Setenv("ADMIN_TOKEN", "s3cret-admin-token-value-long")
		t.Setenv("ADMIN_AUTH", "")
		t.Setenv("EVENT_AUTH_POLICY_FILE", policyFile)
		t.Setenv("EVENT_AUTH", "disabled")

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "EVENT_AUTH")
		assert.Contains(t, err.Error(), "APP_ENV")
		assert.Contains(t, err.Error(), "development")
		assert.Contains(t, err.Error(), "test")
		assert.Contains(t, err.Error(), "staging")
	})
}

func TestLoad_AcceptsProductionWhenBothAuthModesEnabled(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_TOKEN", "s3cret-admin-token-value-long")
	t.Setenv("ADMIN_AUTH", "")
	t.Setenv("EVENT_TOKEN", "s3cret-event-token-value-long")
	t.Setenv("EVENT_AUTH", "")
	t.Setenv("MTLS_LISTEN", "false")

	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "production", cfg.AppEnv)
	assert.True(t, cfg.AdminAuthEnabled)
	assert.True(t, cfg.EventAuthEnabled)
}

func TestLoad_AcceptsUnsetAppEnvWhenBothAuthModesEnabled(t *testing.T) {
	t.Setenv("APP_ENV", "placeholder")
	require.NoError(t, os.Unsetenv("APP_ENV"))
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_TOKEN", "s3cret-admin-token-value-long")
	t.Setenv("ADMIN_AUTH", "")
	t.Setenv("EVENT_TOKEN", "s3cret-event-token-value-long")
	t.Setenv("EVENT_AUTH", "")
	t.Setenv("MTLS_LISTEN", "false")

	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "development", cfg.AppEnv)
	assert.True(t, cfg.AdminAuthEnabled)
	assert.True(t, cfg.EventAuthEnabled)
}

func TestLoad_RejectsUnknownAppEnv(t *testing.T) {
	t.Setenv("APP_ENV", "prod")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_TOKEN", "s3cret-admin-token-value-long")
	t.Setenv("EVENT_TOKEN", "s3cret-event-token-value-long")

	_, err := Load()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "APP_ENV")
}

func TestLoad_LogsWarningWhenAuthDisabledOutsideProduction(t *testing.T) {
	for _, env := range []string{"development", "test", "staging"} {
		t.Run("APP_ENV="+env, func(t *testing.T) {
			var buf bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
			t.Cleanup(func() { slog.SetDefault(prev) })

			t.Setenv("APP_ENV", env)
			t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
			t.Setenv("ADMIN_AUTH", "disabled")
			t.Setenv("EVENT_AUTH", "disabled")
			t.Setenv("MTLS_LISTEN", "false")

			cfg, err := Load()
			require.NoError(t, err)
			assert.Equal(t, env, cfg.AppEnv)
			assert.False(t, cfg.AdminAuthEnabled)
			assert.False(t, cfg.EventAuthEnabled)

			logged := buf.String()
			assert.Contains(t, logged, "ADMIN_AUTH")
			assert.Contains(t, logged, "EVENT_AUTH")
		})
	}
}

func TestLoad_ReadingProjectorThroughputConfig(t *testing.T) {
	baseEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("APP_ENV", "test")
		t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
		t.Setenv("ADMIN_AUTH", "disabled")
		t.Setenv("EVENT_AUTH", "disabled")
		t.Setenv("MTLS_LISTEN", "false")
	}

	t.Run("defaults allow 20000 events per tick across all three projectors", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("KNOWLEDGE_SOVEREIGN_TRAIL_PROJECTOR_BATCH_SIZE", "")
		t.Setenv("KNOWLEDGE_SOVEREIGN_TRAIL_PROJECTOR_MAX_BATCHES_PER_TICK", "")
		t.Setenv("KNOWLEDGE_SOVEREIGN_HOME_PROJECTOR_BATCH_SIZE", "")
		t.Setenv("KNOWLEDGE_SOVEREIGN_HOME_PROJECTOR_MAX_BATCHES_PER_TICK", "")
		t.Setenv("KNOWLEDGE_SOVEREIGN_READING_PROJECTOR_BATCH_SIZE", "")
		t.Setenv("KNOWLEDGE_SOVEREIGN_READING_PROJECTOR_MAX_BATCHES_PER_TICK", "")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 500, cfg.TrailProjectorBatchSize)
		assert.Equal(t, 40, cfg.TrailProjectorMaxBatches)
		assert.Equal(t, 500, cfg.HomeProjectorBatchSize)
		assert.Equal(t, 40, cfg.HomeProjectorMaxBatches)
		assert.Equal(t, 500, cfg.ReadingProjectorBatchSize)
		assert.Equal(t, 40, cfg.ReadingProjectorMaxBatches)
	})

	t.Run("honors explicit env overrides", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("KNOWLEDGE_SOVEREIGN_READING_PROJECTOR_BATCH_SIZE", "250")
		t.Setenv("KNOWLEDGE_SOVEREIGN_READING_PROJECTOR_MAX_BATCHES_PER_TICK", "12")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 250, cfg.ReadingProjectorBatchSize)
		assert.Equal(t, 12, cfg.ReadingProjectorMaxBatches)
	})

	t.Run("falls back to defaults on invalid overrides", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("KNOWLEDGE_SOVEREIGN_READING_PROJECTOR_BATCH_SIZE", "-5")
		t.Setenv("KNOWLEDGE_SOVEREIGN_READING_PROJECTOR_MAX_BATCHES_PER_TICK", "not-a-number")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 500, cfg.ReadingProjectorBatchSize)
		assert.Equal(t, 40, cfg.ReadingProjectorMaxBatches)
	})
}

func TestLoad_Stage3cIgnoresRetiredEventTokenEnvVarsAndKeepsIntrospection(t *testing.T) {
	certPath, keyPath, caPath := writeValidMTLSFixtureFiles(t)
	policyJSON := `{
		"version": 1,
		"services": [
			{
				"name": "alt-backend",
				"allowed_methods": ["/services.sovereign.v1.KnowledgeSovereignService/GetTrailFootprints"],
				"allowed_events": ["HomeItemOpened"],
				"require_user_token": true,
				"allow_system_scope": false
			}
		]
	}`
	policyFile := writeTempTokenFile(t, "stage3c-policy.json", policyJSON)

	t.Run("leftover retired env values do not break production startup and introspection stays wired", func(t *testing.T) {
		t.Setenv("APP_ENV", "production")
		t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
		t.Setenv("ADMIN_AUTH", "")
		t.Setenv("ADMIN_TOKEN", "s3cret-admin-token-value-long")
		t.Setenv("ADMIN_TOKEN_FILE", "")
		t.Setenv("EVENT_AUTH_POLICY_FILE", policyFile)
		t.Setenv("SOVEREIGN_AUTH_POLICY_FILE", "")
		t.Setenv("BACKEND_TOKEN_VERIFY_KEY_FILE", "")
		t.Setenv("USER_JWT_INTROSPECTION_URL", "https://auth-hub:9443/internal/token/introspect")
		t.Setenv("MTLS_LISTEN", "true")
		t.Setenv("MTLS_PORT", "9443")
		t.Setenv("MTLS_CERT_FILE", certPath)
		t.Setenv("MTLS_KEY_FILE", keyPath)
		t.Setenv("MTLS_CA_FILE", caPath)
		t.Setenv("MTLS_ALLOWED_PEERS", "alt-backend,alt-data-hub,alt-harvester,rag-orchestrator,recap-worker")

		// Leftover values from pre-3c deployments must be ignored rather than breaking startup.
		t.Setenv("EVENT_AUTH", "disabled")
		t.Setenv("EVENT_TOKEN", "short")
		t.Setenv("EVENT_TOKEN_FILE", "/nonexistent/retired/sovereign_event_token")
		t.Setenv("SOVEREIGN_EVENT_TOKEN_FILE", "/nonexistent/retired/sovereign_event_token")
		t.Setenv("SOVEREIGN_BACKEND_TOKEN_FILE", "/nonexistent/retired/sovereign_backend_token")
		t.Setenv("SOVEREIGN_OPERATOR_TOKEN_FILE", "/nonexistent/retired/sovereign_operator_token")
		t.Setenv("SOVEREIGN_DATAHUB_TOKEN_FILE", "/nonexistent/retired/sovereign_datahub_token")
		t.Setenv("SOVEREIGN_HARVESTER_TOKEN_FILE", "/nonexistent/retired/sovereign_harvester_token")
		t.Setenv("SOVEREIGN_RAG_TOKEN_FILE", "/nonexistent/retired/sovereign_rag_token")
		t.Setenv("SOVEREIGN_RECAP_TOKEN_FILE", "/nonexistent/retired/sovereign_recap_token")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, UserTokenVerifierModeIntrospection, cfg.UserTokenVerifierMode)
		assert.NotNil(t, cfg.UserJWTVerifier)
		assert.NotNil(t, cfg.AuthPolicy)
		assert.NotNil(t, cfg.MTLSConfig)
	})

	t.Run("EVENT_AUTH=disabled cannot disable user-token verification in test env", func(t *testing.T) {
		t.Setenv("APP_ENV", "test")
		t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
		t.Setenv("ADMIN_AUTH", "disabled")
		t.Setenv("EVENT_AUTH", "disabled")
		t.Setenv("EVENT_AUTH_POLICY_FILE", policyFile)
		t.Setenv("SOVEREIGN_AUTH_POLICY_FILE", "")
		t.Setenv("BACKEND_TOKEN_VERIFY_KEY_FILE", "")
		t.Setenv("USER_JWT_INTROSPECTION_URL", "")
		t.Setenv("MTLS_LISTEN", "true")
		t.Setenv("MTLS_PORT", "9443")
		t.Setenv("MTLS_CERT_FILE", certPath)
		t.Setenv("MTLS_KEY_FILE", keyPath)
		t.Setenv("MTLS_CA_FILE", caPath)
		t.Setenv("MTLS_ALLOWED_PEERS", "alt-backend")

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "USER_JWT_INTROSPECTION_URL")
	})

	t.Run("config package no longer reads EVENT_TOKEN_FILE, EVENT_TOKEN, or EVENT_AUTH", func(t *testing.T) {
		root, err := os.OpenRoot(".")
		require.NoError(t, err)
		t.Cleanup(func() { _ = root.Close() })

		entries, err := os.ReadDir(".")
		require.NoError(t, err)
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || filepath.Ext(name) != ".go" || len(name) > 8 && name[len(name)-8:] == "_test.go" {
				continue
			}
			raw, err := root.ReadFile(name)
			require.NoError(t, err)
			src := string(raw)
			for _, retired := range []string{`"EVENT_TOKEN_FILE"`, `"EVENT_TOKEN"`, `"EVENT_AUTH"`} {
				assert.NotContains(t, src, retired, "%s must not read retired env %s", name, retired)
			}
		}
	})
}
