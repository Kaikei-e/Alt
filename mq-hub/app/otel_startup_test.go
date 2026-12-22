package main

import (
	"bytes"
	"encoding/json"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mq-hub/internal/fsperm"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	origStdout := os.Stdout
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stdout = w

	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&buf, r)
		close(done)
	}()

	defer func() {
		os.Stdout = origStdout
		_ = w.Close()
		<-done
		_ = r.Close()
	}()

	fn()
	_ = w.Close()
	<-done
	return buf.String()
}

func parseJSONLogEvents(raw string) []map[string]any {
	var events []map[string]any
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err == nil {
			events = append(events, entry)
		}
	}
	return events
}

func setStubMTLSEnv(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"cert.pem", "key.pem", "ca.pem"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("stub"), fsperm.SecretFile))
	}
	t.Setenv("MTLS_CERT_FILE", filepath.Join(dir, "cert.pem"))
	t.Setenv("MTLS_KEY_FILE", filepath.Join(dir, "key.pem"))
	t.Setenv("MTLS_CA_FILE", filepath.Join(dir, "ca.pem"))
	t.Setenv("MTLS_ALLOWED_PEERS", "alt-backend,alt-data-hub")
	t.Setenv("PKI_ENROLLMENT", "disabled")
}

func TestRun_OTelStartupLoggingAndFailFast(t *testing.T) {
	t.Run("logs explicit otel_disabled at startup when OTEL_ENABLED=false", func(t *testing.T) {
		t.Setenv("REDIS_AUTH", "disabled")
		t.Setenv("MQHUB_AUTH_TOKEN", "valid-test-token-123456")
		setStubMTLSEnv(t)
		// Invalid URL scheme makes NewRedisDriver fail in-memory without any network or DNS call.
		t.Setenv("REDIS_URL", "invalid-scheme://no-network")
		t.Setenv("OTEL_ENABLED", "false")
		t.Setenv("RASK_INGEST_TOKEN", "")
		t.Setenv("RASK_INGEST_TOKEN_FILE", filepath.Join(t.TempDir(), "nonexistent"))

		var runErr error
		out := captureStdout(t, func() {
			runErr = run()
		})
		require.Error(t, runErr)

		events := parseJSONLogEvents(out)
		found := false
		for _, ev := range events {
			if ev["msg"] == "otel_disabled" {
				found = true
				break
			}
		}
		assert.True(t, found, "expected explicit otel_disabled startup log in stdout JSON, got:\n%s", out)
	})

	t.Run("logs explicit otel_enabled with endpoint and never leaks bearer token", func(t *testing.T) {
		secretToken := "SuperSecretRaskTokenFixture987654321"
		tokenPath := filepath.Join(t.TempDir(), "rask_ingest_token")
		require.NoError(t, os.WriteFile(tokenPath, []byte(secretToken+"\n"), fsperm.SecretFile))

		t.Setenv("REDIS_AUTH", "disabled")
		t.Setenv("MQHUB_AUTH_TOKEN", "valid-test-token-123456")
		setStubMTLSEnv(t)
		t.Setenv("REDIS_URL", "invalid-scheme://no-network")
		t.Setenv("OTEL_ENABLED", "true")
		t.Setenv("OTEL_SERVICE_NAME", "mq-hub")
		t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://rask-log-aggregator:4318")
		t.Setenv("RASK_INGEST_TOKEN", "")
		t.Setenv("RASK_INGEST_TOKEN_FILE", tokenPath)

		var runErr error
		out := captureStdout(t, func() {
			runErr = run()
		})
		require.Error(t, runErr)
		assert.NotContains(t, out, secretToken, "OTel startup logs must never leak the ingest bearer token")

		events := parseJSONLogEvents(out)
		var enabledEvent map[string]any
		for _, ev := range events {
			if ev["msg"] == "otel_enabled" {
				enabledEvent = ev
				break
			}
		}
		require.NotNil(t, enabledEvent, "expected explicit otel_enabled startup log in stdout JSON, got:\n%s", out)
		assert.Equal(t, "http://rask-log-aggregator:4318", enabledEvent["endpoint"])
		assert.Equal(t, "mq-hub", enabledEvent["service"])
	})

	t.Run("fails fast before Redis when OTEL_ENABLED=true and token file is missing", func(t *testing.T) {
		t.Setenv("REDIS_AUTH", "disabled")
		t.Setenv("MQHUB_AUTH_TOKEN", "valid-test-token-123456")
		setStubMTLSEnv(t)
		t.Setenv("REDIS_URL", "invalid-scheme://no-network")
		t.Setenv("OTEL_ENABLED", "true")
		t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://rask-log-aggregator:4318")
		t.Setenv("RASK_INGEST_TOKEN", "")
		t.Setenv("RASK_INGEST_TOKEN_FILE", filepath.Join(t.TempDir(), "missing_token"))

		err := run()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "RASK_INGEST_TOKEN", "expected OTel token fail-fast error before Redis dial, got: %v", err)
	})
}

func TestOTelProvider_PackageAndMainWiringExist(t *testing.T) {
	providerPath := filepath.Join("utils", "otel", "provider.go")
	_, err := os.Stat(providerPath)
	require.NoError(t, err, "mq-hub must provide utils/otel/provider.go following the Go OTLP exporter pattern")

	fset := token.NewFileSet()
	node, err := parser.ParseFile(fset, "main.go", nil, parser.ImportsOnly)
	require.NoError(t, err)

	importedOTel := false
	for _, imp := range node.Imports {
		if strings.Trim(imp.Path.Value, `"`) == "mq-hub/utils/otel" {
			importedOTel = true
			break
		}
	}
	assert.True(t, importedOTel, "mq-hub/app/main.go must import and wire mq-hub/utils/otel at startup")
}
