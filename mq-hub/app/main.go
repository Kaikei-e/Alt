// Package main is the entry point for mq-hub service.
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/otelconnect"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"mq-hub/config"
	"mq-hub/connect/v1/mqhub"
	"mq-hub/domain"
	"mq-hub/driver"
	"mq-hub/gateway"
	mqhubv1connect "mq-hub/gen/proto/services/mqhub/v1/mqhubv1connect"
	"mq-hub/internal/httpserver"
	"mq-hub/internal/pki"
	"mq-hub/middleware"
	"mq-hub/port"
	"mq-hub/tlsutil"
	"mq-hub/usecase"
	"mq-hub/utils/logger"
	otelutil "mq-hub/utils/otel"
)

func main() {
	if err := run(); err != nil {
		slog.Error("mq-hub exited with error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx := context.Background()

	// Initialize logger with TraceContextHandler for trace_id/span_id propagation
	logger.Init()

	// Load configuration
	cfg, err := config.NewConfig()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	if cfg.OTel.Enabled {
		otelShutdown, err := otelutil.InitProvider(ctx, cfg.OTel)
		if err != nil {
			return fmt.Errorf("init otel provider: %w", err)
		}
		defer func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := otelShutdown(shutdownCtx); err != nil {
				slog.WarnContext(ctx, "failed to shutdown otel provider", "error", err)
			}
		}()

		logger.InitWithOTel(true)
		slog.InfoContext(ctx, "otel_enabled",
			"service", cfg.OTel.ServiceName,
			"endpoint", cfg.OTel.OTLPEndpoint,
		)
	} else {
		slog.InfoContext(ctx, "otel_disabled",
			"reason", "OTEL_ENABLED=false",
		)
	}

	// Must run before LoadServerConfig so fresh volumes have cert files.
	pkiHandle, err := pki.Start(ctx, slog.Default(), "mq-hub")
	if err != nil {
		slog.ErrorContext(ctx, "pki enrollment failed", "error_type", pki.LogSafeError(err))
		return fmt.Errorf("pki enrollment: %w", err)
	}
	defer pkiHandle.Stop()

	opsSrv, err := pki.ListenOps(ctx, slog.Default(), "mq-hub", pkiHandle.MetricsHandler())
	if err != nil {
		return fmt.Errorf("pki ops listener: %w", err)
	}
	defer func() {
		opsCtx, opsCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer opsCancel()
		if shutdownErr := pki.ShutdownOps(opsCtx, opsSrv); shutdownErr != nil {
			slog.WarnContext(ctx, "failed to shut down PKI ops listener", "error", shutdownErr)
		}
	}()

	// Initialize Redis driver with connection pool
	redisDriver, err := driver.NewRedisDriverWithURLAndOptions(cfg.RedisURL, &driver.RedisDriverOptions{
		PoolSize:     cfg.RedisPoolSize,
		StreamMaxLen: cfg.StreamMaxLen,
		Password:     cfg.RedisPassword,
	})
	if err != nil {
		return fmt.Errorf("connect to Redis: %w", err)
	}
	defer func() {
		if err := redisDriver.Close(); err != nil {
			slog.WarnContext(ctx, "failed to close Redis driver", "error", err)
		}
	}()

	// go-redis connects lazily, so a successful constructor call above does
	// not mean Redis is actually reachable. Ping now so a dead Redis fails
	// startup instead of the service reporting healthy with no working backend.
	if err := redisDriver.Ping(ctx); err != nil {
		return fmt.Errorf("ping Redis: %w", err)
	}

	// Initialize gateway
	streamGateway := gateway.NewStreamGateway(redisDriver)

	// Trimming carried on XADD cannot run once Redis is at maxmemory, because
	// XADD itself is rejected — so the streams this service owns had no way back
	// under their cap without an operator. This pass uses XTRIM, which is not
	// denyoom, and runs on its own timer.
	trimCtx, stopTrim := context.WithCancel(ctx)
	defer stopTrim()
	startStreamTrimLoop(trimCtx, streamGateway, cfg)

	// Temporary request-reply streams are deleted by GenerateTagsForArticle, but
	// a worker's late reply can XADD-recreate one without a TTL, and the trim
	// loop above only covers the fixed AllStreamKeys(). This sweep re-applies a
	// bounded TTL to any such leaked key so it cannot live forever.
	startReplyStreamSweepLoop(trimCtx, streamGateway, cfg)

	// Must run before serving /metrics so DLQ gauges are seeded on startup.
	startDLQObserverLoop(trimCtx, streamGateway, cfg)

	// Initialize usecases with batch size limit
	publishUsecase := usecase.NewPublishUsecaseWithOptions(streamGateway, &usecase.PublishUsecaseOptions{
		MaxBatchSize: cfg.MaxBatchSize,
	})
	generateTagsUsecase := usecase.NewGenerateTagsUsecase(streamGateway)

	// Initialize handler with tag generation support
	handler := mqhub.NewHandlerWithGenerateTags(publishUsecase, generateTagsUsecase)

	// Create HTTP mux
	mux := http.NewServeMux()

	// Health check endpoint for non-RPC clients
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		health := publishUsecase.HealthCheck(r.Context())

		// RedisStatus carries err.Error() when unhealthy (see HealthCheck),
		// so it must go through a JSON encoder rather than string
		// concatenation — a quote in the error text would otherwise break
		// the response body and leak internal error detail to the client.
		body := struct {
			Healthy       bool   `json:"healthy"`
			RedisStatus   string `json:"redis_status"`
			UptimeSeconds int64  `json:"uptime_seconds"`
		}{
			Healthy:       health.Healthy,
			UptimeSeconds: health.UptimeSeconds,
		}
		if health.Healthy {
			body.RedisStatus = "connected"
		} else {
			body.RedisStatus = "disconnected"
			slog.WarnContext(r.Context(), "health check failed", "redis_error", health.RedisStatus)
		}

		w.Header().Set("Content-Type", "application/json")
		if health.Healthy {
			w.WriteHeader(http.StatusOK)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		if err := json.NewEncoder(w).Encode(body); err != nil {
			slog.ErrorContext(r.Context(), "failed to encode health response", "error", err)
		}
	})

	// Prometheus metrics endpoint
	mux.Handle("/metrics", promhttp.Handler())

	// Bind mTLS before plaintext so a healthy /health guarantees mTLS is listening.
	serverErr := make(chan error, 2)

	tlsCfg, tlsErr := tlsutil.LoadServerConfig(
		cfg.MTLSCertFile,
		cfg.MTLSKeyFile,
		cfg.MTLSCAFile,
		tlsutil.WithClientAuth(tls.RequireAndVerifyClientCert),
		tlsutil.WithAllowedPeers(cfg.MTLSAllowedPeers...),
	)
	if tlsErr != nil {
		return fmt.Errorf("load mTLS server config: %w", tlsErr)
	}

	otelInterceptor, err := otelconnect.NewInterceptor()
	if err != nil {
		return fmt.Errorf("create otelconnect interceptor: %w", err)
	}
	mtlsMux := http.NewServeMux()
	mtlsPath, mtlsConnectHandler := mqhubv1connect.NewMQHubServiceHandler(handler,
		connect.WithReadMaxBytes(4*1024*1024),
		connect.WithInterceptors(otelInterceptor, loggingInterceptor()),
	)
	mtlsMux.Handle(mtlsPath, mtlsConnectHandler)

	mtlsHandler := middleware.RequirePeerIdentity(
		cfg.MTLSAllowedPeers,
		middleware.RequirePeerProcedure(nil, mtlsMux),
	)

	mtlsAddr := fmt.Sprintf(":%d", cfg.MTLSPort)
	mtlsSrv := newMTLSHTTPServer(mtlsAddr, tlsCfg, mtlsHandler)
	mtlsLn, listenErr := (&net.ListenConfig{}).Listen(ctx, "tcp", mtlsAddr)
	if listenErr != nil {
		return fmt.Errorf("listen mTLS %s: %w", mtlsAddr, listenErr)
	}

	go func() {
		slog.InfoContext(ctx, "mtls_listener_enabled",
			"addr", mtlsLn.Addr().String(),
			"allowed_peers", cfg.MTLSAllowedPeers,
		)
		if serveErr := mtlsSrv.ServeTLS(mtlsLn, "", ""); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			serverErr <- fmt.Errorf("mTLS server: %w", serveErr)
		}
	}()

	addr := fmt.Sprintf(":%d", cfg.ConnectPort)
	srv := newHTTPServer(addr, mux)
	plainLn, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		_ = mtlsSrv.Close()
		return fmt.Errorf("listen plaintext %s: %w", addr, err)
	}

	go func() {
		slog.InfoContext(ctx, "starting mq-hub server", "addr", plainLn.Addr().String())
		if serveErr := srv.Serve(plainLn); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			serverErr <- fmt.Errorf("plaintext server: %w", serveErr)
		}
	}()

	// Graceful shutdown on SIGTERM/SIGINT
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)

	select {
	case sig := <-sigCh:
		slog.InfoContext(ctx, "received shutdown signal", "signal", sig.String())
	case err := <-serverErr:
		return fmt.Errorf("server failed to start: %w", err)
	}

	// Create shutdown context with timeout
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	slog.InfoContext(ctx, "shutting down server gracefully")
	var shutdownErr error
	if err := mtlsSrv.Shutdown(shutdownCtx); err != nil {
		shutdownErr = errors.Join(shutdownErr, fmt.Errorf("mTLS server shutdown: %w", err))
	}
	if err := srv.Shutdown(shutdownCtx); err != nil {
		shutdownErr = errors.Join(shutdownErr, fmt.Errorf("plaintext server shutdown: %w", err))
	}
	if shutdownErr != nil {
		return fmt.Errorf("server shutdown failed: %w", shutdownErr)
	}

	slog.InfoContext(ctx, "server shutdown complete")
	return nil
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return httpserver.New(httpserver.Config{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// WriteTimeout covers handler execution through response write, so it must exceed the max tag-generation wait.
		WriteTimeout:   time.Duration(usecase.MaxTagGenerationTimeoutMs)*time.Millisecond + 10*time.Second,
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 1 << 20,
	})
}

