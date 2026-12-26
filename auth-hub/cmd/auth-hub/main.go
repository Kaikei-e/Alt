package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"auth-hub/internal/adapter/gateway"
	adapterhandler "auth-hub/internal/adapter/handler"
	infracache "auth-hub/internal/infrastructure/cache"
	infratoken "auth-hub/internal/infrastructure/token"
	"auth-hub/internal/usecase"

	"auth-hub/config"
	"auth-hub/internal/pki"
	appmiddleware "auth-hub/middleware"
	"auth-hub/tlsutil"
	"auth-hub/utils/logger"
	"auth-hub/utils/otel"

	"auth-hub/internal/httpserver"

	echootel "github.com/labstack/echo-otel/v5"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"
	otelapi "go.opentelemetry.io/otel"
	"golang.org/x/sync/errgroup"
	"golang.org/x/time/rate"
)

// wireInternalAuth is the sole choke point for /internal auth wiring.
// config.Validate() already requires a non-empty InternalAuthSecret, so an
// empty secret here panics instead of degrading.
func wireInternalAuth(cfg *config.Config) echo.MiddlewareFunc {
	if cfg.InternalAuthSecret == "" {
		panic("main: INTERNAL_AUTH_SECRET must be set before wiring internal auth")
	}
	return appmiddleware.InternalAuth(cfg.InternalAuthSecret)
}

// buildPlaintextHandler resolves the http.Handler for the plaintext port :8888.
// By default, it wraps the Echo router with PlaintextHealthOnly so that business
// routes (/session, /validate, /csrf, /internal) are never served over unencrypted HTTP.
// Only explicit dev opt-in (devPlaintextAllowed=true) serves business routes over plaintext.
func buildPlaintextHandler(e *echo.Echo, devPlaintextAllowed bool) http.Handler {
	if devPlaintextAllowed {
		return e
	}
	return appmiddleware.PlaintextHealthOnly(e)
}

func configureTrustedProxies(ctx context.Context, e *echo.Echo, cfg *config.Config, log *slog.Logger) {
	if cfg == nil || (cfg.TrustedProxiesDisabled && len(cfg.TrustedProxyCIDRs) > 0) || (!cfg.TrustedProxiesDisabled && len(cfg.TrustedProxyCIDRs) == 0) {
		panic("main: TRUSTED_PROXY_CIDRS must be configured or explicitly set to none before configuring IP extractor")
	}
	if cfg.TrustedProxiesDisabled {
		e.IPExtractor = appmiddleware.NewTrustedProxyIPExtractor(nil)
		log.InfoContext(ctx, "trusted_proxy_cidrs_disabled")
		return
	}
	formatted := make([]string, len(cfg.TrustedProxyCIDRs))
	for i, p := range cfg.TrustedProxyCIDRs {
		formatted[i] = p.String()
	}
	e.IPExtractor = appmiddleware.NewTrustedProxyIPExtractor(cfg.TrustedProxyCIDRs)
	log.InfoContext(ctx, "trusted_proxy_cidrs_configured", "trusted_proxy_cidrs", formatted)
}

// newRequestLoggerMiddleware builds the Echo request logger middleware that emits
// structured JSON logs via the Echo context logger while skipping /health.
func newRequestLoggerMiddleware() echo.MiddlewareFunc {
	return middleware.RequestLoggerWithConfig(middleware.RequestLoggerConfig{
		Skipper: func(c *echo.Context) bool {
			path := c.Request().URL.Path
			return path == "/health"
		},
		LogStatus:   true,
		LogURI:      true,
		LogMethod:   true,
		LogLatency:  true,
		HandleError: true,
		LogValuesFunc: func(c *echo.Context, v middleware.RequestLoggerValues) error {
			rctx := c.Request().Context()
			if v.Error == nil {
				c.Logger().InfoContext(rctx, "request completed",
					"method", v.Method,
					"uri", v.URI,
					"status", v.Status,
					"latency_ms", v.Latency.Milliseconds())
			} else {
				c.Logger().ErrorContext(rctx, "request failed",
					"method", v.Method,
					"uri", v.URI,
					"status", v.Status,
					"latency_ms", v.Latency.Milliseconds(),
					"error", v.Error.Error())
			}
			return nil
		},
	})
}

