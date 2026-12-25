package config

import (
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"knowledge-sovereign/tlsutil"
)

const (
	UserTokenVerifierModeIntrospection = "introspection"
	UserTokenVerifierModeLocal         = "local"
	UserTokenVerifierModeNone          = "none"
)

// Config holds the service configuration.
type Config struct {
	AppEnv      string
	DatabaseURL string
	ListenAddr  string
	MetricsAddr string
	// AdminToken is required as a Bearer token on the /admin/* endpoints
	// (snapshots/retention/storage) served on MetricsAddr. It is only empty
	// when AdminAuthEnabled is false, which requires ADMIN_AUTH=disabled to
	// be set explicitly: an unset token is a startup failure, not an open
	// door (Rule 9).
	AdminToken string
	// AdminAuthEnabled reports whether the Bearer gate is active. main.go
	// logs it loudly at startup so "forgot to set it" and "intentionally
	// open" are never indistinguishable (Rule 8).
	AdminAuthEnabled bool

	// EventToken is required as a Bearer token on the :9500 Connect-RPC listener
	// (services.sovereign.v1). It is only empty when EventAuthEnabled is false,
	// which requires EVENT_AUTH=disabled to be set explicitly: an unset token
	// is a startup failure, not an open door (Rule 9).
	EventToken string
	// EventAuthEnabled reports whether the Bearer gate is active on :9500. main.go
	// logs it loudly at startup so "forgot to set it" and "intentionally
	// open" are never indistinguishable (Rule 8).
	EventAuthEnabled bool

	// AuthPolicy holds the per-service capability policy.
	AuthPolicy *AuthPolicy
	// UserJWTVerifier verifies caller delegation tokens (X-Alt-Backend-Token).
	UserJWTVerifier TokenVerifier
	// UserTokenVerifierMode records the active verifier selection (introspection, local, or none).
	UserTokenVerifierMode string

	// Snapshot / retention filesystem paths and build identity.
	SnapshotDir   string
	ArchiveDir    string
	BuildRef      string
	SchemaVersion string

	// Projector / planner tick intervals and batch sizes.
	ProjectorTickInterval        time.Duration
	BranchPlannerTickInterval    time.Duration
	ProjectionHealthTickInterval time.Duration
	TrailProjectorBatchSize      int
	TrailProjectorMaxBatches     int
	HomeProjectorBatchSize       int
	HomeProjectorMaxBatches      int
	ReadingProjectorBatchSize    int
	ReadingProjectorMaxBatches   int

	// Inbound Connect-RPC mTLS listener settings.
	MTLSListen       bool
	MTLSAddr         string
	MTLSCertFile     string
	MTLSKeyFile      string
	MTLSCAFile       string
	MTLSAllowedPeers []string
	MTLSConfig       *tls.Config
}

