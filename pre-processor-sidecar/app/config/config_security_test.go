package config

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfig_AuthTokenManagerURL_FailFast(t *testing.T) {
	baseEnabledEnv := map[string]string{
		"INOREADER_SYNC":                    "enabled",
		"PRE_PROCESSOR_SIDECAR_DB_PASSWORD": "test_password",
		"INOREADER_CLIENT_ID":               "test_client_id",
		"INOREADER_CLIENT_SECRET":           "test_client_secret",
		"INTERNAL_AUTH_TOKEN":               "test_internal_auth_token",
	}

	tests := map[string]struct {
		envVars     map[string]string
		unsetURL    bool
		expectError bool
	}{
		"enabled_missing_url_fails_fast": {
			envVars:     baseEnabledEnv,
			unsetURL:    true,
			expectError: true,
		},
		"enabled_empty_url_fails_fast": {
			envVars: map[string]string{
				"INOREADER_SYNC":                    "enabled",
				"PRE_PROCESSOR_SIDECAR_DB_PASSWORD": "test_password",
				"INOREADER_CLIENT_ID":               "test_client_id",
				"INOREADER_CLIENT_SECRET":           "test_client_secret",
				"INTERNAL_AUTH_TOKEN":               "test_internal_auth_token",
				"AUTH_TOKEN_MANAGER_URL":            "",
			},
			expectError: true,
		},
		"disabled_missing_url_allowed": {
			envVars: map[string]string{
				"INOREADER_SYNC":                    "disabled",
				"PRE_PROCESSOR_SIDECAR_DB_PASSWORD": "test_password",
				"INTERNAL_AUTH_TOKEN":               "test_internal_auth_token",
			},
			unsetURL:    true,
			expectError: false,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv("AUTH_TOKEN_MANAGER_URL", "placeholder")
			if tc.unsetURL {
				require.NoError(t, os.Unsetenv("AUTH_TOKEN_MANAGER_URL"))
			}
			for key, value := range tc.envVars {
				t.Setenv(key, value)
			}

			cfg, err := LoadConfig()
			if tc.expectError {
				require.Error(t, err, "LoadConfig must fail fast when AUTH_TOKEN_MANAGER_URL is not configured in enabled mode")
				assert.Nil(t, cfg)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, cfg)
		})
	}
}