type authHubHandlers struct {
	validate *adapterhandler.ValidateHandler
	session  *adapterhandler.SessionHandler
	csrf     *adapterhandler.CSRFHandler
	health   *adapterhandler.HealthHandler
	internal *adapterhandler.InternalHandler
}

// configureAuthHubEcho wires auth-hub's trusted proxies, middleware stack,
// rate limiters, and public/internal routes onto e.
func configureAuthHubEcho(ctx context.Context, e *echo.Echo, cfg *config.Config, otelCfg otel.Config, appLog *slog.Logger, h authHubHandlers) {
	e.Logger = appLog

	configureTrustedProxies(ctx, e, cfg, appLog)

	// Security middleware
	e.Use(appmiddleware.SecurityHeaders())

	// OpenTelemetry tracing
	if otelCfg.Enabled {
		e.Use(echootel.NewMiddlewareWithConfig(echootel.Config{
			ServerName:     otelCfg.ServiceName,
			Skipper:        appmiddleware.OTelSkipper,
			TracerProvider: otelapi.GetTracerProvider(),
			Propagators:    otelapi.GetTextMapPropagator(),
		}))
		e.Use(appmiddleware.OTelStatusMiddleware())
	}

	// Request logging
	e.Use(newRequestLoggerMiddleware())

	e.Use(middleware.Recover())

	// Rate limiters per endpoint group
	validateBurst := int(cfg.ValidateRateLimit * 10) // burst = 10x rate
	if validateBurst < 10 {
		validateBurst = 10
	}
	validateRL := appmiddleware.NewRateLimiter(rate.Limit(cfg.ValidateRateLimit), validateBurst)
	sessionBurst := int(cfg.SessionRateLimit * 10) // burst = 10x rate
	if sessionBurst < 5 {
		sessionBurst = 5
	}
	sessionRL := appmiddleware.NewSessionLimiter(rate.Limit(cfg.SessionRateLimit), sessionBurst)
	csrfBurst := int(cfg.CSRFRateLimit * 10)
	if csrfBurst < 10 {
		csrfBurst = 10
	}
	csrfRL := appmiddleware.NewRateLimiter(rate.Limit(cfg.CSRFRateLimit), csrfBurst)
	internalRL := appmiddleware.NewRateLimiter(10.0/60.0, 3) // 10 req/min, burst 3 for cache invalidation & system user

	introspectBurst := cfg.IntrospectBurst
	if introspectBurst <= 0 {
		introspectBurst = 100
	}
	introspectLimit := cfg.IntrospectRateLimit
	if introspectLimit <= 0 {
		introspectLimit = 1200.0 / 60.0
	}
	introspectRL := appmiddleware.NewRateLimiter(rate.Limit(introspectLimit), introspectBurst)

	// Public routes
	e.GET("/validate", h.validate.Handle, validateRL.Middleware())
	e.GET("/session", h.session.Handle, sessionRL.Validating())
	e.POST("/session/invalidate", h.session.HandleInvalidate, sessionRL.Middleware())
	e.POST("/csrf", h.csrf.Handle, csrfRL.Middleware())
	e.GET("/health", h.health.Handle)

	// Internal routes (protected by INTERNAL_AUTH_SECRET — see wireInternalAuth — and by mTLS).
	internalGroup := e.Group("/internal",
		internalRL.Middleware(),
		appmiddleware.RequireMTLS(),
	)
	internalGroup.Use(wireInternalAuth(cfg))
	internalGroup.GET("/system-user", h.internal.HandleSystemUser)
	internalGroup.POST("/session/invalidate", h.internal.HandleInvalidateSession)

	// Introspect route: dedicated high-capacity limiter for Search/Sov RPCs, mTLS ONLY (no shared bearer), narrow CN check
	introspectGroup := e.Group("/internal", introspectRL.Middleware())
	introspectGroup.POST("/token/introspect", h.internal.HandleIntrospectToken, appmiddleware.RequireMTLSPeer([]string{"search-indexer", "knowledge-sovereign"}))
}