// Load reads configuration from environment variables.
func Load() (*Config, error) {
	appEnv, appEnvExplicit, err := loadAppEnv()
	if err != nil {
		return nil, err
	}

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}

	listenAddr := os.Getenv("LISTEN_ADDR")
	if listenAddr == "" {
		listenAddr = ":9500"
	}

	metricsAddr := os.Getenv("METRICS_ADDR")
	if metricsAddr == "" {
		metricsAddr = ":9501"
	}

	snapshotDir := os.Getenv("SNAPSHOT_DIR")
	if snapshotDir == "" {
		snapshotDir = "/data/snapshots"
	}
	archiveDir := os.Getenv("ARCHIVE_DIR")
	if archiveDir == "" {
		archiveDir = "/tmp/archives"
	}
	buildRef := os.Getenv("BUILD_REF")
	if buildRef == "" {
		buildRef = "dev"
	}
	schemaVersion := os.Getenv("SCHEMA_VERSION")
	if schemaVersion == "" {
		schemaVersion = "00032"
	}

	adminToken, adminAuthEnabled, err := loadAdminAuth(appEnv, appEnvExplicit)
	if err != nil {
		return nil, err
	}

	authPolicyFile := os.Getenv("EVENT_AUTH_POLICY_FILE")
	if authPolicyFile == "" {
		authPolicyFile = os.Getenv("SOVEREIGN_AUTH_POLICY_FILE")
	}

	var authPolicy *AuthPolicy
	if authPolicyFile != "" {
		pol, err := LoadPolicyFile(authPolicyFile)
		if err != nil {
			return nil, fmt.Errorf("load auth policy: %w", err)
		}
		authPolicy = pol
	}

	var eventToken string
	var eventAuthEnabled bool
	if os.Getenv("EVENT_AUTH") == "disabled" {
		if !allowDisabledAuth(appEnv, appEnvExplicit) {
			return nil, fmt.Errorf("EVENT_AUTH=disabled requires APP_ENV to be explicitly set to development, test, or staging")
		}
		slog.Warn("EVENT_AUTH is disabled; event-log RPC listener is unauthenticated", "app_env", appEnv)
		eventAuthEnabled = false
	} else if authPolicy != nil {
		// When policy is enabled, legacy shared-token escape is strictly disabled.
		eventAuthEnabled = true
		eventToken = ""
	} else {
		tok, enabled, err := loadEventAuth()
		if err != nil {
			return nil, err
		}
		eventToken = tok
		eventAuthEnabled = enabled
	}

	verifyKeyFile := strings.TrimSpace(os.Getenv("BACKEND_TOKEN_VERIFY_KEY_FILE"))
	introspectionURL := strings.TrimSpace(os.Getenv("USER_JWT_INTROSPECTION_URL"))

	var userVerifier TokenVerifier
	verifierMode := UserTokenVerifierModeNone
	switch {
	case verifyKeyFile != "" && introspectionURL != "":
		return nil, fmt.Errorf("BACKEND_TOKEN_VERIFY_KEY_FILE and USER_JWT_INTROSPECTION_URL cannot both be set; configure only one")
	case verifyKeyFile != "":
		uv, err := LoadLocalUserJWTVerifier()
		if err != nil {
			return nil, fmt.Errorf("load local JWT verifier: %w", err)
		}
		userVerifier = uv
		verifierMode = UserTokenVerifierModeLocal
	case introspectionURL != "":
		uv, err := LoadRemoteUserJWTVerifier(introspectionURL)
		if err != nil {
			return nil, fmt.Errorf("load remote JWT verifier: %w", err)
		}
		userVerifier = uv
		verifierMode = UserTokenVerifierModeIntrospection
	default:
		if eventAuthEnabled && authPolicy.RequiresUserToken() {
			return nil, fmt.Errorf("auth policy requires user-token verification: set BACKEND_TOKEN_VERIFY_KEY_FILE or USER_JWT_INTROSPECTION_URL")
		}
	}

	mtlsCfg, err := loadMTLSConfig()
	if err != nil {
		return nil, err
	}

	return &Config{
		AppEnv:                       appEnv,
		DatabaseURL:                  dbURL,
		ListenAddr:                   listenAddr,
		MetricsAddr:                  metricsAddr,
		AdminToken:                   adminToken,
		AdminAuthEnabled:             adminAuthEnabled,
		EventToken:                   eventToken,
		EventAuthEnabled:             eventAuthEnabled,
		AuthPolicy:                   authPolicy,
		UserJWTVerifier:              userVerifier,
		UserTokenVerifierMode:        verifierMode,
		SnapshotDir:                  snapshotDir,
		ArchiveDir:                   archiveDir,
		BuildRef:                     buildRef,
		SchemaVersion:                schemaVersion,
		ProjectorTickInterval:        parseDurationEnv("KNOWLEDGE_SOVEREIGN_PROJECTOR_TICK_INTERVAL", 5*time.Second),
		BranchPlannerTickInterval:    parseDurationEnv("KNOWLEDGE_SOVEREIGN_BRANCH_PLANNER_TICK_INTERVAL", 30*time.Second),
		ProjectionHealthTickInterval: parseDurationEnv("KNOWLEDGE_SOVEREIGN_PROJECTION_HEALTH_TICK_INTERVAL", 60*time.Second),
		TrailProjectorBatchSize:      parseIntEnv("KNOWLEDGE_SOVEREIGN_TRAIL_PROJECTOR_BATCH_SIZE", 500),
		TrailProjectorMaxBatches:     parseIntEnv("KNOWLEDGE_SOVEREIGN_TRAIL_PROJECTOR_MAX_BATCHES_PER_TICK", 40),
		HomeProjectorBatchSize:       parseIntEnv("KNOWLEDGE_SOVEREIGN_HOME_PROJECTOR_BATCH_SIZE", 500),
		HomeProjectorMaxBatches:      parseIntEnv("KNOWLEDGE_SOVEREIGN_HOME_PROJECTOR_MAX_BATCHES_PER_TICK", 40),
		ReadingProjectorBatchSize:    parseIntEnv("KNOWLEDGE_SOVEREIGN_READING_PROJECTOR_BATCH_SIZE", 500),
		ReadingProjectorMaxBatches:   parseIntEnv("KNOWLEDGE_SOVEREIGN_READING_PROJECTOR_MAX_BATCHES_PER_TICK", 40),
		MTLSListen:                   mtlsCfg.listen,
		MTLSAddr:                     mtlsCfg.addr,
		MTLSCertFile:                 mtlsCfg.certFile,
		MTLSKeyFile:                  mtlsCfg.keyFile,
		MTLSCAFile:                   mtlsCfg.caFile,
		MTLSAllowedPeers:             mtlsCfg.allowedPeers,
		MTLSConfig:                   mtlsCfg.tlsConfig,
	}, nil
}

