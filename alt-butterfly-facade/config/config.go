// Package config provides configuration management for alt-butterfly-facade.
package config

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// Config holds the configuration for the BFF service.
type Config struct {
	// Port is the port number for the BFF service
	Port string
	// BackendConnectURL is the URL of the alt-backend Connect-RPC service
	BackendConnectURL string
	// BackendInternalConnectURL is the URL of alt-backend's internal
	// Connect-RPC listener, which carries the admin services.
	BackendInternalConnectURL string
	// BackendRESTURL is the URL of the alt-backend REST API service
	BackendRESTURL string
	// BackendTokenVerifyKeyFile is the path to the PEM-encoded Ed25519 public
	// key (SPKI) that verifies backend tokens
	BackendTokenVerifyKeyFile string
	// BackendTokenIssuer is the expected issuer of backend tokens
	BackendTokenIssuer string
	// BackendTokenAudience is the expected audience of backend tokens
	BackendTokenAudience string
	// RequestTimeout is the timeout for unary RPC requests
	RequestTimeout time.Duration
	// StreamingTimeout is the timeout for streaming RPC requests
	StreamingTimeout time.Duration
	// TTSProxy is the explicit mode for the TTS proxy: "enabled" or "disabled"
	TTSProxy string
	// TTSConnectURL is the URL of the TTS service (e.g., http://tts-speaker:9700)
	TTSConnectURL string
	// AcolyteConnectURL is the mTLS URL of the Acolyte orchestrator (e.g., https://acolyte-orchestrator:9443)
	AcolyteConnectURL string
	// MTLSCertFile is the path to the client leaf certificate for east-west mTLS
	MTLSCertFile string
	// MTLSKeyFile is the path to the client private key for east-west mTLS
	MTLSKeyFile string
	// MTLSCAFile is the path to the CA trust bundle for east-west mTLS
	MTLSCAFile string
	// BackendOperatorTokenFile is the path to the operator token file for alt-backend :9102
	BackendOperatorTokenFile string
	// BackendOperatorToken is the operator token (alternative to file)
	BackendOperatorToken string
	// BackendOperatorAuth explicitly disables operator auth when set to "disabled"
	BackendOperatorAuth string

	// BFF Feature Flags
	// EnableCache enables response caching
	EnableCache bool
	// EnableCircuitBreaker enables circuit breaker pattern
	EnableCircuitBreaker bool
	// EnableDedup enables request deduplication
	EnableDedup bool
	// EnableErrorNormalization enables error response normalization
	EnableErrorNormalization bool

	// Cache Configuration
	// CacheMaxSize is the maximum number of entries in the cache
	CacheMaxSize int
	// CacheDefaultTTL is the default TTL for cached responses
	CacheDefaultTTL time.Duration

	// Circuit Breaker Configuration
	// CBFailureThreshold is the number of failures before opening the circuit
	CBFailureThreshold int
	// CBSuccessThreshold is the number of successes before closing the circuit
	CBSuccessThreshold int
	// CBOpenTimeout is how long the circuit stays open
	CBOpenTimeout time.Duration
	// CBExternalContentFailureThreshold is the number of failures before
	// opening the circuit of the external-content dependency class
	CBExternalContentFailureThreshold int
	// CBExternalContentOpenTimeout is how long the external-content circuit
	// stays open
	CBExternalContentOpenTimeout time.Duration

	// Dedup Configuration
	// DedupWindow is the time window for deduplicating requests
	DedupWindow time.Duration
}

// NewConfig creates a new Config from environment variables with defaults.
func NewConfig() *Config {
	return &Config{
		Port:                      getEnv("BFF_PORT", "9200"),
		BackendConnectURL:         getEnv("BACKEND_CONNECT_URL", "http://alt-backend:9101"),
		BackendInternalConnectURL: getEnv("BACKEND_INTERNAL_CONNECT_URL", "http://alt-backend:9102"),
		BackendRESTURL:            getEnv("BACKEND_REST_URL", "http://alt-backend:9000"),
		BackendTokenVerifyKeyFile: getEnv("BACKEND_TOKEN_VERIFY_KEY_FILE", ""),
		BackendTokenIssuer:        getEnv("BACKEND_TOKEN_ISSUER", "auth-hub"),
		BackendTokenAudience:      getEnv("BACKEND_TOKEN_AUDIENCE", "alt-backend"),
		RequestTimeout:            getDurationEnv("BFF_REQUEST_TIMEOUT", 30*time.Second),
		StreamingTimeout:          getDurationEnv("BFF_STREAMING_TIMEOUT", 40*time.Minute),
		TTSProxy:                  getEnv("TTS_PROXY", ""),
		TTSConnectURL:             getEnv("TTS_CONNECT_URL", ""),
		AcolyteConnectURL:         getEnv("ACOLYTE_CONNECT_MTLS_URL", ""),
		MTLSCertFile:              getEnv("MTLS_CERT_FILE", ""),
		MTLSKeyFile:               getEnv("MTLS_KEY_FILE", ""),
		MTLSCAFile:                getEnv("MTLS_CA_FILE", ""),
		BackendOperatorTokenFile:  getEnv("BACKEND_OPERATOR_TOKEN_FILE", ""),
		BackendOperatorToken:      getEnv("BACKEND_OPERATOR_TOKEN", ""),
		BackendOperatorAuth:       getEnv("BACKEND_OPERATOR_AUTH", getEnv("OPERATOR_AUTH", "")),

		// BFF Feature Flags (all enabled by default)
		EnableCache:              true,
		EnableCircuitBreaker:     true,
		EnableDedup:              true,
		EnableErrorNormalization: true,

		// Cache Configuration (hardcoded defaults)
		CacheMaxSize:    1000,
		CacheDefaultTTL: 30 * time.Second,

		// Circuit Breaker Configuration (hardcoded defaults)
		CBFailureThreshold: 5,
		CBSuccessThreshold: 2,
		CBOpenTimeout:      30 * time.Second,

		// The external-content class fetches third-party publisher sites, so
		// its budget is deliberately looser than an internal dependency's: a
		// paywalled or rate-limited domain is not an alt-backend outage, and
		// tripping after 5 of them would black out article reading. It also
		// re-probes 6x sooner, because the next article is usually a
		// different publisher and 30s of blackout is a whole reading session.
		CBExternalContentFailureThreshold: 20,
		CBExternalContentOpenTimeout:      5 * time.Second,

		// Dedup Configuration (hardcoded defaults)
		DedupWindow: 100 * time.Millisecond,
	}
}