func newMTLSHTTPServer(addr string, tlsCfg *tls.Config, handler http.Handler) *http.Server {
	srv := tlsutil.NewMTLSHTTPServer(addr, tlsCfg, handler)
	// GenerateTagsForArticle blocks up to MaxTagGenerationTimeoutMs waiting on the worker reply stream.
	srv.WriteTimeout = time.Duration(usecase.MaxTagGenerationTimeoutMs)*time.Millisecond + 10*time.Second
	return srv
}

// startStreamTrimLoop runs the stream-length backstop until ctx is cancelled.
//
// A zero StreamHardMaxLen disables it — an explicit, logged choice rather than
// something inferred from an unset variable.
func startStreamTrimLoop(ctx context.Context, trimmer port.StreamTrimmer, cfg *config.Config) {
	if cfg.StreamHardMaxLen <= 0 {
		slog.WarnContext(ctx, "stream_trim_disabled",
			"reason", "STREAM_HARD_MAX_LEN is not positive; stream length is bounded only by XADD-time trimming, which stops working at maxmemory",
		)
		return
	}

	slog.InfoContext(ctx, "stream_trim_enabled",
		"hard_max_len", cfg.StreamHardMaxLen,
		"interval", cfg.StreamTrimInterval.String(),
	)

	uc := usecase.NewTrimStreamsUsecase(trimmer, cfg.StreamHardMaxLen)
	go func() {
		ticker := time.NewTicker(cfg.StreamTrimInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				slog.InfoContext(ctx, "stream_trim_loop_stopped")
				return
			case <-ticker.C:
				report, err := uc.Execute(ctx)
				if err != nil {
					slog.ErrorContext(ctx, "stream_trim_failed", "error", err, "deleted", report.Deleted)
				}
				if report.Deleted > 0 {
					// Reaching the hard cap means the publish-time trim did not
					// keep up. Worth alerting on, not just recording.
					slog.WarnContext(ctx, "stream_trim_backstop_fired",
						"deleted", report.Deleted,
						"per_stream", report.PerStream,
						"hard_max_len", cfg.StreamHardMaxLen,
					)
				}
			}
		}
	}()
}