func loadAppEnv() (string, bool, error) {
	raw := strings.TrimSpace(os.Getenv("APP_ENV"))
	if raw == "" {
		return "development", false, nil
	}
	normalized := strings.ToLower(raw)
	switch normalized {
	case "development", "test", "staging", "production":
		return normalized, true, nil
	default:
		return "", false, fmt.Errorf("invalid APP_ENV %q: must be development, test, staging, or production", raw)
	}
}

func allowDisabledAuth(appEnv string, appEnvExplicit bool) bool {
	return appEnvExplicit && (appEnv == "development" || appEnv == "test" || appEnv == "staging")
}

// minAdminTokenLen keeps the Bearer token out of guessable range; the admin
// surface exports partitions and writes snapshots to a host bind mount.
const minAdminTokenLen = 24

// minEventTokenLen enforces the same entropy requirement on the event-log
// listener, which accepts durable state mutations.
const minEventTokenLen = 24

// loadAdminAuth resolves the admin Bearer token from ADMIN_TOKEN_FILE (docker
// secret) or ADMIN_TOKEN. Absence is a startup failure: the only way to run
// without the gate is ADMIN_AUTH=disabled, spelled out by an operator.
func loadAdminAuth(appEnv string, appEnvExplicit bool) (string, bool, error) {
	if os.Getenv("ADMIN_AUTH") == "disabled" {
		if !allowDisabledAuth(appEnv, appEnvExplicit) {
			return "", false, fmt.Errorf("ADMIN_AUTH=disabled requires APP_ENV to be explicitly set to development, test, or staging")
		}
		slog.Warn("ADMIN_AUTH is disabled; /admin/* endpoints are unauthenticated", "app_env", appEnv)
		return "", false, nil
	}

	if path := os.Getenv("ADMIN_TOKEN_FILE"); path != "" {
		data, err := readSecretFile(path)
		if err != nil {
			return "", false, fmt.Errorf("read ADMIN_TOKEN_FILE: %w", err)
		}
		token := strings.TrimSpace(string(data))
		if len(token) < minAdminTokenLen {
			return "", false, fmt.Errorf("admin token from ADMIN_TOKEN_FILE must be at least %d characters", minAdminTokenLen)
		}
		return token, true, nil
	}

	if token := strings.TrimSpace(os.Getenv("ADMIN_TOKEN")); token != "" {
		if len(token) < minAdminTokenLen {
			return "", false, fmt.Errorf("ADMIN_TOKEN must be at least %d characters", minAdminTokenLen)
		}
		return token, true, nil
	}

	return "", false, fmt.Errorf(
		"ADMIN_TOKEN or ADMIN_TOKEN_FILE is required; set ADMIN_AUTH=disabled to run the /admin/* endpoints without authentication")
}

// loadEventAuth resolves the event-log Bearer token from EVENT_TOKEN_FILE
// (docker secret) or EVENT_TOKEN. Absence is a startup failure: the only way to run
// without the gate is EVENT_AUTH=disabled, spelled out by an operator in Load.
func loadEventAuth() (string, bool, error) {
	if path := os.Getenv("EVENT_TOKEN_FILE"); path != "" {
		data, err := readSecretFile(path)
		if err != nil {
			return "", false, fmt.Errorf("read EVENT_TOKEN_FILE: %w", err)
		}
		token := strings.TrimSpace(string(data))
		if len(token) < minEventTokenLen {
			return "", false, fmt.Errorf("event token from EVENT_TOKEN_FILE must be at least %d characters", minEventTokenLen)
		}
		return token, true, nil
	}

	if token := strings.TrimSpace(os.Getenv("EVENT_TOKEN")); token != "" {
		if len(token) < minEventTokenLen {
			return "", false, fmt.Errorf("EVENT_TOKEN must be at least %d characters", minEventTokenLen)
		}
		return token, true, nil
	}

	return "", false, fmt.Errorf(
		"EVENT_TOKEN or EVENT_TOKEN_FILE is required; set EVENT_AUTH=disabled to run the event-log RPC listener without authentication")
}