// LoadBackendTokenVerifyKey loads the Ed25519 public key used to verify backend tokens.
func (c *Config) LoadBackendTokenVerifyKey() (ed25519.PublicKey, error) {
	if c.BackendTokenVerifyKeyFile == "" {
		return nil, errors.New("backend token verify key not configured: set BACKEND_TOKEN_VERIFY_KEY_FILE")
	}
	data, err := os.ReadFile(c.BackendTokenVerifyKeyFile)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PUBLIC KEY" {
		return nil, errors.New("BACKEND_TOKEN_VERIFY_KEY_FILE must contain a PEM \"PUBLIC KEY\" block")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse backend token verify key: %w", err)
	}
	key, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("backend token verify key must be an Ed25519 public key")
	}
	return key, nil
}

// minOperatorTokenLen matches alt-backend's minimum so a truncated secret fails
// here at startup instead of as a runtime 401 on every admin RPC.
const minOperatorTokenLen = 24

// LoadOperatorToken loads the operator bearer token used for admin RPCs to alt-backend.
// When BackendInternalConnectURL is set, a token is required unless BackendOperatorAuth is "disabled".
func (c *Config) LoadOperatorToken() (string, bool, error) {
	if strings.EqualFold(strings.TrimSpace(c.BackendOperatorAuth), "disabled") {
		return "", false, nil
	}

	if c.BackendOperatorTokenFile != "" {
		data, err := os.ReadFile(c.BackendOperatorTokenFile)
		if err != nil {
			return "", false, fmt.Errorf("read BACKEND_OPERATOR_TOKEN_FILE %s: %w", c.BackendOperatorTokenFile, err)
		}
		token := strings.TrimSpace(string(data))
		if token == "" {
			return "", false, fmt.Errorf("BACKEND_OPERATOR_TOKEN_FILE=%s resolved to an empty token", c.BackendOperatorTokenFile)
		}
		if len(token) < minOperatorTokenLen {
			return "", false, fmt.Errorf("BACKEND_OPERATOR_TOKEN_FILE=%s token is shorter than %d characters", c.BackendOperatorTokenFile, minOperatorTokenLen)
		}
		return token, true, nil
	}

	if token := strings.TrimSpace(c.BackendOperatorToken); token != "" {
		if len(token) < minOperatorTokenLen {
			return "", false, fmt.Errorf("BACKEND_OPERATOR_TOKEN is shorter than %d characters", minOperatorTokenLen)
		}
		return token, true, nil
	}

	if c.BackendInternalConnectURL != "" {
		return "", false, errors.New("BACKEND_OPERATOR_TOKEN_FILE or BACKEND_OPERATOR_TOKEN is required when BACKEND_INTERNAL_CONNECT_URL is set; set BACKEND_OPERATOR_AUTH=disabled to run without operator authentication")
	}

	return "", false, nil
}

// Validate validates the configuration.
func (c *Config) Validate() error {
	if c.Port == "" {
		return errors.New("BFF_PORT is required")
	}
	if c.BackendConnectURL == "" {
		return errors.New("BACKEND_CONNECT_URL is required")
	}
	if c.TTSProxy == "" {
		return errors.New("TTS_PROXY is required")
	}
	if c.TTSProxy != "enabled" && c.TTSProxy != "disabled" {
		return errors.New("TTS_PROXY must be 'enabled' or 'disabled'")
	}
	if c.TTSProxy == "enabled" {
		if c.TTSConnectURL == "" {
			return errors.New("TTS_CONNECT_URL is required when TTS_PROXY is enabled")
		}
		if !strings.HasPrefix(c.TTSConnectURL, "https://") {
			return errors.New("TTS_CONNECT_URL must be https:// when TTS_PROXY is enabled")
		}
	}
	if c.AcolyteConnectURL == "" {
		return errors.New("ACOLYTE_CONNECT_MTLS_URL is required")
	}
	if !strings.HasPrefix(c.AcolyteConnectURL, "https://") {
		return errors.New("ACOLYTE_CONNECT_MTLS_URL must be https://")
	}
	if c.MTLSCertFile == "" {
		return errors.New("MTLS_CERT_FILE is required")
	}
	if c.MTLSKeyFile == "" {
		return errors.New("MTLS_KEY_FILE is required")
	}
	if c.MTLSCAFile == "" {
		return errors.New("MTLS_CA_FILE is required")
	}
	return nil
}

// getEnv returns the value of an environment variable or a default value.
func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// getDurationEnv returns the value of an environment variable as a duration or a default value.
func getDurationEnv(key string, defaultValue time.Duration) time.Duration {
	if value := os.Getenv(key); value != "" {
		if d, err := time.ParseDuration(value); err == nil {
			return d
		}
	}
	return defaultValue
}
