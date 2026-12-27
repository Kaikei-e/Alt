package bootstrap

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"search-indexer/config"
	"search-indexer/consumer"
	"search-indexer/driver"
	"search-indexer/driver/recap_api"
	"search-indexer/gateway"
	"search-indexer/internal/pki"
	"search-indexer/logger"
	"search-indexer/tlsutil"
	"search-indexer/tokenize"
	"search-indexer/usecase"
	appOtel "search-indexer/utils/otel"

	"github.com/cenkalti/backoff/v7"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// App holds all components of the search-indexer service.
type App struct {
	httpServer    *http.Server
	connectServer *http.Server
	mtlsServer    *http.Server
	redisConsumer *consumer.Consumer
	eventHandler  *consumer.IndexEventHandler
	otelShutdown  appOtel.ShutdownFunc
	bgWG          sync.WaitGroup
}

// Run initializes all components and starts the service.
// It blocks until ctx is cancelled, then performs graceful shutdown.
func Run(ctx context.Context) error {
	// ── OpenTelemetry ──
	otelCfg, err := appOtel.ConfigFromEnv()
	if err != nil {
		slog.Error("Failed to parse OpenTelemetry configuration", "error", err)
		return fmt.Errorf("failed to parse OpenTelemetry configuration: %w", err)
	}
	otelShutdown, err := appOtel.InitProvider(ctx, otelCfg)
	if err != nil {
		slog.Error("Failed to initialize OpenTelemetry", "error", err)
		return fmt.Errorf("failed to initialize OpenTelemetry: %w", err)
	}

	// ── Logger ──
	logger.InitWithOTel(otelCfg.Enabled)
	logger.Logger.Info("Starting search-indexer",
		"service", otelCfg.ServiceName,
		"otel_enabled", otelCfg.Enabled,
	)

	pkiHandle, err := pki.Start(ctx, logger.Logger, "search-indexer")
	if err != nil {
		logger.Logger.Error("pki enrollment failed", "error_type", pki.LogSafeError(err))
		return fmt.Errorf("pki enrollment: %w", err)
	}
	if pkiHandle != nil {
		defer pkiHandle.Stop()
	}
	var pkiGatherer prometheus.Gatherer
	if pkiHandle != nil {
		pkiGatherer = pkiHandle.Gatherer()
	}
	opsSrv, err := pki.ListenOps(ctx, logger.Logger, "search-indexer", opsMetricsHandler(pkiGatherer))
	if err != nil {
		logger.Logger.Error("pki ops listener failed", "error", err)
		return fmt.Errorf("pki ops listener: %w", err)
	}
	defer func() {
		opsCtx, opsCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer opsCancel()
		_ = pki.ShutdownOps(opsCtx, opsSrv)
	}()

	// ── Tokenizer ──
	// Fail-fast: a nil tokenizer silently injected into the usecase used to
	// panic on the first Japanese tag deep inside kagome, which
	// runIndexLoop's recover caught and (before this fix) returned from --
	// permanently halting indexing while health stayed green (CLAUDE.md
	// rule 8). Treat init failure as a startup error instead.
	tokenizer, err := tokenize.InitTokenizer()
	if err != nil {
		logger.Logger.Error("Failed to initialize tokenizer", "err", err)
		return fmt.Errorf("tokenizer init: %w", err)
	}

	// ── Load config ──
	appCfg, err := config.Load()
	if err != nil {
		logger.Logger.Error("Failed to load config", "err", err)
		return err
	}

	// ── Drivers (infrastructure layer) ──
	articleDriver, err := initArticleDriver(appCfg)
	if err != nil {
		logger.Logger.Error("Failed to initialize article driver", "err", err)
		return err
	}

	msClient, searchOnlyClient, err := initMeilisearchClients(ctx)
	if err != nil {
		logger.Logger.Error("Failed to initialize Meilisearch", "err", err)
		return err
	}
	searchDriver := driver.NewMeilisearchDriverWithClients(msClient, searchOnlyClient, "articles").
		WithHybrid(&driver.HybridConfig{
			Embedder:         config.MeiliHybridEmbedder,
			SemanticRatio:    config.MeiliHybridSemanticRatio,
			MinSemanticScore: config.MeiliHybridMinSemanticScore,
		}).
		WithCache(config.MeiliSearchCacheSize, config.MeiliSearchCacheTTL)

	// ── Gateways (anti-corruption layer) ──
	authHubDriver, err := driver.NewAuthHubDriver(appCfg.BackendAPI.UserJWTIntrospectionURL)
	if err != nil {
		return fmt.Errorf("failed to create auth hub driver: %w", err)
	}
	authHubGateway := gateway.NewAuthHubGateway(authHubDriver)
	authUsecase := usecase.NewAuthUsecase(authHubGateway)

	articleRepo := gateway.NewArticleRepositoryGateway(articleDriver)
	searchEngine := gateway.NewSearchEngineGateway(searchDriver)

	if err := searchEngine.EnsureIndex(ctx); err != nil {
		logger.Logger.Error("Failed to ensure search index", "err", err)
		return err
	}

	// Declare the embedder hybrid search runs on. Failing here is fatal on
	// purpose: every search request names this embedder, so a stale or absent
	// definition breaks queries outright rather than degrading them.
	if config.MeiliHybridEmbedder != "" {
		embedderSettings := driver.NewEmbedderSettingsDriver(
			os.Getenv("MEILISEARCH_HOST"),
			appCfg.Meilisearch.APIKey,
			"articles",
			config.MeiliTimeout,
		)
		if err := ensureEmbedderSettings(ctx, embedderSettings, config.MeiliHybridEmbedder, desiredEmbedder(appCfg)); err != nil {
			logger.Logger.Error("Failed to ensure embedder settings", "err", err)
			return err
		}
	} else {
		logger.Logger.Info("Hybrid search disabled (MEILI_HYBRID_EMBEDDER empty); embedder settings left unmanaged")
	}

	// ── Recap drivers & gateways ──
	var indexRecapsUsecase *usecase.IndexRecapsUsecase
	var searchRecapsUsecase *usecase.SearchRecapsUsecase

	recapWorkerURL := strings.TrimSpace(config.RecapWorkerURL)
	if recapWorkerURL == "" {
		return fmt.Errorf("RECAP_WORKER_URL is required: set a URL or RECAP_WORKER_URL=disabled")
	}
	if strings.EqualFold(recapWorkerURL, "disabled") {
		logger.Logger.Info("Recap indexing disabled (RECAP_WORKER_URL=disabled)")
	} else {
		recapHTTPClient, err := buildRecapWorkerHTTPClient()
		if err != nil {
			logger.Logger.Error("Failed to build recap-worker mTLS client", "err", err)
			return err
		}
		recapClient := recap_api.NewClientWithHTTPClient(recapWorkerURL, recapHTTPClient)
		recapDriver := driver.NewMeilisearchRecapDriver(msClient)
		recapRepo := gateway.NewRecapRepositoryGateway(recapClient)
		recapSearchEngine := gateway.NewRecapSearchEngineGateway(recapDriver)

		if err := recapSearchEngine.EnsureRecapIndex(ctx); err != nil {
			logger.Logger.Error("Failed to ensure recap search index", "err", err)
			return fmt.Errorf("ensure recap search index: %w", err)
		}
		indexRecapsUsecase = usecase.NewIndexRecapsUsecase(recapRepo, recapSearchEngine)
		searchRecapsUsecase = usecase.NewSearchRecapsUsecase(recapSearchEngine)
		logger.Logger.Info("Recap indexing enabled", "recap_worker_url", recapWorkerURL)
	}

	// ── Use cases (application layer) ──
	indexUsecase := usecase.NewIndexArticlesUsecase(articleRepo, searchEngine, tokenizer)
	searchByUserUsecase := usecase.NewSearchByUserUsecase(searchEngine)

	// ── Redis Streams Consumer (config & construction) ──
	var redisConsumer *consumer.Consumer
	var eventHandler *consumer.IndexEventHandler
	consumerCfg, err := consumer.ConfigFromEnv()
	if err != nil {
		logger.Logger.Error("Failed to load Redis Streams consumer config", "err", err)
		return fmt.Errorf("load redis streams consumer config: %w", err)
	}
	if consumerCfg.Enabled {
		eventHandler = consumer.NewIndexEventHandler(indexUsecase, logger.Logger)
		redisConsumer, err = consumer.NewConsumer(consumerCfg, eventHandler, logger.Logger)
		if err != nil {
			logger.Logger.Error("Failed to create Redis Streams consumer", "err", err)
			return fmt.Errorf("create redis streams consumer: %w", err)
		}
	}

	// Plaintext :9301 is retired per C01. Connect-RPC is served exclusively
	// over mTLS on :9443 via newMTLSMuxHandler.
	var mtlsPort string
	var tlsCfg *tls.Config
	if os.Getenv("MTLS_LISTEN") == "true" {
		mtlsPort = os.Getenv("MTLS_PORT")
		if mtlsPort == "" {
			mtlsPort = "9443"
		}
		// Loud, unconditional record of the effective peer-authentication mode
		// for the mTLS listener (MTLS-1). tlsutil.OptionsFromEnv only enforces
		// client certificates when MTLS_CLIENT_AUTH=require_and_verify; any other
		// value (unset, typo, "verify_if_given") silently leaves the listener at
		// tls.NoClientCert, i.e. accepting anonymous peers. Making the effective
		// mode explicit at startup turns that silent posture into an observable
		// one. Fail-closed enforcement is intentionally NOT done here -- it would
		// break the plaintext-migration window and dev compose defaults.
		clientAuthEnv := os.Getenv("MTLS_CLIENT_AUTH")
		if strings.EqualFold(clientAuthEnv, "require_and_verify") {
			logger.Logger.Info("mtls client-auth ENABLED",
				"mode", "require_and_verify",
				"allowed_peers", os.Getenv("MTLS_ALLOWED_PEERS"),
			)
		} else {
			logger.Logger.Warn("mtls client-auth DISABLED: listener accepts anonymous peers (peer identity NOT enforced)",
				"MTLS_CLIENT_AUTH", clientAuthEnv,
				"expected_to_enable", "require_and_verify",
			)
		}

		var tlsErr error
		tlsCfg, tlsErr = tlsutil.LoadServerConfig(
			os.Getenv("MTLS_CERT_FILE"),
			os.Getenv("MTLS_KEY_FILE"),
			os.Getenv("MTLS_CA_FILE"),
			tlsutil.OptionsFromEnv()...,
		)
		if tlsErr != nil {
			return fmt.Errorf("mTLS listener config (fail-closed): %w", tlsErr)
		}
	}

	if consumerCfg.Enabled {
		// CONSUMER_ENABLED=true is an explicit request for event-driven
		// indexing; if it can't start, fail startup instead of silently
		// falling back to the 5-minute polling loop (a quiet search-latency
		// regression that healthchecks would not catch, CLAUDE.md rule 8).
		if err := redisConsumer.Start(ctx); err != nil {
			logger.Logger.Error("Failed to start Redis Streams consumer", "err", err)
			return fmt.Errorf("start redis streams consumer: %w", err)
		}
		logger.Logger.Info("Redis Streams consumer started",
			"stream", consumerCfg.StreamKey,
			"group", consumerCfg.GroupName,
		)
	} else {
		logger.Logger.Info("Redis Streams consumer disabled")
	}

	// ── Servers ──
	app := &App{
		httpServer:    newHTTPServer(searchByUserUsecase, otelCfg, appCfg.RateLimit, searchDriver.Ping),
		connectServer: newConnectServer(searchByUserUsecase, searchRecapsUsecase, authUsecase, appCfg.RateLimit),
		redisConsumer: redisConsumer,
		eventHandler:  eventHandler,
		otelShutdown:  otelShutdown,
	}

	// Periodically probe Search so Meilisearch keeps the embedding model in
	// Ollama's resident set. A single startup-only probe is not enough:
	// gemma4 (chat/RAG) and the embedding model were observed to exclusively
	// swap GPU residency, so the embedder goes cold again within minutes
	// regardless of OLLAMA_KEEP_ALIVE. Goroutine so a stalled embedder cannot
	// delay service start or block the loop.
	app.bgWG.Add(1)
	go func() {
		defer app.bgWG.Done()
		runWarmupLoop(ctx, searchEngine, config.WarmupInterval)
	}()

	// Periodically prune finished Meilisearch tasks so registerBatchSynonyms's
	// full-replace settings PUTs never again fill the task database and wedge
	// all writes (2026-07-22 incident: search-indexer/CLAUDE.md known failure
	// patterns).
	app.bgWG.Add(1)
	go func() {
		defer app.bgWG.Done()
		runTaskPruneLoop(ctx, searchEngine, config.TaskPruneInterval, config.TaskRetention)
	}()

	// ── Batch indexer (polling fallback) ──
	app.bgWG.Add(1)
	go func() {
		defer app.bgWG.Done()
		runIndexLoop(ctx, indexUsecase)
	}()

	// Periodically PUT the accumulated synonyms union instead of once per
	// indexed batch, bounding how often Meilisearch's task history grows
	// from a settingsUpdate task (PM-2026-047 action item #2).
	app.bgWG.Add(1)
	go func() {
		defer app.bgWG.Done()
		runSynonymsFlushLoop(ctx, indexUsecase, config.SynonymsFlushInterval)
	}()

	// ── Recap indexer ──
	if indexRecapsUsecase != nil {
		app.bgWG.Add(1)
		go func() {
			defer app.bgWG.Done()
			runRecapIndexLoop(ctx, indexRecapsUsecase)
		}()
	}

	app.bgWG.Add(1)
	go func() {
		defer app.bgWG.Done()
		logger.Logger.Info("http listen", "addr", config.HTTPAddr)
		if err := app.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Logger.Error("http", "err", err)
		}
	}()

	if tlsCfg != nil {
		// :9443 serves REST + Connect-RPC with peer-identity
		// enforcement. Plain :9300 is health-only; :9301 is retired.
		mtlsHandler := newMTLSMuxHandler(
			authUsecase,
			searchByUserUsecase,
			app.connectServer.Handler,
			otelCfg,
			appCfg.RateLimit,
			searchDriver.Ping,
		)
		app.mtlsServer = tlsutil.NewMTLSHTTPServer(":"+mtlsPort, tlsCfg, mtlsHandler)
		app.bgWG.Add(1)
		go func() {
			defer app.bgWG.Done()
			logger.Logger.Info("mtls listen (REST + Connect-RPC, peer-identity gated)", "port", mtlsPort)
			if err := app.mtlsServer.ListenAndServeTLS("", ""); err != nil && err != http.ErrServerClosed {
				logger.Logger.Error("mtls", "err", err)
			}
		}()
	}

	// ── Wait for shutdown signal ──
	<-ctx.Done()
	app.shutdown()
	return nil
}

