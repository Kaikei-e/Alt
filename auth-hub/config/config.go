package config

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds the application configuration
type Config struct {
	KratosURL              string             // Kratos internal URL (Frontend API - port 4433)
	KratosAdminURL         string             // Kratos Admin API URL (port 4434)
	Port                   string             // Service port
	CacheTTL               time.Duration      // Session cache TTL
	CSRFSecret             string             // CSRF secret for token generation
	BackendTokenSigningKey ed25519.PrivateKey // Ed25519 private key for signing backend JWT tokens
	BackendTokenIssuer     string             // JWT issuer claim
	BackendTokenAudience   string             // JWT audience claim
	BackendTokenTTL        time.Duration      // JWT token TTL
	InternalAuthSecret     string             // Shared bearer the /internal group compares X-Internal-Auth against
	ValidateRateLimit      float64            // Validate endpoint: requests per second (default: 100/60 ≈ 1.67)
	SessionRateLimit       float64            // Session endpoint: requests per second (default: 30/60 = 0.5)
	CSRFRateLimit          float64            // CSRF endpoint: requests per second (default: 100)
	IntrospectRateLimit    float64            // Introspect endpoint: requests per second (default: 1200/60 = 20.0)
	IntrospectBurst        int                // Introspect endpoint: burst capacity (default: 100)
	TrustedProxyCIDRs      []netip.Prefix     // Explicit proxy CIDRs allowed to supply X-Forwarded-For
	TrustedProxiesDisabled bool               // True when TRUSTED_PROXY_CIDRS is explicitly set to "none"
}

const (
	MaxCacheTTL            = 60 * time.Second
	DefaultCacheTTL        = 60 * time.Second
	MaxBackendTokenTTL     = 5 * time.Minute
	DefaultBackendTokenTTL = 5 * time.Minute
)

