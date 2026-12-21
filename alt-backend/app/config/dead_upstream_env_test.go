package config

import (
	"os"
	"strings"
	"testing"
)

func unsetTestEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
}

func TestValidateBackendAndDataHubConfig_AuthHubBoundary(t *testing.T) {
	_, verifyPEM := marshalTestEd25519SPKIPEM(t)
	verifyKeyFile := writeBackendVerifyKeyFile(t, verifyPEM)

	t.Run("backend validates cleanly without AUTH_HUB_URL", func(t *testing.T) {
		unsetTestEnv(t, "AUTH_HUB_URL")
		t.Setenv("BACKEND_TOKEN_VERIFY_KEY_FILE", verifyKeyFile)
		cfg := baseConfig()
		cfg.AuthHub.URL = ""

		if err := ValidateBackendConfig(cfg); err != nil {
			t.Fatalf("ValidateBackendConfig() unexpected error: %v", err)
		}
	})

	t.Run("backend tolerates leftover AUTH_HUB_URL from shared .env", func(t *testing.T) {
		t.Setenv("BACKEND_TOKEN_VERIFY_KEY_FILE", verifyKeyFile)
		t.Setenv("AUTH_HUB_URL", "https://auth-hub:9443")

		if err := ValidateBackendConfig(baseConfig()); err != nil {
			t.Fatalf("ValidateBackendConfig() must not fail on shared .env AUTH_HUB_URL: %v", err)
		}
	})

	t.Run("datahub keeps AUTH_HUB_URL as a live dependency", func(t *testing.T) {
		cfg := baseConfig()
		cfg.AppEnv = "production"
		cfg.AuthHub.URL = "https://auth-hub:9443"
		t.Setenv("AUTH_HUB_URL", "https://auth-hub:9443")

		if err := ValidateDataHubConfig(cfg); err != nil {
			t.Fatalf("ValidateDataHubConfig() unexpected error: %v", err)
		}

		missing := baseConfig()
		missing.AppEnv = "production"
		missing.AuthHub.URL = ""
		err := ValidateDataHubConfig(missing)
		if err == nil || !strings.Contains(err.Error(), "AUTH_HUB_URL") {
			t.Fatalf("ValidateDataHubConfig() with empty AUTH_HUB_URL = %v, want error mentioning AUTH_HUB_URL", err)
		}
	})
}

func TestValidateHarvesterConfig_IgnoresDeadMQHubConfig(t *testing.T) {
	deadVars := []string{
		"MQHUB_CONNECT_URL",
		"MQHUB_ENABLED",
		"MQHUB_AUTH_TOKEN",
		"MQHUB_AUTH_TOKEN_FILE",
	}

	t.Run("ignores unused MQHub fields when MQHUB env is absent", func(t *testing.T) {
		unsetTestEnv(t, deadVars...)
		cfg := baseConfig()
		cfg.MQHub = MQHubConfig{Enabled: true, AuthToken: ""}

		if err := ValidateHarvesterConfig(cfg); err != nil {
			t.Fatalf("ValidateHarvesterConfig() unexpected error when MQHub is unused: %v", err)
		}
	})

	t.Run("tolerates shared .env MQHUB_* without mounting mqhub_auth_token", func(t *testing.T) {
		unsetTestEnv(t, deadVars...)
		t.Setenv("MQHUB_ENABLED", "true")
		t.Setenv("MQHUB_CONNECT_URL", "http://mq-hub:9500")
		cfg := baseConfig()
		cfg.MQHub = MQHubConfig{Enabled: true, ConnectURL: "http://mq-hub:9500", AuthToken: ""}

		if err := ValidateHarvesterConfig(cfg); err != nil {
			t.Fatalf("ValidateHarvesterConfig() must not require MQHUB auth token on harvester: %v", err)
		}
	})
}