// shutdown performs graceful shutdown of all components.
//
// The Redis consumer's intake (XREADGROUP/XAUTOCLAIM loops) is halted
// before the event handler flushes, and the handler flushes (and ACKs)
// before the consumer's Redis client is closed. Reversing this order was
// the HIGH finding here: eventHandler.Stop() was never called at all, so up
// to ~2s of buffered, already-ACKed events were silently dropped on every
// restart. See .claude/rules/event-stream-consumer.md shutdown ordering.
//
// Between StopIntake and eventHandler.Stop, WaitForLoopsExit blocks until
// consumeLoop/reclaimLoop have actually returned. StopIntake only closes
// the shutdown signal channel -- it does not wait -- so without this step
// an in-flight processMessages() batch could still be calling HandleEvent
// (buffering an article ID) concurrently with the flush that follows,
// silently dropping whatever it buffered after the flush already ran.
func (a *App) shutdown() {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := a.httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Logger.Error("http shutdown error", "err", err)
	}
	if err := a.connectServer.Shutdown(shutdownCtx); err != nil {
		logger.Logger.Error("connect-rpc shutdown error", "err", err)
	}
	if a.mtlsServer != nil {
		if err := a.mtlsServer.Shutdown(shutdownCtx); err != nil {
			logger.Logger.Error("mtls shutdown error", "err", err)
		}
	}

	if a.redisConsumer != nil {
		a.redisConsumer.StopIntake()
		a.redisConsumer.WaitForLoopsExit()
	}
	if a.eventHandler != nil {
		a.eventHandler.Stop()
	}
	if a.redisConsumer != nil {
		a.redisConsumer.Close()
	}

	a.bgWG.Wait()

	otelCtx, otelCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer otelCancel()
	if err := a.otelShutdown(otelCtx); err != nil {
		logger.Logger.Error("Failed to shutdown OpenTelemetry", "error", err)
	}
}