// Load reads configuration from environment variables with sensible defaults
func Load() (*Config, error) {
	kratosURL, err := getEnv("KRATOS_URL", "http://kratos:4433")
	if err != nil {
		return nil, err
	}
	kratosAdminURL, err := getEnv("KRATOS_ADMIN_URL", "http://kratos-admin:4434")
	if err != nil {
		return nil, err
	}
	port, err := getEnv("PORT", "8888")
	if err != nil {
		return nil, err
	}
	csrfSecret, err := getEnv("CSRF_SECRET", "")
	if err != nil {
		return nil, err
	}
	backendTokenIssuer, err := getEnv("BACKEND_TOKEN_ISSUER", "auth-hub")
	if err != nil {
		return nil, err
	}
	backendTokenAudience, err := getEnv("BACKEND_TOKEN_AUDIENCE", "alt-backend")
	if err != nil {
		return nil, err
	}
	internalAuthSecret, err := getEnv("INTERNAL_AUTH_SECRET", "")
	if err != nil {
		return nil, err
	}

	config := &Config{
		KratosURL:            kratosURL,
		KratosAdminURL:       kratosAdminURL,
		Port:                 port,
		CacheTTL:             DefaultCacheTTL,
		CSRFSecret:           csrfSecret,
		BackendTokenIssuer:   backendTokenIssuer,
		BackendTokenAudience: backendTokenAudience,
		BackendTokenTTL:      DefaultBackendTokenTTL,
		InternalAuthSecret:   internalAuthSecret,
		ValidateRateLimit:    100.0 / 60.0,  // Default: ~1.67 req/s (100 req/min)
		SessionRateLimit:     30.0 / 60.0,   // Default: 0.5 req/s (30 req/min)
		CSRFRateLimit:        100.0,         // Default: 100 req/s
		IntrospectRateLimit:  1200.0 / 60.0, // Default: 20 req/s (1200 req/min)
		IntrospectBurst:      100,           // Default: burst 100
	}

	// Parse CACHE_TTL if provided (capped to MaxCacheTTL)
	if cacheTTLStr := os.Getenv("CACHE_TTL"); cacheTTLStr != "" {
		duration, err := time.ParseDuration(cacheTTLStr)
		if err != nil {
			return nil, fmt.Errorf("invalid CACHE_TTL format: %w", err)
		}
		if duration > MaxCacheTTL {
			slog.Warn("clamping cache_ttl to max_cache_ttl to limit stale session window",
				"configured_cache_ttl", duration.String(),
				"max_cache_ttl", MaxCacheTTL.String(),
				"effective_cache_ttl", MaxCacheTTL.String(),
			)
			duration = MaxCacheTTL
		}
		config.CacheTTL = duration
	}

	// Parse VALIDATE_RATE_LIMIT if provided (requests per second)
	if v := os.Getenv("VALIDATE_RATE_LIMIT"); v != "" {
		r, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid VALIDATE_RATE_LIMIT: %w", err)
		}
		config.ValidateRateLimit = r
	}

	// Parse SESSION_RATE_LIMIT if provided (requests per second)
	if v := os.Getenv("SESSION_RATE_LIMIT"); v != "" {
		r, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid SESSION_RATE_LIMIT: %w", err)
		}
		config.SessionRateLimit = r
	}

	// Parse CSRF_RATE_LIMIT if provided (requests per second)
	if v := os.Getenv("CSRF_RATE_LIMIT"); v != "" {
		r, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid CSRF_RATE_LIMIT: %w", err)
		}
		config.CSRFRateLimit = r
	}

	// Parse INTROSPECT_RATE_LIMIT if provided (requests per second)
	if v := os.Getenv("INTROSPECT_RATE_LIMIT"); v != "" {
		r, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(r) || math.IsInf(r, 0) || r <= 0 {
			return nil, fmt.Errorf("invalid INTROSPECT_RATE_LIMIT: must be a finite positive number")
		}
		config.IntrospectRateLimit = r
	}

	// Parse INTROSPECT_BURST if provided
	if v := os.Getenv("INTROSPECT_BURST"); v != "" {
		b, err := strconv.Atoi(v)
		if err != nil || b <= 0 {
			return nil, fmt.Errorf("invalid INTROSPECT_BURST: must be positive")
		}
		config.IntrospectBurst = b
	}

	// Parse BACKEND_TOKEN_TTL (or JWT_ISSUER_TTL fallback) if provided (capped to MaxBackendTokenTTL)
	ttlStr := os.Getenv("BACKEND_TOKEN_TTL")
	if ttlStr == "" {
		ttlStr = os.Getenv("JWT_ISSUER_TTL")
	}
	if ttlStr != "" {
		duration, err := time.ParseDuration(ttlStr)
		if err != nil {
			return nil, fmt.Errorf("invalid BACKEND_TOKEN_TTL format: %w", err)
		}
		if duration > MaxBackendTokenTTL {
			slog.Warn("clamping backend_token_ttl to max_backend_token_ttl",
				"configured_backend_token_ttl", duration.String(),
				"max_backend_token_ttl", MaxBackendTokenTTL.String(),
				"effective_backend_token_ttl", MaxBackendTokenTTL.String(),
			)
			duration = MaxBackendTokenTTL
		}
		config.BackendTokenTTL = duration
	}

	// Ensure CacheTTL never exceeds BackendTokenTTL (jwtIssuerTTL)
	if config.BackendTokenTTL > 0 && config.BackendTokenTTL < config.CacheTTL {
		slog.Warn("clamping cache_ttl to jwt_issuer_ttl to prevent expired token serving",
			"cache_ttl", config.CacheTTL,
			"jwt_issuer_ttl", config.BackendTokenTTL,
		)
		config.CacheTTL = config.BackendTokenTTL
	}

	if keyFile := strings.TrimSpace(os.Getenv("BACKEND_TOKEN_SIGNING_KEY_FILE")); keyFile != "" {
		privKey, err := loadEd25519SigningKey(keyFile)
		if err != nil {
			return nil, err
		}
		config.BackendTokenSigningKey = privKey
	}

	if rawCIDRs := strings.TrimSpace(os.Getenv("TRUSTED_PROXY_CIDRS")); rawCIDRs != "" {
		cidrs, disabled, err := parseTrustedProxyCIDRs(rawCIDRs)
		if err != nil {
			return nil, err
		}
		config.TrustedProxyCIDRs = cidrs
		config.TrustedProxiesDisabled = disabled
	}

	// Validate configuration
	if err := config.Validate(); err != nil {
		return nil, err
	}

	return config, nil
}

