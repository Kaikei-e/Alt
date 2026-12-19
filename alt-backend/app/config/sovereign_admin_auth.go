package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	sovereignAdminAuthEnv      = "SOVEREIGN_ADMIN_AUTH"
	sovereignAdminAuthDisabled = "disabled"
	sovereignAdminTokenFileEnv = "SOVEREIGN_ADMIN_TOKEN_FILE"
	sovereignAdminTokenEnv     = "SOVEREIGN_ADMIN_TOKEN"
)

// ValidateSovereignAdminAuthConfig validates and resolves the Bearer token
// cmd/backend uses for knowledge-sovereign's :9501 admin HTTP surface.
//
// Missing or empty credentials fail startup. Only an explicit
// SOVEREIGN_ADMIN_AUTH=disabled skips token loading, and only outside
// production, mirroring knowledge-sovereign's ADMIN_AUTH contract.
func ValidateSovereignAdminAuthConfig(cfg *SovereignConfig, appEnv string, readFile FileReader) error {
	adminAuth := strings.TrimSpace(cfg.AdminAuth)
	if adminAuth == "" {
		adminAuth = strings.TrimSpace(os.Getenv(sovereignAdminAuthEnv))
	}
	if strings.EqualFold(adminAuth, sovereignAdminAuthDisabled) {
		if appEnv == "production" {
			return fmt.Errorf("%s=%s is not permitted in production: knowledge-sovereign admin authentication is mandatory",
				sovereignAdminAuthEnv, sovereignAdminAuthDisabled)
		}
		cfg.AdminAuth = sovereignAdminAuthDisabled
		cfg.AdminToken = ""
		return nil
	}

	tokenFile := strings.TrimSpace(cfg.AdminTokenFile)
	if tokenFile == "" {
		tokenFile = strings.TrimSpace(os.Getenv(sovereignAdminTokenFileEnv))
	}
	if tokenFile != "" {
		content, err := readFile(filepath.Clean(tokenFile))
		if err != nil {
			return fmt.Errorf("read %s %s: %w", sovereignAdminTokenFileEnv, tokenFile, err)
		}
		token := strings.TrimSpace(string(content))
		if token == "" {
			return fmt.Errorf("%s=%s resolved to an empty token: mount a non-empty secret or set %s=%s outside production",
				sovereignAdminTokenFileEnv, tokenFile, sovereignAdminAuthEnv, sovereignAdminAuthDisabled)
		}
		cfg.AdminTokenFile = tokenFile
		cfg.AdminToken = token
		return nil
	}

	token := strings.TrimSpace(cfg.AdminToken)
	if token == "" {
		token = strings.TrimSpace(os.Getenv(sovereignAdminTokenEnv))
	}
	if token != "" {
		cfg.AdminToken = token
		return nil
	}

	return fmt.Errorf("%s or %s is required; mount a non-empty secret or set %s=%s outside production",
		sovereignAdminTokenFileEnv, sovereignAdminTokenEnv, sovereignAdminAuthEnv, sovereignAdminAuthDisabled)
}