// newRetryBackoff creates an exponential backoff policy for index loop retries.
func newRetryBackoff() *backoff.ExponentialBackOff {
	bo := backoff.NewExponentialBackOff()
	bo.InitialInterval = 5 * time.Second
	bo.MaxInterval = 5 * time.Minute
	bo.Multiplier = 2
	return bo
}

// indexLoopRestartDelay bounds how quickly runIndexLoop restarts after an
// unrecovered panic, so a persistent bug doesn't spin the goroutine in a
// tight crash loop.
const indexLoopRestartDelay = 5 * time.Second

// safeExecuteBackfill guards ExecuteBackfill against panics -- e.g. a nil
// tokenizer reached through registerBatchSynonyms when a batch contains a
// Japanese tag -- converting them into a plain error. This lets the
// existing backoff-and-retry loop in runIndexLoop treat "panicked" exactly
// like any other transient failure instead of the panic unwinding the
// whole goroutine and permanently halting indexing while health stays
// green (CLAUDE.md rule 8).
func safeExecuteBackfill(ctx context.Context, uc *usecase.IndexArticlesUsecase, lastCreatedAt *time.Time, lastID string, batchSize int) (result *usecase.IndexResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			logPanic(ctx, "backfill panic", r)
			err = fmt.Errorf("recovered panic in backfill: %v", r)
		}
	}()
	return uc.ExecuteBackfill(ctx, lastCreatedAt, lastID, batchSize)
}

