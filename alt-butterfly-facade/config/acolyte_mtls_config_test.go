package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewConfig_AcolyteConnectURL_UsesMTLSURLWhenBackendMTLSDisabled(t *testing.T) {
	t.Setenv("MTLS_ENFORCE", "false")
	t.Setenv("ACOLYTE_CONNECT_URL", "http://acolyte-orchestrator:8090")
	t.Setenv("ACOLYTE_CONNECT_MTLS_URL", "https://acolyte-orchestrator:9443")

	cfg := NewConfig()

	assert.Equal(t, "https://acolyte-orchestrator:9443", cfg.AcolyteConnectURL)
}

func TestConfig_Validate_AcolyteMTLS_FailFast(t *testing.T) {
	tests := []struct {
		name           string
		acolyteURL     string
		acolyteMTLSURL string
		certFile       string
		keyFile        string
		caFile         string
		wantErr        bool
	}{
		{
			name:           "missing ACOLYTE_CONNECT_MTLS_URL fails fast even when plaintext URL is set",
			acolyteURL:     "http://acolyte-orchestrator:8090",
			acolyteMTLSURL: "",
			certFile:       "/certs/svc-cert.pem",
			keyFile:        "/certs/svc-key.pem",
			caFile:         "/trust/ca-bundle.pem",
			wantErr:        true,
		},
		{
			name:           "plaintext http ACOLYTE_CONNECT_MTLS_URL fails fast",
			acolyteMTLSURL: "http://acolyte-orchestrator:8090",
			certFile:       "/certs/svc-cert.pem",
			keyFile:        "/certs/svc-key.pem",
			caFile:         "/trust/ca-bundle.pem",
			wantErr:        true,
		},
		{
			name:           "missing MTLS_CERT_FILE fails fast",
			acolyteMTLSURL: "https://acolyte-orchestrator:9443",
			certFile:       "",
			keyFile:        "/certs/svc-key.pem",
			caFile:         "/trust/ca-bundle.pem",
			wantErr:        true,
		},
		{
			name:           "missing MTLS_KEY_FILE fails fast",
			acolyteMTLSURL: "https://acolyte-orchestrator:9443",
			certFile:       "/certs/svc-cert.pem",
			keyFile:        "",
			caFile:         "/trust/ca-bundle.pem",
			wantErr:        true,
		},
		{
			name:           "missing MTLS_CA_FILE fails fast",
			acolyteMTLSURL: "https://acolyte-orchestrator:9443",
			certFile:       "/certs/svc-cert.pem",
			keyFile:        "/certs/svc-key.pem",
			caFile:         "",
			wantErr:        true,
		},
		{
			name:           "valid https ACOLYTE_CONNECT_MTLS_URL and cert paths succeeds",
			acolyteMTLSURL: "https://acolyte-orchestrator:9443",
			certFile:       "/certs/svc-cert.pem",
			keyFile:        "/certs/svc-key.pem",
			caFile:         "/trust/ca-bundle.pem",
			wantErr:        false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MTLS_ENFORCE", "false")
			t.Setenv("TTS_PROXY", "disabled")
			t.Setenv("TTS_CONNECT_URL", "")
			t.Setenv("ACOLYTE_CONNECT_URL", tt.acolyteURL)
			t.Setenv("ACOLYTE_CONNECT_MTLS_URL", tt.acolyteMTLSURL)
			t.Setenv("MTLS_CERT_FILE", tt.certFile)
			t.Setenv("MTLS_KEY_FILE", tt.keyFile)
			t.Setenv("MTLS_CA_FILE", tt.caFile)

			cfg := NewConfig()
			err := cfg.Validate()
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