// parseDurationEnv reads a duration from env, falling back to the supplied
// default. Negative or unparseable values fall back without error so a
// misconfigured operator override does not crash the service.
func parseDurationEnv(name string, fallback time.Duration) time.Duration {
	v := os.Getenv(name)
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		slog.Warn("invalid duration env, using fallback", "env", name, "value", v, "fallback", fallback.String())
		return fallback
	}
	return d
}

func parseIntEnv(name string, fallback int) int {
	v := os.Getenv(name)
	if v == "" {
		return fallback
	}
	i, err := strconv.Atoi(v)
	if err != nil || i <= 0 {
		slog.Warn("invalid int env, using fallback", "env", name, "value", v, "fallback", fallback)
		return fallback
	}
	return i
}

func readSecretFile(filePath string) (data []byte, err error) {
	cleaned := filepath.Clean(filePath)
	if cleaned == "" || cleaned == "." || cleaned == "/" {
		return nil, fmt.Errorf("invalid file path: %q", filePath)
	}
	root, err := os.OpenRoot(filepath.Dir(cleaned))
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := root.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	f, err := root.Open(filepath.Base(cleaned))
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	return io.ReadAll(f)
}

type mtlsConfig struct {
	listen       bool
	addr         string
	certFile     string
	keyFile      string
	caFile       string
	allowedPeers []string
	tlsConfig    *tls.Config
}

func loadMTLSConfig() (mtlsConfig, error) {
	rawListen := strings.TrimSpace(os.Getenv("MTLS_LISTEN"))
	if rawListen == "" {
		return mtlsConfig{}, fmt.Errorf("MTLS_LISTEN is required: set MTLS_LISTEN=true or MTLS_LISTEN=false")
	}

	switch strings.ToLower(rawListen) {
	case "false":
		return mtlsConfig{listen: false}, nil
	case "true":
	default:
		return mtlsConfig{}, fmt.Errorf("invalid MTLS_LISTEN %q: must be true or false", rawListen)
	}

	mtlsPort := strings.TrimSpace(os.Getenv("MTLS_PORT"))
	if mtlsPort == "" {
		mtlsPort = "9443"
	}
	portNum, err := strconv.Atoi(mtlsPort)
	if err != nil || portNum < 1 || portNum > 65535 {
		return mtlsConfig{}, fmt.Errorf("invalid MTLS_PORT %q: must be a TCP port between 1 and 65535", mtlsPort)
	}

	certFile := strings.TrimSpace(os.Getenv("MTLS_CERT_FILE"))
	if certFile == "" {
		return mtlsConfig{}, fmt.Errorf("MTLS_CERT_FILE is required when MTLS_LISTEN=true")
	}
	keyFile := strings.TrimSpace(os.Getenv("MTLS_KEY_FILE"))
	if keyFile == "" {
		return mtlsConfig{}, fmt.Errorf("MTLS_KEY_FILE is required when MTLS_LISTEN=true")
	}
	caFile := strings.TrimSpace(os.Getenv("MTLS_CA_FILE"))
	if caFile == "" {
		return mtlsConfig{}, fmt.Errorf("MTLS_CA_FILE is required when MTLS_LISTEN=true")
	}

	allowedPeers := parseAllowedPeers(os.Getenv("MTLS_ALLOWED_PEERS"))
	if len(allowedPeers) == 0 {
		return mtlsConfig{}, fmt.Errorf("MTLS_ALLOWED_PEERS is required when MTLS_LISTEN=true")
	}

	tlsCfg, err := tlsutil.LoadServerConfig(
		certFile,
		keyFile,
		caFile,
		tlsutil.WithClientAuth(tls.RequireAndVerifyClientCert),
		tlsutil.WithAllowedPeers(allowedPeers...),
	)
	if err != nil {
		return mtlsConfig{}, fmt.Errorf("load mTLS server config: %w", err)
	}

	return mtlsConfig{
		listen:       true,
		addr:         ":" + mtlsPort,
		certFile:     certFile,
		keyFile:      keyFile,
		caFile:       caFile,
		allowedPeers: allowedPeers,
		tlsConfig:    tlsCfg,
	}, nil
}

func parseAllowedPeers(csv string) []string {
	parts := strings.Split(csv, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