func readConfigFile(path string) ([]byte, error) {
	if path == "" {
		return nil, fmt.Errorf("empty file path")
	}
	for _, seg := range strings.Split(filepath.ToSlash(path), "/") {
		if seg == ".." {
			return nil, fmt.Errorf("file path %q must not contain '..'", path)
		}
	}
	clean := filepath.Clean(path)
	dir := filepath.Dir(clean)
	base := filepath.Base(clean)
	if base == "." || base == ".." || strings.ContainsRune(base, filepath.Separator) {
		return nil, fmt.Errorf("invalid file path %q", path)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.ReadFile(base)
}

func loadEd25519SigningKey(path string) (ed25519.PrivateKey, error) {
	raw, err := readConfigFile(path)
	if err != nil {
		return nil, fmt.Errorf("read BACKEND_TOKEN_SIGNING_KEY_FILE: %w", err)
	}
	trimmed := bytes.TrimSpace(raw)
	block, rest := pem.Decode(trimmed)
	if block == nil || len(bytes.TrimSpace(rest)) != 0 {
		return nil, fmt.Errorf("BACKEND_TOKEN_SIGNING_KEY_FILE must contain a single PEM block")
	}
	header := "-----BEGIN " + block.Type + "-----"
	if !bytes.HasPrefix(trimmed, []byte(header+"\n")) && !bytes.HasPrefix(trimmed, []byte(header+"\r\n")) {
		return nil, fmt.Errorf("BACKEND_TOKEN_SIGNING_KEY_FILE must contain a single PEM block")
	}
	if block.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("BACKEND_TOKEN_SIGNING_KEY_FILE must have PEM type PRIVATE KEY, got %q", block.Type)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse BACKEND_TOKEN_SIGNING_KEY_FILE PKCS#8 key: %w", err)
	}
	edKey, ok := parsed.(ed25519.PrivateKey)
	if !ok || len(edKey) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("BACKEND_TOKEN_SIGNING_KEY_FILE must contain an Ed25519 private key, got %T", parsed)
	}
	return edKey, nil
}

func parseTrustedProxyCIDRs(raw string) ([]netip.Prefix, bool, error) {
	parts := strings.Split(raw, ",")
	if len(parts) == 1 && strings.EqualFold(strings.TrimSpace(parts[0]), "none") {
		return nil, true, nil
	}
	cidrs := make([]netip.Prefix, 0, len(parts))
	for _, part := range parts {
		s := strings.TrimSpace(part)
		if s == "" {
			return nil, false, fmt.Errorf("invalid TRUSTED_PROXY_CIDRS: empty CIDR entry")
		}
		if strings.EqualFold(s, "none") {
			return nil, false, fmt.Errorf("invalid TRUSTED_PROXY_CIDRS: 'none' cannot be combined with CIDRs")
		}
		prefix, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, false, fmt.Errorf("invalid TRUSTED_PROXY_CIDRS entry %q: %w", s, err)
		}
		if prefix.Addr().Is4In6() {
			return nil, false, fmt.Errorf("invalid TRUSTED_PROXY_CIDRS entry %q: IPv4-mapped IPv6 prefixes are not supported; use IPv4 CIDR notation", s)
		}
		cidrs = append(cidrs, prefix.Masked())
	}
	return cidrs, false, nil
}