// newPlaintextServer constructs auth-hub's plaintext listener with ReadHeaderTimeout
// only (no unrequested IdleTimeout — see corpus C-11).
func newPlaintextServer(addr string, handler http.Handler) *http.Server {
	return httpserver.New(httpserver.Config{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	})
}

func main() {
	// Handle healthcheck subcommand (for Docker healthcheck in distroless image)
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		if err := runHealthcheck(); err != nil {
			fmt.Fprintf(os.Stderr, "Healthcheck failed: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	// Initialize OpenTelemetry
	otelCfg, err := otel.ConfigFromEnv()
	if err != nil {
		slog.Error("failed to parse OpenTelemetry configuration", "error", err)
		os.Exit(1)
	}
	otelShutdown, err := otel.InitProvider(ctx, otelCfg)
	if err != nil {
		slog.Error("failed to initialize OpenTelemetry", "error", err)
		os.Exit(1)
	}

	// Initialize structured logger
	appLog := logger.Init(otelCfg.Enabled)

	// Load configuration
	cfg, err := config.Load()
	if err != nil {
		slog.ErrorContext(ctx, "failed to load configuration", "error", err)
		os.Exit(1)
	}

	slog.InfoContext(ctx, "configuration loaded",
		"kratos_url", cfg.KratosURL,
		"port", cfg.Port,
		"cache_ttl", cfg.CacheTTL)

	pkiHandle, err := pki.Start(ctx, slog.Default(), "auth-hub")
	if err != nil {
		slog.ErrorContext(ctx, "pki enrollment failed", "error_type", pki.LogSafeError(err))
		os.Exit(1)
	}
	if pkiHandle != nil {
		defer pkiHandle.Stop()
	}
	var pkiMetrics http.Handler
	if pkiHandle != nil {
		pkiMetrics = pkiHandle.MetricsHandler()
	}
	opsSrv, err := pki.ListenOps(ctx, slog.Default(), "auth-hub", pkiMetrics)
	if err != nil {
		slog.ErrorContext(ctx, "pki ops listener failed", "error", err)
		os.Exit(1)
	}
	defer func() {
		opsCtx, opsCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer opsCancel()
		_ = pki.ShutdownOps(opsCtx, opsSrv)
	}()

	// Infrastructure
	sessionCache := infracache.NewSessionCache(cfg.CacheTTL)
	kratosGateway := gateway.NewKratosGateway(cfg.KratosURL, cfg.KratosAdminURL, 5*time.Second)
	jwtIssuer := infratoken.NewJWTIssuer(infratoken.JWTConfig{
		PrivateKey: cfg.BackendTokenSigningKey,
		Issuer:     cfg.BackendTokenIssuer,
		Audience:   cfg.BackendTokenAudience,
		TTL:        cfg.BackendTokenTTL,
	})
	csrfGenerator := infratoken.NewHMACCSRFGenerator(cfg.CSRFSecret)

	// Usecases
	validateUC := usecase.NewValidateSession(kratosGateway, sessionCache, slog.Default())
	sessionUC := usecase.NewGetSession(kratosGateway, sessionCache, jwtIssuer, slog.Default())
	csrfUC := usecase.NewGenerateCSRF(kratosGateway, csrfGenerator, slog.Default())
	systemUserUC := usecase.NewGetSystemUser(kratosGateway, slog.Default())
	invalidateUC := usecase.NewInvalidateSession(sessionCache, slog.Default())
	introspectUC := usecase.NewIntrospectToken(jwtIssuer)

	// Handlers
	validateHandler := adapterhandler.NewValidateHandler(validateUC, jwtIssuer)
	sessionHandler := adapterhandler.NewSessionHandler(sessionUC, invalidateUC)
	csrfHandler := adapterhandler.NewCSRFHandler(csrfUC)
	healthHandler := adapterhandler.NewHealthHandler()
	internalHandler := adapterhandler.NewInternalHandler(systemUserUC, invalidateUC, introspectUC)

	// Setup Echo server
	e := echo.New()
	configureAuthHubEcho(ctx, e, cfg, otelCfg, appLog, authHubHandlers{
		validate: validateHandler,
		session:  sessionHandler,
		csrf:     csrfHandler,
		health:   healthHandler,
		internal: internalHandler,
	})
	// Names the env source for /internal bearer auth without logging its secret value (auth-hub Rule 2).
	slog.InfoContext(ctx, "internal_auth_enabled", "secret_source", "INTERNAL_AUTH_SECRET")

	// Start server with errgroup for graceful shutdown
	address := fmt.Sprintf(":%s", cfg.Port)

	// A04 — Optional frontend HTTPS listener (server-authenticated TLS, no
	// client cert required). When enabled, the plaintext :8888 listener is
	// restricted to /health only so that session cookies and backend JWTs
	// never travel unencrypted.
	var frontendTLSServer *http.Server
	frontendTLSEnabled := os.Getenv("FRONTEND_TLS_LISTEN") == "true"
	if frontendTLSEnabled {
		frontendTLSPort := os.Getenv("FRONTEND_TLS_PORT")
		if frontendTLSPort == "" {
			frontendTLSPort = "8443"
		}
		// Reuse the mTLS leaf cert/key for the frontend listener. The frontend
		// only verifies the server's identity (CA file on the SvelteKit side);
		// it does not present its own client certificate.
		certFile := os.Getenv("FRONTEND_TLS_CERT_FILE")
		if certFile == "" {
			certFile = os.Getenv("MTLS_CERT_FILE")
		}
		keyFile := os.Getenv("FRONTEND_TLS_KEY_FILE")
		if keyFile == "" {
			keyFile = os.Getenv("MTLS_KEY_FILE")
		}

		frontendTLSCfg, err := tlsutil.LoadServerOnlyConfig(certFile, keyFile)
		if err != nil {
			slog.ErrorContext(ctx, "frontend TLS listener config failed, aborting startup (fail-closed)", "error", err)
			os.Exit(1)
		}

		frontendTLSServer = tlsutil.NewMTLSHTTPServer(":"+frontendTLSPort, frontendTLSCfg, e)
		slog.InfoContext(ctx, "frontend_tls_listener_enabled",
			"port", frontendTLSPort,
			"client_auth", "none",
			"cert_source", certFile,
			"surfaces", "/session,/session/invalidate,/csrf,/validate,/health")

	} else {
		devPlaintextAllowed := os.Getenv("AUTH_HUB_DEV_PLAINTEXT") == "true"
		if !devPlaintextAllowed {
			slog.ErrorContext(ctx, "frontend TLS listener is disabled: production requires FRONTEND_TLS_LISTEN=true (set AUTH_HUB_DEV_PLAINTEXT=true to explicitly permit insecure dev mode)")
			os.Exit(1)
		}
		slog.WarnContext(ctx, "auth_hub_dev_plaintext_enabled",
			"tls", false,
			"business_routes", "plaintext",
			"warning", "explicit dev mode: do not use in production")
	}

	// Restrict the plaintext listener to /health only. Business routes
	// must use the HTTPS frontend listener.
	if os.Getenv("AUTH_HUB_DEV_PLAINTEXT") != "true" || frontendTLSEnabled {
		slog.InfoContext(ctx, "plaintext_listener_restricted",
			"allowed", "/health",
			"reason", "A04: business endpoints require HTTPS")
	}

	slog.InfoContext(ctx, "starting auth-hub server", "address", address,
		"frontend_tls_enabled", frontendTLSEnabled)

	g, gCtx := errgroup.WithContext(ctx)

	// Wrap the plaintext handler: ALWAYS PlaintextHealthOnly unless explicit dev opt-in
	devPlaintextAllowed := os.Getenv("AUTH_HUB_DEV_PLAINTEXT") == "true"
	plaintextHandler := buildPlaintextHandler(e, devPlaintextAllowed && !frontendTLSEnabled)

	plaintextServer := newPlaintextServer(address, plaintextHandler)

	g.Go(func() error {
		if err := plaintextServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})

	if frontendTLSServer != nil {
		g.Go(func() error {
			slog.InfoContext(ctx, "frontend HTTPS listener starting",
				"port", os.Getenv("FRONTEND_TLS_PORT"))
			if err := frontendTLSServer.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		})
	}

	// Optional mTLS HTTPS listener mirroring the Echo handler.
	// ClientAuth defaults to NoClientCert; enabled by MTLS_LISTEN=true.
	var mtlsServer *http.Server
	if os.Getenv("MTLS_LISTEN") == "true" {
		mtlsPort := os.Getenv("MTLS_PORT")
		if mtlsPort == "" {
			mtlsPort = "9443"
		}
		tlsCfg, err := tlsutil.LoadServerConfig(
			os.Getenv("MTLS_CERT_FILE"),
			os.Getenv("MTLS_KEY_FILE"),
			os.Getenv("MTLS_CA_FILE"),
			append(tlsutil.OptionsFromEnv(), tlsutil.WithClientAuth(tls.RequireAndVerifyClientCert))...,
		)
		if err != nil {
			slog.ErrorContext(ctx, "mTLS listener config failed, aborting startup (fail-closed)", "error", err)
			os.Exit(1)
		}
		// Surface the effective client-auth mode loudly. ClientAuth defaults to
		// NoClientCert unless MTLS_CLIENT_AUTH=require_and_verify, so a listener
		// named "mTLS" can silently accept unauthenticated peers. This log makes
		// that state observable at startup (CLAUDE.md rule 9 / auth-hub Rule 4);
		// enforcing fail-closed by default is deliberately NOT done here because
		// it would break dev compose defaults.
		clientAuthMode := tlsCfg.ClientAuth
		if tlsutil.ClientAuthEnforced(clientAuthMode) {
			slog.InfoContext(ctx, "mTLS client-auth enforced",
				"client_auth_mode", tlsutil.ClientAuthLabel(clientAuthMode),
				"allowed_peers_source", "MTLS_ALLOWED_PEERS")
		} else {
			slog.WarnContext(ctx, "mTLS listener is NOT verifying client certificates",
				"client_auth_mode", tlsutil.ClientAuthLabel(clientAuthMode),
				"remediation", "set MTLS_CLIENT_AUTH=require_and_verify to enforce client-cert auth")
		}
		{
			mtlsServer = tlsutil.NewMTLSHTTPServer(":"+mtlsPort, tlsCfg, e)
			g.Go(func() error {
				slog.InfoContext(ctx, "mTLS HTTPS listener starting", "port", mtlsPort)
				if err := mtlsServer.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
					return err
				}
				return nil
			})
		}
	}

	g.Go(func() error {
		<-gCtx.Done()
		slog.Info("shutting down server...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if frontendTLSServer != nil {
			_ = frontendTLSServer.Shutdown(shutdownCtx)
		}
		if mtlsServer != nil {
			_ = mtlsServer.Shutdown(shutdownCtx)
		}
		return plaintextServer.Shutdown(shutdownCtx)
	})

	g.Go(func() error {
		<-gCtx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return otelShutdown(shutdownCtx)
	})

	if err := g.Wait(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("shutdown error", "error", err)
		os.Exit(1)
	}

	slog.Info("server exited properly")
}

// runHealthcheck performs a health check against the local server.
func runHealthcheck() error {
	portStr := os.Getenv("PORT")
	if portStr == "" {
		portStr = "8888"
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum < 1 || portNum > 65535 {
		return fmt.Errorf("invalid PORT %q", portStr)
	}

	healthURL := fmt.Sprintf("http://127.0.0.1:%d/health", portNum)
	// #nosec G704 -- PORT is operator-configured and validated as integer 1..65535 targeting 127.0.0.1
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, healthURL, nil)
	if err != nil {
		return fmt.Errorf("build request failed: %w", err)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	// #nosec G704 -- request URL targets 127.0.0.1 with validated TCP port 1..65535
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health endpoint returned status: %d", resp.StatusCode)
	}
	return nil
}
