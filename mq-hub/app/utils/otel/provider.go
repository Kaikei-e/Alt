// Package otel configures OpenTelemetry OTLP HTTP tracing and logging for mq-hub.
package otel

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// defaultRaskIngestFilePath is the default path to the Rask ingest credential secret mount.
const defaultRaskIngestFilePath = "/run/secrets/rask_ingest_token"

var tokenRegex = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

// Config holds OpenTelemetry configuration for mq-hub.
type Config struct {
	ServiceName    string
	ServiceVersion string
	Environment    string
	OTLPEndpoint   string
	Enabled        bool
	IngestToken    string
}

// ShutdownFunc flushes and shuts down initialized OpenTelemetry providers.
type ShutdownFunc func(context.Context) error

// ParseOTelEnabled strictly parses OTEL_ENABLED. Empty defaults to true;
// only explicit "true" or "false" (case-insensitive) are accepted.
func ParseOTelEnabled(raw string) (bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true, nil
	}
	if strings.EqualFold(trimmed, "true") {
		return true, nil
	}
	if strings.EqualFold(trimmed, "false") {
		return false, nil
	}
	return false, fmt.Errorf("parse OTEL_ENABLED: expected \"true\" or \"false\", got %q", raw)
}

// ValidateEndpoint checks that an OTLP endpoint is a valid http/https URL with a host.
func ValidateEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid OTEL_EXPORTER_OTLP_ENDPOINT: must be http or https with a hostname")
	}
	return nil
}

// ValidateIngestToken verifies that the Bearer token uses RFC 6750 b64token characters.
// Never echoes the token value in errors.
func ValidateIngestToken(token string) error {
	if token == "" || !tokenRegex.MatchString(token) {
		return fmt.Errorf("invalid RASK_INGEST_TOKEN format")
	}
	return nil
}

// ResolveRaskIngestToken resolves the Bearer token for authenticating OTLP telemetry
// export to rask-log-aggregator from RASK_INGEST_TOKEN or RASK_INGEST_TOKEN_FILE.
func ResolveRaskIngestToken() (string, error) {
	if token := strings.TrimSpace(os.Getenv("RASK_INGEST_TOKEN")); token != "" {
		if err := ValidateIngestToken(token); err != nil {
			return "", err
		}
		return token, nil
	}

	filePath := strings.TrimSpace(os.Getenv("RASK_INGEST_TOKEN_FILE"))
	if filePath == "" {
		filePath = defaultRaskIngestFilePath
	}
	content, err := readOperatorFile(filePath)
	if err != nil {
		return "", fmt.Errorf("read RASK_INGEST_TOKEN_FILE %s: %w", filePath, err)
	}
	token := strings.TrimSpace(string(content))
	if token == "" {
		return "", fmt.Errorf("RASK_INGEST_TOKEN_FILE %s resolved to an empty token", filePath)
	}
	if err := ValidateIngestToken(token); err != nil {
		return "", fmt.Errorf("RASK_INGEST_TOKEN_FILE %s: %w", filePath, err)
	}
	return token, nil
}

// ConfigFromEnv loads and validates OpenTelemetry configuration from environment variables.
func ConfigFromEnv() (Config, error) {
	enabled, err := ParseOTelEnabled(os.Getenv("OTEL_ENABLED"))
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		ServiceName:    getEnv("OTEL_SERVICE_NAME", "mq-hub"),
		ServiceVersion: getEnv("SERVICE_VERSION", "0.0.0"),
		Environment:    getEnv("DEPLOYMENT_ENV", "development"),
		OTLPEndpoint:   getEnv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://localhost:4318"),
		Enabled:        enabled,
	}

	if !cfg.Enabled {
		return cfg, nil
	}

	if err := ValidateEndpoint(cfg.OTLPEndpoint); err != nil {
		return Config{}, err
	}

	token, err := ResolveRaskIngestToken()
	if err != nil {
		return Config{}, err
	}
	cfg.IngestToken = token

	return cfg, nil
}

// InitProvider initializes OpenTelemetry trace and log providers exporting over OTLP HTTP.
// Metrics stay on Prometheus /metrics because rask-log-aggregator does not serve /v1/metrics.
func InitProvider(ctx context.Context, cfg Config) (ShutdownFunc, error) {
	if !cfg.Enabled {
		return func(context.Context) error { return nil }, nil
	}

	if err := ValidateEndpoint(cfg.OTLPEndpoint); err != nil {
		return nil, err
	}

	token := cfg.IngestToken
	if token == "" {
		var err error
		token, err = ResolveRaskIngestToken()
		if err != nil {
			return nil, fmt.Errorf("telemetry enabled but failed to resolve ingest token: %w", err)
		}
	}
	if err := ValidateIngestToken(token); err != nil {
		return nil, err
	}
	cfg.IngestToken = token

	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceName(cfg.ServiceName),
			semconv.ServiceVersion(cfg.ServiceVersion),
			semconv.DeploymentEnvironment(cfg.Environment),
		),
		resource.WithHost(),
		resource.WithProcess(),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create resource: %w", err)
	}

	tracerProvider, err := initTracerProvider(ctx, cfg, res)
	if err != nil {
		return nil, fmt.Errorf("failed to init tracer provider: %w", err)
	}

	loggerProvider, err := initLoggerProvider(ctx, cfg, res)
	if err != nil {
		_ = tracerProvider.Shutdown(ctx)
		return nil, fmt.Errorf("failed to init logger provider: %w", err)
	}

	otel.SetTracerProvider(tracerProvider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	otel.SetLoggerProvider(loggerProvider)

	return func(shutdownCtx context.Context) error {
		return errors.Join(
			tracerProvider.Shutdown(shutdownCtx),
			loggerProvider.Shutdown(shutdownCtx),
		)
	}, nil
}

