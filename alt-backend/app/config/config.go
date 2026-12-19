package config

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
)

// NewConfig creates a new configuration by loading from environment variables
// with fallback to default values
func NewConfig() (*Config, error) {
	config := &Config{}

	if err := loadFromEnvironment(config); err != nil {
		return nil, err
	}

	if err := validateConfig(config); err != nil {
		return nil, err
	}

	if err := loadSecrets(config, os.ReadFile); err != nil {
		return nil, err
	}

	// Set defaults for JWT issuer and audience if not provided
	if config.Auth.BackendTokenIssuer == "" {
		config.Auth.BackendTokenIssuer = "auth-hub"
	}
	if config.Auth.BackendTokenAudience == "" {
		config.Auth.BackendTokenAudience = "alt-backend"
	}

	if err := validateAppEnv(config.AppEnv); err != nil {
		return nil, fmt.Errorf("app env validation failed: %w", err)
	}
	slog.Info("app_env_resolved", "app_env", config.AppEnv)

	// Validate the image proxy after secrets are loaded. This guard is
	// deliberately environment-independent: keying it on APP_ENV made it dead
	// code, because APP_ENV is set in no compose file.
	if err := validateImageProxyConfig(&config.ImageProxy); err != nil {
		return nil, fmt.Errorf("image proxy config validation failed: %w", err)
	}

	if config.AppEnv == "production" && config.AuthHub.URL != "" && !strings.HasPrefix(config.AuthHub.URL, "https://") {
		return nil, fmt.Errorf("auth-hub config: AUTH_HUB_URL must use https:// in production, got %q", config.AuthHub.URL)
	}

	// Only resolve when coordination is actually configured: cmd/datahub and
	// cmd/notifier share this loader but have no HOST_RATE_LIMITER_REDIS_URL
	// capability, and a binary already running the explicit local mode has
	// nothing to authenticate against. Gating here keeps redis_auth_disabled
	// from firing for a capability the binary never asked for.
	redisPassword, err := resolveCoordinationRedisPassword(config.RateLimit.CoordinationRedisURL)
	if err != nil {
		return nil, fmt.Errorf("resolve redis password: %w", err)
	}
	config.RateLimit.CoordinationRedisPassword = redisPassword

	return config, nil
}

// appEnvValues enumerates the environments alt-backend recognises. Anything
// else is a typo, and a typo must not silently buy the development behaviour
// of the environment-keyed guards.
var appEnvValues = []string{"development", "staging", "production"}

func validateAppEnv(appEnv string) error {
	for _, valid := range appEnvValues {
		if appEnv == valid {
			return nil
		}
	}
	return fmt.Errorf("APP_ENV must be one of: %s, got %s",
		strings.Join(appEnvValues, ", "), appEnv)
}

// validateImageProxyConfig enforces CLAUDE.md rule 9 for the OGP image proxy:
// a missing secret is missing required config, so startup exits non-zero
// instead of limping along with the proxy silently unwired.
//
// IMAGE_PROXY_ENABLED defaults to true and compose/core.yaml mounts
// IMAGE_PROXY_SECRET_FILE=/run/secrets/image_proxy_secret, so an empty or
// whitespace-only secret file used to land in di/image_module.go's
// "enabled && !hasSecret" branch, which logged slog.Error and continued —
// leaving every warmer/backfill job no-oping forever. The old panic there was
// keyed on APP_ENV=production, which is set in no compose file and therefore
// never fired.
//
// The explicit opt-out is IMAGE_PROXY_ENABLED=false, which di/image_module.go
// reports as a loud image_proxy_disabled startup log.
func validateImageProxyConfig(config *ImageProxyConfig) error {
	if !config.Enabled {
		return nil
	}

	if strings.TrimSpace(config.Secret) == "" {
		return fmt.Errorf("IMAGE_PROXY_ENABLED=true requires a non-empty secret: " +
			"set IMAGE_PROXY_SECRET, point IMAGE_PROXY_SECRET_FILE at a non-empty file, " +
			"or set IMAGE_PROXY_ENABLED=false to disable the image proxy explicitly")
	}

	return nil
}