// startReplyStreamSweepLoop runs the reply-stream safety-net sweep until ctx is
// cancelled. It shares the trim loop's cadence (StreamTrimInterval).
//
// Disabling it is an explicit, logged choice (REPLY_STREAM_SWEEP_ENABLED=false),
// never inferred from an unset variable.
func startReplyStreamSweepLoop(ctx context.Context, sweeper port.ReplyStreamSweeper, cfg *config.Config) {
	if !cfg.ReplyStreamSweepEnabled {
		slog.WarnContext(ctx, "reply_stream_sweep_disabled",
			"reason", "REPLY_STREAM_SWEEP_ENABLED=false; a late worker reply that recreates a reply stream without a TTL will not be reaped",
		)
		return
	}

	slog.InfoContext(ctx, "reply_stream_sweep_enabled",
		"interval", cfg.StreamTrimInterval.String(),
		"prefix", usecase.ReplyStreamPrefix,
	)

	uc := usecase.NewSweepReplyStreamsUsecase(sweeper)
	go func() {
		ticker := time.NewTicker(cfg.StreamTrimInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				slog.InfoContext(ctx, "reply_stream_sweep_loop_stopped")
				return
			case <-ticker.C:
				report, err := uc.Execute(ctx)
				if err != nil {
					slog.ErrorContext(ctx, "reply_stream_sweep_failed", "error", err, "bounded", report.Bounded)
				}
				if report.Bounded > 0 {
					// A leaked reply stream means GenerateTagsForArticle's own
					// cleanup was outrun by a late reply. Worth surfacing.
					slog.WarnContext(ctx, "reply_stream_sweep_bounded_leaked_streams",
						"bounded", report.Bounded,
					)
				}
			}
		}
	}()
}

