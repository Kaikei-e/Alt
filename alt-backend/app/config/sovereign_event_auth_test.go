package config

import (
	"path/filepath"
	"testing"
)

var sovereignAuthEnvKeys = []string{
	"APP_ENV",
	"IMAGE_PROXY_ENABLED",
	"SOVEREIGN_URL",
	"SOVEREIGN_EVENT_TOKEN",
	"SOVEREIGN_EVENT_TOKEN_FILE",
	"SOVEREIGN_BACKEND_TOKEN_FILE",
	"SOVEREIGN_HARVESTER_TOKEN_FILE",
	"SOVEREIGN_DATAHUB_TOKEN_FILE",
	"SOVEREIGN_OPERATOR_TOKEN",
	"SOVEREIGN_OPERATOR_TOKEN_FILE",
	"SOVEREIGN_EVENT_AUTH",
	"OTEL_SERVICE_NAME",
	"SERVICE_NAME",
}

func applySovereignAuthEnv(t *testing.T, envVars map[string]string) {
	t.Helper()
	for _, key := range sovereignAuthEnvKeys {
		t.Setenv(key, "")
	}
	t.Setenv("IMAGE_PROXY_ENABLED", "false")
	for key, value := range envVars {
		t.Setenv(key, value)
	}
}

func TestNewConfig_SovereignRequiresNoBearerTokenFiles(t *testing.T) {
	missingTokenFile := filepath.Join(t.TempDir(), "never-mounted-token")

	tests := []struct {
		name    string
		envVars map[string]string
		wantURL string
	}{
		{
			name: "SOVEREIGN_URL loads without token files in development",
			envVars: map[string]string{
				"APP_ENV":       "development",
				"SOVEREIGN_URL": "https://knowledge-sovereign:9443",
			},
			wantURL: "https://knowledge-sovereign:9443",
		},
		{
			name: "SOVEREIGN_URL loads without token files in production",
			envVars: map[string]string{
				"APP_ENV":       "production",
				"AUTH_HUB_URL":  "https://auth-hub:9443",
				"SOVEREIGN_URL": "https://knowledge-sovereign:9443",
			},
			wantURL: "https://knowledge-sovereign:9443",
		},
		{
			name: "retired caller sovereign token and auth env vars are ignored in production",
			envVars: map[string]string{
				"APP_ENV":                        "production",
				"AUTH_HUB_URL":                   "https://auth-hub:9443",
				"SOVEREIGN_URL":                  "https://knowledge-sovereign:9443",
				"SOVEREIGN_EVENT_TOKEN":          "too-short",
				"SOVEREIGN_EVENT_TOKEN_FILE":     missingTokenFile,
				"SOVEREIGN_BACKEND_TOKEN_FILE":   missingTokenFile,
				"SOVEREIGN_HARVESTER_TOKEN_FILE": missingTokenFile,
				"SOVEREIGN_DATAHUB_TOKEN_FILE":   missingTokenFile,
				"SOVEREIGN_OPERATOR_TOKEN":       "too-short",
				"SOVEREIGN_OPERATOR_TOKEN_FILE":  missingTokenFile,
				"SOVEREIGN_EVENT_AUTH":           "disabled",
			},
			wantURL: "https://knowledge-sovereign:9443",
		},
		{
			name: "empty SOVEREIGN_URL loads without error",
			envVars: map[string]string{
				"SOVEREIGN_URL": "",
			},
			wantURL: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			applySovereignAuthEnv(t, tt.envVars)

			cfg, err := NewConfig()
			if err != nil {
				t.Fatalf("NewConfig() unexpected error: %v", err)
			}
			if cfg.Sovereign.URL != tt.wantURL {
				t.Errorf("Sovereign.URL = %q, want %q", cfg.Sovereign.URL, tt.wantURL)
			}
		})
	}
}