// safeExecuteIncremental mirrors safeExecuteBackfill for Phase 2.
func safeExecuteIncremental(ctx context.Context, uc *usecase.IndexArticlesUsecase, incrementalMark, lastCreatedAt *time.Time, lastID string, lastDeletedAt *time.Time, batchSize int) (result *usecase.IndexResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			logPanic(ctx, "incremental panic", r)
			err = fmt.Errorf("recovered panic in incremental indexing: %v", r)
		}
	}()
	return uc.ExecuteIncremental(ctx, incrementalMark, lastCreatedAt, lastID, lastDeletedAt, batchSize)
}

// safeIndexLateTags mirrors safeExecuteBackfill for the late-tag pass.
func safeIndexLateTags(ctx context.Context, uc *usecase.IndexArticlesUsecase, batchSize int) (indexed int, err error) {
	defer func() {
		if r := recover(); r != nil {
			logPanic(ctx, "late tags panic", r)
			err = fmt.Errorf("recovered panic in late tag indexing: %v", r)
		}
	}()
	return uc.IndexLateTags(ctx, batchSize)
}

// runIndexLoop runs the dual-phase indexing loop using clean architecture.
// Phase 1 (Backfill): Index all existing articles from latest to oldest.
// Phase 2 (Incremental): Poll for new articles, sync deletions, index late tags.
//
// Per-batch panics inside either phase are recovered close to the source by
// safeExecuteBackfill/safeExecuteIncremental and folded into the existing
// backoff-and-retry path above, which keeps lastCreatedAt/lastID progress
// intact. The recover below is a last-resort safety net for anything else:
// it restarts the loop instead of letting the goroutine exit, because the
// previous behavior -- log and return -- silently and permanently halted
// indexing while the service kept reporting healthy.
func runIndexLoop(ctx context.Context, indexUsecase *usecase.IndexArticlesUsecase) {
	defer func() {
		if r := recover(); r != nil {
			logPanic(ctx, "index loop panic, restarting", r)
			select {
			case <-ctx.Done():
				return
			case <-time.After(indexLoopRestartDelay):
			}
			go runIndexLoop(ctx, indexUsecase)
		}
	}()

	// Phase 1: Backfill
	var lastCreatedAt *time.Time
	var lastID string
	var incrementalMark *time.Time

	logger.Logger.Info("starting Phase 1: Backfill")

	mark, err := indexUsecase.GetIncrementalMark(ctx)
	if err != nil {
		logger.Logger.Error("failed to get incremental mark", "err", err)
		now := time.Now()
		incrementalMark = &now
		logger.Logger.Info("using current time as incremental mark fallback", "mark", incrementalMark)
	} else if mark == nil {
		now := time.Now()
		incrementalMark = &now
		logger.Logger.Info("no articles found, using current time as incremental mark", "mark", incrementalMark)
	} else {
		incrementalMark = mark
		logger.Logger.Info("incremental mark set", "mark", incrementalMark)
	}

	bo := newRetryBackoff()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		start := time.Now()
		result, err := safeExecuteBackfill(ctx, indexUsecase, lastCreatedAt, lastID, config.IndexBatchSize)
		if err != nil {
			recordError(ctx, "backfill")
			delay := bo.NextBackOff()
			logger.Logger.Error("backfill error, retrying", "err", err, "retry_in", delay)
			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return
			}
			continue
		}
		bo.Reset()
		recordBatch(ctx, "backfill", result.IndexedCount, result.DeletedCount, time.Since(start))

		if result.BackfillDone {
			logger.Logger.Info("Phase 1 complete: backfill done")
			break
		}

		if result.IndexedCount > 0 {
			logger.Logger.Info("backfill indexed", "count", result.IndexedCount)
		}
		lastCreatedAt = result.LastCreatedAt
		lastID = result.LastID
	}

	// Phase 2: Incremental
	logger.Logger.Info("starting Phase 2: Incremental")

	lastCreatedAt = nil
	lastID = ""
	var lastDeletedAt *time.Time

	bo.Reset()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		start := time.Now()
		result, err := safeExecuteIncremental(ctx, indexUsecase, incrementalMark, lastCreatedAt, lastID, lastDeletedAt, config.IndexBatchSize)
		if err != nil {
			recordError(ctx, "incremental")
			delay := bo.NextBackOff()
			logger.Logger.Error("incremental indexing error, retrying", "err", err, "retry_in", delay)
			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return
			}
			continue
		}
		bo.Reset()
		recordBatch(ctx, "incremental", result.IndexedCount, result.DeletedCount, time.Since(start))

		lastCreatedAt = result.LastCreatedAt
		lastID = result.LastID
		if result.IndexedCount > 0 {
			logger.Logger.Info("incremental indexed", "count", result.IndexedCount)
		}

		if result.DeletedCount > 0 {
			logger.Logger.Info("deleted from index", "count", result.DeletedCount)
			lastDeletedAt = result.LastDeletedAt
		}

		if result.IndexedCount == 0 && result.DeletedCount == 0 {
			logger.Logger.Info("no new articles or deletions")
		}

		start = time.Now()
		lateTagged, err := safeIndexLateTags(ctx, indexUsecase, config.IndexBatchSize)
		if err != nil {
			recordError(ctx, "late_tags")
			logger.Logger.Error("late tag indexing error, retrying next cycle", "err", err)
		}
		recordBatch(ctx, "late_tags", lateTagged, 0, time.Since(start))
		if lateTagged > 0 {
			logger.Logger.Info("late tags indexed", "count", lateTagged)
		}

		select {
		case <-time.After(config.IndexInterval):
		case <-ctx.Done():
			return
		}
	}
}