// Deliberately ungated by StreamHardMaxLen so disabling trim never blinds DLQ visibility.
func startDLQObserverLoop(ctx context.Context, reader interface {
	port.StreamLengthReader
	port.StreamInfoReader
}, cfg *config.Config,
) {
	slog.InfoContext(ctx, "dlq_observer_enabled",
		"interval", cfg.StreamTrimInterval.String(),
		"streams", domain.DLQStreamKeys(),
	)

	dlqs := usecase.NewObserveDLQUsecase(reader)
	live := usecase.NewObserveStreamsUsecase(reader)
	observe := func() {
		if err := live.Execute(ctx); err != nil {
			slog.ErrorContext(ctx, "stream_observe_failed", "error", err)
		}
		report, err := dlqs.Execute(ctx)
		if err != nil {
			slog.ErrorContext(ctx, "dlq_observe_failed", "error", err, "per_stream", report.PerStream)
		}
	}

	observe()

	go func() {
		ticker := time.NewTicker(cfg.StreamTrimInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				slog.InfoContext(ctx, "dlq_observer_loop_stopped")
				return
			case <-ticker.C:
				observe()
			}
		}
	}()
}

// loggingInterceptor creates a Connect interceptor for logging.
func loggingInterceptor() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			slog.InfoContext(ctx, "request received",
				"procedure", req.Spec().Procedure,
				"peer", req.Peer().Addr,
			)

			resp, err := next(ctx, req)

			if err != nil {
				slog.ErrorContext(ctx, "request failed",
					"procedure", req.Spec().Procedure,
					"error", err,
				)
			} else {
				slog.InfoContext(ctx, "request completed",
					"procedure", req.Spec().Procedure,
				)
			}

			return resp, err
		}
	}
}