// Validate checks if the configuration is valid
func (c *Config) Validate() error {
	if strings.TrimSpace(c.KratosURL) == "" {
		return fmt.Errorf("KRATOS_URL cannot be empty")
	}

	if strings.TrimSpace(c.KratosAdminURL) == "" {
		return fmt.Errorf("KRATOS_ADMIN_URL cannot be empty")
	}

	if strings.TrimSpace(c.Port) == "" {
		return fmt.Errorf("PORT cannot be empty")
	}

	if strings.TrimSpace(c.BackendTokenIssuer) == "" {
		return fmt.Errorf("BACKEND_TOKEN_ISSUER cannot be empty")
	}

	if strings.TrimSpace(c.BackendTokenAudience) == "" {
		return fmt.Errorf("BACKEND_TOKEN_AUDIENCE cannot be empty")
	}

	if c.CacheTTL <= 0 {
		return fmt.Errorf("CACHE_TTL must be positive")
	}
	if c.CacheTTL > MaxCacheTTL {
		return fmt.Errorf("CACHE_TTL cannot exceed 60s")
	}

	if c.BackendTokenTTL <= 0 {
		return fmt.Errorf("BACKEND_TOKEN_TTL must be positive")
	}
	if c.BackendTokenTTL > MaxBackendTokenTTL {
		return fmt.Errorf("BACKEND_TOKEN_TTL cannot exceed 5m")
	}

	// CSRF_SECRET is required for security - no fallback to hardcoded values
	if strings.TrimSpace(c.CSRFSecret) == "" {
		return fmt.Errorf("CSRF_SECRET is required")
	}
	if len(c.CSRFSecret) < 32 {
		return fmt.Errorf("CSRF_SECRET must be at least 32 characters")
	}

	if len(c.BackendTokenSigningKey) != ed25519.PrivateKeySize {
		return fmt.Errorf("BACKEND_TOKEN_SIGNING_KEY_FILE is required and must contain a valid Ed25519 private key")
	}

	// INTERNAL_AUTH_SECRET is the shared bearer the /internal group compares
	// X-Internal-Auth against. No default — an unset value exits non-zero.
	if strings.TrimSpace(c.InternalAuthSecret) == "" {
		return fmt.Errorf("INTERNAL_AUTH_SECRET is required")
	}
	if len(c.InternalAuthSecret) < 32 {
		return fmt.Errorf("INTERNAL_AUTH_SECRET must be at least 32 characters")
	}

	if c.IntrospectRateLimit < 0 {
		return fmt.Errorf("INTROSPECT_RATE_LIMIT cannot be negative")
	}
	if c.IntrospectBurst < 0 {
		return fmt.Errorf("INTROSPECT_BURST cannot be negative")
	}
	if c.TrustedProxiesDisabled && len(c.TrustedProxyCIDRs) > 0 {
		return fmt.Errorf("TRUSTED_PROXY_CIDRS cannot combine 'none' with CIDRs")
	}
	if !c.TrustedProxiesDisabled && len(c.TrustedProxyCIDRs) == 0 {
		return fmt.Errorf("TRUSTED_PROXY_CIDRS is required")
	}

	return nil
}

// getEnv retrieves an environment variable or returns a fallback value.
// When <KEY>_FILE is non-empty, its file must be readable, safe, and non-empty;
// read or empty-file errors fail fast without falling back to <KEY> or fallback.
func getEnv(key, fallback string) (string, error) {
	// Check for _FILE suffix
	if fileValue := os.Getenv(key + "_FILE"); fileValue != "" {
		content, err := readConfigFile(strings.TrimSpace(fileValue))
		if err != nil {
			return "", fmt.Errorf("read %s_FILE: %w", key, err)
		}
		trimmed := strings.TrimSpace(string(content))
		if trimmed == "" {
			return "", fmt.Errorf("read %s_FILE: file is empty", key)
		}
		return trimmed, nil
	}

	if value := os.Getenv(key); value != "" {
		return value, nil
	}
	return fallback, nil
}