func readOperatorFile(filePath string) ([]byte, error) {
	cleaned := filepath.Clean(filePath)
	root, err := os.OpenRoot(filepath.Dir(cleaned))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.ReadFile(filepath.Base(cleaned))
}

func buildHTTPTransport(sigEnvPrefix string) (http.RoundTripper, error) {
	envCA := envSignalOrCommon(sigEnvPrefix, "CERTIFICATE")
	envClientCert := envSignalOrCommon(sigEnvPrefix, "CLIENT_CERTIFICATE")
	envClientKey := envSignalOrCommon(sigEnvPrefix, "CLIENT_KEY")

	if envCA == "" && envClientCert == "" && envClientKey == "" {
		return http.DefaultTransport, nil
	}

	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}

	if envCA != "" {
		pem, err := readOperatorFile(envCA)
		if err != nil {
			return nil, fmt.Errorf("OTLP CA cert %s: %w", envCA, err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("OTLP CA cert %s: no valid PEM certificate found", envCA)
		}
		tlsCfg.RootCAs = pool
	}

	if envClientCert != "" || envClientKey != "" {
		if envClientCert == "" || envClientKey == "" {
			return nil, fmt.Errorf("OTLP mTLS requires both CLIENT_CERTIFICATE and CLIENT_KEY (signal %s)", sigEnvPrefix)
		}
		cert, err := tls.LoadX509KeyPair(envClientCert, envClientKey)
		if err != nil {
			return nil, fmt.Errorf("OTLP mTLS key pair (signal %s): %w", sigEnvPrefix, err)
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}

	return &http.Transport{TLSClientConfig: tlsCfg}, nil
}

func envSignalOrCommon(sigEnvPrefix, suffix string) string {
	if v := os.Getenv("OTEL_EXPORTER_OTLP_" + sigEnvPrefix + "_" + suffix); v != "" {
		return v
	}
	return os.Getenv("OTEL_EXPORTER_OTLP_" + suffix)
}

func newOTLPHTTPClient(sigEnvPrefix string) (*http.Client, error) {
	transport, err := buildHTTPTransport(sigEnvPrefix)
	if err != nil {
		return nil, err
	}
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: transport,
		// Refuse redirects so Bearer credentials are never forwarded to another origin.
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

func initTracerProvider(ctx context.Context, cfg Config, res *resource.Resource) (*sdktrace.TracerProvider, error) {
	u, err := url.Parse(cfg.OTLPEndpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid OTEL_EXPORTER_OTLP_ENDPOINT: must be http or https with a hostname")
	}

	client, err := newOTLPHTTPClient("TRACES")
	if err != nil {
		return nil, fmt.Errorf("OTLP trace TLS: %w", err)
	}

	baseURL := strings.TrimRight(cfg.OTLPEndpoint, "/")
	opts := []otlptracehttp.Option{
		otlptracehttp.WithEndpointURL(baseURL + "/v1/traces"),
		otlptracehttp.WithHTTPClient(client),
		otlptracehttp.WithHeaders(map[string]string{
			"Authorization": "Bearer " + cfg.IngestToken,
		}),
	}
	if u.Scheme == "http" {
		opts = append(opts, otlptracehttp.WithInsecure())
	}

	exporter, err := otlptracehttp.New(ctx, opts...)
	if err != nil {
		return nil, err
	}

	return sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter,
			sdktrace.WithBatchTimeout(5*time.Second),
			sdktrace.WithMaxExportBatchSize(512),
		),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	), nil
}

func initLoggerProvider(ctx context.Context, cfg Config, res *resource.Resource) (*sdklog.LoggerProvider, error) {
	u, err := url.Parse(cfg.OTLPEndpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid OTEL_EXPORTER_OTLP_ENDPOINT: must be http or https with a hostname")
	}

	client, err := newOTLPHTTPClient("LOGS")
	if err != nil {
		return nil, fmt.Errorf("OTLP log TLS: %w", err)
	}

	baseURL := strings.TrimRight(cfg.OTLPEndpoint, "/")
	opts := []otlploghttp.Option{
		otlploghttp.WithEndpointURL(baseURL + "/v1/logs"),
		otlploghttp.WithHTTPClient(client),
		otlploghttp.WithHeaders(map[string]string{
			"Authorization": "Bearer " + cfg.IngestToken,
		}),
	}
	if u.Scheme == "http" {
		opts = append(opts, otlploghttp.WithInsecure())
	}

	exporter, err := otlploghttp.New(ctx, opts...)
	if err != nil {
		return nil, err
	}

	return sdklog.NewLoggerProvider(
		sdklog.WithProcessor(sdklog.NewBatchProcessor(exporter,
			sdklog.WithExportInterval(5*time.Second),
			sdklog.WithExportMaxBatchSize(512),
		)),
		sdklog.WithResource(res),
	), nil
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}