// recapBackfillMaxStalls bounds how many consecutive Phase-1 iterations may
// report HasMore=true without advancing the cursor before the loop gives up on
// backfill and hands off to the Phase-2 poller. See the stall handling in
// runRecapIndexLoop for why the cursor can legitimately fail to advance.
const recapBackfillMaxStalls = 10

// recapBackfillStallPause is the interruptible wait inserted between Phase-1
// iterations whose cursor did not advance, so a stalled backfill neither spins
// the CPU nor hammers recap-worker while the stall counter climbs. It is a var
// (not a const) only so tests can shrink it.
var recapBackfillStallPause = 500 * time.Millisecond

// safeExecuteRecap mirrors safeExecuteBackfill for both phases of the recap loop.
func safeExecuteRecap(ctx context.Context, execute func(context.Context, string, int) (*usecase.RecapIndexResult, error), since string) (result *usecase.RecapIndexResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			logPanic(ctx, "recap indexing panic", r)
			err = fmt.Errorf("recovered panic in recap indexing: %v", r)
		}
	}()
	return execute(ctx, since, config.RecapIndexBatchSize)
}

// runRecapIndexLoop runs dual-phase indexing for recap genres.
// Phase 1: Backfill all existing recap genres.
// Phase 2: Incremental polling for new recap genres.
func runRecapIndexLoop(ctx context.Context, indexRecapsUsecase *usecase.IndexRecapsUsecase) {
	defer func() {
		if r := recover(); r != nil {
			logPanic(ctx, "recap index loop panic", r)
		}
	}()

	// Phase 1: Backfill
	logger.Logger.Info("starting Recap Phase 1: Backfill")

	bo := newRetryBackoff()
	var lastSince string
	var stalls int
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		start := time.Now()
		result, err := safeExecuteRecap(ctx, indexRecapsUsecase.ExecuteBackfill, lastSince)
		if err != nil {
			recordError(ctx, "recap_backfill")
			delay := bo.NextBackOff()
			logger.Logger.Error("recap backfill error, retrying", "err", err, "retry_in", delay)
			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return
			}
			continue
		}
		bo.Reset()
		recordBatch(ctx, "recap_backfill", result.IndexedCount, 0, time.Since(start))

		prevSince := lastSince
		if result.LastSince != "" {
			lastSince = result.LastSince
		}

		if !result.HasMore {
			logger.Logger.Info("Recap Phase 1 complete: backfill done", "indexed_last_batch", result.IndexedCount)
			break
		}

		// HasMore is true but the cursor did not advance. ExecuteBackfill
		// deliberately keeps `since` AT the batch's max ExecutedAt when the page
		// was truncated (see usecase.nextRecapCursor) so a tie group split across
		// pages is not silently dropped -- recap-worker's indexable endpoint
		// orders by kicked_at with no secondary tiebreaker. But when a single
		// recap job emits more genres than RECAP_INDEX_BATCH_SIZE, every fetch
		// re-serves that identical boundary batch forever and the cursor can
		// never move. Without a guard this success path spins with no wait,
		// pinning a CPU and hammering recap-worker. Count consecutive no-progress
		// iterations, pause between them so the loop cannot hot-spin, and abort
		// Phase 1 for the periodic Phase 2 poller once the run exceeds the limit.
		if lastSince == prevSince {
			stalls++
			if stalls >= recapBackfillMaxStalls {
				logger.Logger.Error("Recap Phase 1 aborted: backfill cursor stalled with HasMore=true; a tie group likely exceeds RECAP_INDEX_BATCH_SIZE -- advancing to Phase 2",
					"since", lastSince,
					"consecutive_stalls", stalls,
					"batch_size", config.RecapIndexBatchSize,
				)
				break
			}
			select {
			case <-time.After(recapBackfillStallPause):
			case <-ctx.Done():
				return
			}
			continue
		}
		stalls = 0

		logger.Logger.Info("recap backfill indexed", "count", result.IndexedCount)
	}

	// Phase 2: Incremental
	logger.Logger.Info("starting Recap Phase 2: Incremental", "since", lastSince)

	bo.Reset()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		start := time.Now()
		result, err := safeExecuteRecap(ctx, indexRecapsUsecase.ExecuteIncremental, lastSince)
		if err != nil {
			recordError(ctx, "recap_incremental")
			delay := bo.NextBackOff()
			logger.Logger.Error("recap incremental error, retrying", "err", err, "retry_in", delay)
			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return
			}
			continue
		}
		bo.Reset()
		recordBatch(ctx, "recap_incremental", result.IndexedCount, 0, time.Since(start))

		if result.IndexedCount > 0 {
			logger.Logger.Info("recap incremental indexed", "count", result.IndexedCount)
			lastSince = result.LastSince
		} else {
			logger.Logger.Info("no new recap genres")
		}

		select {
		case <-time.After(config.RecapIndexInterval):
		case <-ctx.Done():
			return
		}
	}
}

// recordBatch records indexing metrics for a completed batch.
func recordBatch(ctx context.Context, phase string, indexed, deleted int, duration time.Duration) {
	m := appOtel.Metrics
	if m == nil {
		return
	}
	attrs := attribute.String("phase", phase)
	if indexed > 0 {
		m.IndexedTotal.Add(ctx, int64(indexed), metric.WithAttributes(attrs))
	}
	if deleted > 0 {
		m.DeletedTotal.Add(ctx, int64(deleted), metric.WithAttributes(attrs))
	}
	m.BatchDuration.Record(ctx, duration.Seconds(), metric.WithAttributes(attrs))
}

// recordError records an error metric.
func recordError(ctx context.Context, operation string) {
	m := appOtel.Metrics
	if m == nil {
		return
	}
	m.ErrorsTotal.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", operation)))
}
