package main

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"

	"alt-butterfly-facade/config"
)

func TestLogBFFFeatureWiring_AcolyteProxy_ReportsMTLSTransport(t *testing.T) {
	oldLogger := slog.Default()
	t.Cleanup(func() { slog.SetDefault(oldLogger) })

	buf := &bytes.Buffer{}
	slog.SetDefault(slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo})))

	t.Setenv("MTLS_ENFORCE", "false")
	t.Setenv("TTS_PROXY", "disabled")
	t.Setenv("ACOLYTE_CONNECT_URL", "http://acolyte-orchestrator:8090")
	t.Setenv("ACOLYTE_CONNECT_MTLS_URL", "https://acolyte-orchestrator:9443")

	cfg := config.NewConfig()
	logBFFFeatureWiring(context.Background(), cfg)

	logOutput := buf.String()
	assert.Contains(t, logOutput, `"msg":"bff.acolyte_proxy.wiring"`)
	assert.Contains(t, logOutput, `"enabled":true`)
	assert.Contains(t, logOutput, `"url":"https://acolyte-orchestrator:9443"`)
	assert.Contains(t, logOutput, `"transport":"mtls"`)
}

func TestBuildServerConfig_AcolyteURL_UsesMTLSWhenBackendMTLSDisabled(t *testing.T) {
	t.Setenv("MTLS_ENFORCE", "false")
	t.Setenv("TTS_PROXY", "disabled")
	t.Setenv("ACOLYTE_CONNECT_URL", "http://acolyte-orchestrator:8090")
	t.Setenv("ACOLYTE_CONNECT_MTLS_URL", "https://acolyte-orchestrator:9443")

	cfg := config.NewConfig()
	serverCfg := buildServerConfig(
		cfg,
		cfg.BackendConnectURL,
		cfg.BackendInternalConnectURL,
		cfg.AcolyteConnectURL,
		nil,
		nil,
		testPublicKey,
		"",
	)

	assert.Equal(t, "https://acolyte-orchestrator:9443", serverCfg.AcolyteConnectURL)
}
