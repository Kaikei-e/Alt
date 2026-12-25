package di

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"rag-orchestrator/internal/adapter/altdb"
	"rag-orchestrator/internal/adapter/eino"
	"rag-orchestrator/internal/adapter/rag_augur"
	rag_http "rag-orchestrator/internal/adapter/rag_http"
	"rag-orchestrator/internal/adapter/recap_worker"
	"rag-orchestrator/internal/adapter/repository"
	"rag-orchestrator/internal/adapter/sovereign_client"
	"rag-orchestrator/internal/adapter/tools"
	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/infra/config"
	"rag-orchestrator/internal/infra/httpclient"
	"rag-orchestrator/internal/infra/metrics"
	"rag-orchestrator/internal/usecase"
	"rag-orchestrator/internal/worker"
)

type ragLLMClient interface {
	domain.LLMClient
	domain.ToolCallingLLMClient
}

// ApplicationComponents holds all wired dependencies for the application.
type ApplicationComponents struct {
	// Repositories
	ChunkRepo domain.RagChunkRepository
	DocRepo   domain.RagDocumentRepository
	JobRepo   domain.RagJobRepository

	// Usecases
	IndexUsecase               usecase.IndexArticleUsecase
	RetrieveUsecase            usecase.RetrieveContextUsecase
	AnswerUsecase              usecase.AnswerWithRAGUsecase
	MorningLetterUsecase       usecase.MorningLetterUsecase
	ConversationUsecase        usecase.AugurConversationUsecase
	CandidateSimilarityUsecase usecase.CandidateSimilarityUsecase

	// Worker
	Worker *worker.JobWorker

	// Factories (for hyper-boost support)
	EmbedderFactory     rag_http.EmbedderFactory
	IndexUsecaseFactory rag_http.IndexUsecaseFactory

	// Adapters exposed for handler wiring
	ArticleClient   domain.ArticleClient
	LetterFetcher   domain.MorningLetterFetcher
	EmbeddingModel  string
	EmbedderTimeout int

	// CoverageSampler periodically publishes the corpus census
	// (rag_document_coverage) so a chunker/embedder version drift is visible
	// before it silently rots retrieval. main starts and stops it.
	CoverageSampler *metrics.CoverageSampler

	// EventEmitter publishes augur.conversation_linked.v1 into
	// knowledge-sovereign so Knowledge Loop's Surface Planner v2 resolver
	// picks up the link. Defaults to NoopKnowledgeEventEmitter unless the
	// RAG_ORCHESTRATOR_KNOWLEDGE_EVENT_EMIT env var enables a real
	// sovereign-client adapter (Wave 4-A; ADR-000853 / ADR-000854).
	EventEmitter usecase.KnowledgeEventEmitter
}

// NewApplicationComponents wires all dependencies from config and database pool.
func NewApplicationComponents(cfg *config.Config, pool *pgxpool.Pool, log *slog.Logger) *ApplicationComponents {
	// Repositories
	chunkRepo := repository.NewRagChunkRepository(pool)
	docRepo := repository.NewRagDocumentRepository(pool)
	jobRepo := repository.NewRagJobRepository(pool)
	augurConvRepo := repository.NewAugurConversationRepository(pool)
	candidateSimilarityRepo := repository.NewCandidateSimilarityRepository(pool)
	versionChunkRanker := repository.NewVersionChunkRankerRepository(pool)
	txManager := repository.NewPostgresTransactionManager(pool)

	// Preflight mTLS cert loading so any cert/key/CA misconfiguration surfaces
	// at startup rather than on first request. No-op when MTLS_ENFORCE!=true.
	if err := httpclient.PreflightMTLS(); err != nil {
		log.Error("mtls_preflight_failed", slog.String("error", err.Error()))
		panic(fmt.Errorf("mTLS preflight: %w", err))
	}

	// Shared HTTP clients with connection pooling
	embedderHTTP := httpclient.NewPooledClient(time.Duration(cfg.Embedder.Timeout) * time.Second)
	augurHTTP := httpclient.NewPooledClient(time.Duration(cfg.Augur.Timeout) * time.Second)
	queryExpanderHTTP := httpclient.NewPooledClient(time.Duration(cfg.QueryExpansion.Timeout) * time.Second)
	rerankHTTP := httpclient.NewPooledClient(time.Duration(cfg.Rerank.Timeout) * time.Second)

	// External clients
	LogInferenceAuth(cfg.InferenceAuth, log)
	embedder := rag_augur.NewOllamaEmbedder(cfg.Embedder.URL, cfg.Embedder.Model, cfg.Embedder.Timeout, log, cfg.Embedder.InferenceToken, embedderHTTP)
	log.Info("embedder_configured",
		slog.String("url", cfg.Embedder.URL),
		slog.String("model", cfg.Embedder.Model),
		slog.Int("expected_dimension", domain.EmbeddingDimension))
	searchClient, err := newSearchIndexerClient(cfg.Search)
	if err != nil {
		log.Error("search_indexer_mtls_client_init_failed", slog.String("error", err.Error()))
		panic(fmt.Errorf("search-indexer mTLS client: %w", err))
	}
	log.Info("search_indexer_client_configured",
		slog.String("url", cfg.Search.IndexerURL),
		slog.Int("timeout_seconds", cfg.Search.Timeout))
	queryExpander := rag_augur.NewQueryExpanderClient(cfg.QueryExpansion.URL, cfg.QueryExpansion.Timeout, log, queryExpanderHTTP)

	var generator ragLLMClient
	if cfg.LLMBackend == "eino" {
		if err := validateEinoBackend(cfg); err != nil {
			log.Error("eino_generator_refused", slog.String("error", err.Error()))
			panic(err)
		}
		einoGenerator, err := eino.NewChatModelAdapter(context.Background(), cfg.Augur.URL, cfg.Augur.Model, log)
		if err != nil {
			log.Error("eino_generator_init_failed", slog.String("error", err.Error()))
			panic(fmt.Errorf("LLM_BACKEND=eino explicitly configured but init failed: %w", err))
		}
		generator = einoGenerator
		log.Info("llm_backend_selected", slog.String("backend", "eino"))
	} else {
		generator = BuildOllamaGenerator(&cfg.Augur, augurHTTP, log)
		log.Info("llm_backend_selected", slog.String("backend", "ollama"), slog.String("purpose", cfg.Augur.EndpointPurpose))
	}

	promptBudgetCfg := usecase.PromptBudgetConfig{
		ContextWindow:     cfg.RAG.LLMNumCtx,
		DefaultNumPredict: cfg.RAG.MaxTokens,
	}
	generator = usecase.NewBudgetedLLMClient(generator, promptBudgetCfg, log)
	log.Info("prompt_budget_guard_enabled",
		slog.Int("context_window", promptBudgetCfg.ContextWindow),
		slog.Int("safety_margin", usecase.PromptBudgetSafetyMargin),
		slog.Int("default_num_predict", promptBudgetCfg.DefaultNumPredict),
		slog.Int("rag_max_tokens", cfg.RAG.MaxTokens),
		slog.Int("morning_letter_max_tokens", cfg.RAG.MorningLetterMaxTokens),
		slog.Int("rag_prompt_budget", promptBudgetCfg.ContextWindow-cfg.RAG.MaxTokens-usecase.PromptBudgetSafetyMargin),
		slog.Int("morning_letter_prompt_budget", promptBudgetCfg.ContextWindow-cfg.RAG.MorningLetterMaxTokens-usecase.PromptBudgetSafetyMargin),
		slog.Int("corrective_retry_prompt_budget", promptBudgetCfg.ContextWindow-domain.CorrectiveRetryMaxTokens(cfg.RAG.MaxTokens)-usecase.PromptBudgetSafetyMargin))

	// Domain services
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	// Index usecase
	indexUsecase := usecase.NewIndexArticleUsecase(docRepo, chunkRepo, txManager, hasher, chunker, embedder)

	// Retrieval config
	retrievalConfig := usecase.RetrievalConfig{
		SearchLimit:   cfg.RAG.SearchLimit,
		QuotaOriginal: cfg.RAG.QuotaOriginal,
		QuotaExpanded: cfg.RAG.QuotaExpanded,
		RRFK:          cfg.RAG.RRFK,
		Reranking: usecase.RerankingConfig{
			Enabled:       cfg.Rerank.Enabled,
			TopK:          cfg.Rerank.TopK,
			MaxCandidates: cfg.Rerank.MaxCandidates,
			Timeout:       time.Duration(cfg.Rerank.Timeout) * time.Second,
		},
		HybridSearch: usecase.HybridSearchConfig{
			Enabled:   cfg.Hybrid.Enabled,
			BM25Limit: cfg.Hybrid.BM25Limit,
		},
		LanguageAllocation: usecase.LanguageAllocationConfig{
			Enabled: cfg.RAG.DynamicLanguageAllocationEnabled,
		},
	}

	// Optional components
	var opts []usecase.RetrieveContextOption
	if cfg.Rerank.Enabled {
		rerankerClient := rag_augur.NewRerankerClient(
			cfg.Rerank.URL,
			cfg.Rerank.Model,
			time.Duration(cfg.Rerank.Timeout)*time.Second,
			log,
			rerankHTTP,
		)
		rerankerClient.AuthToken = cfg.Rerank.AuthToken
		opts = append(opts, usecase.WithReranker(rerankerClient))
		log.Info("reranker_enabled",
			slog.String("url", cfg.Rerank.URL),
			slog.String("model", cfg.Rerank.Model),
			slog.Int("top_k", cfg.Rerank.TopK),
			slog.Int("max_candidates", cfg.Rerank.MaxCandidates),
			slog.Int("timeout_seconds", cfg.Rerank.Timeout))
	} else {
		log.Info("reranker_disabled",
			slog.String("reason", "RERANK_ENABLED=false"),
			slog.String("degraded_mode", "rerank_skipped"))
	}
	// Neighbor searcher for Ask Augur's inline-projected related citations.
	// Always instantiated against pgvector + tsvector RRF independent of the
	// user-facing bm25_source toggle, because neighbor scoring needs the same
	// hybrid pipeline regardless of how primary retrieval is configured. The
	// instance is also reused for the retrieval path when bm25_source=postgres
	// so we do not double up on connections to the same pool.
	neighborSearcher := repository.NewHybridSearchRepository(pool, int(cfg.RAG.RRFK))

	if cfg.Hybrid.Enabled {
		if cfg.Hybrid.BM25Source == "postgres" {
			opts = append(opts, usecase.WithHybridSearcher(neighborSearcher))
			log.Info("hybrid_search_enabled",
				slog.String("bm25_source", "postgres"),
				slog.Int("rrfk", int(cfg.RAG.RRFK)))
		} else {
			opts = append(opts, usecase.WithBM25Searcher(searchClient))
			log.Info("hybrid_search_enabled",
				slog.String("bm25_source", "meilisearch"),
				slog.Int("bm25_limit", cfg.Hybrid.BM25Limit))
		}
	}

	// Retrieve usecase
	retrieveUsecase := usecase.NewRetrieveContextUsecase(
		chunkRepo, docRepo, embedder, generator, searchClient, queryExpander,
		retrievalConfig, log, opts...,
	)

	// Answer usecase
	promptBuilder := usecase.NewXMLPromptBuilder("Answer in Japanese.")
	articleScopedStrategy := usecase.NewArticleScopedStrategyWithRanker(
		docRepo, chunkRepo, log, queryExpander, embedder, versionChunkRanker,
	)
	log.Info("article_scoped_vector_ranking_enabled",
		slog.String("embedder_model", cfg.Embedder.Model))
	var causalAssessor *usecase.RetrievalQualityAssessor

	// Agentic RAG options (ADR-000568)
	answerOpts := []usecase.AnswerUsecaseOption{
		usecase.WithCacheConfig(cfg.Cache.Size, time.Duration(cfg.Cache.TTL)*time.Minute),
		usecase.WithStrategy(usecase.IntentArticleScoped, articleScopedStrategy),
		usecase.WithStrategy(usecase.IntentTemporal, usecase.NewTemporalStrategy(retrieveUsecase, log)),
		usecase.WithStrategy(usecase.IntentComparison, usecase.NewComparisonStrategy(retrieveUsecase, log)),
		usecase.WithStrategy(usecase.IntentTopicDeepDive, usecase.NewTopicDeepDiveStrategy(retrieveUsecase, log)),
		usecase.WithStrategy(usecase.IntentFactCheck, usecase.NewFactCheckStrategy(retrieveUsecase, log)),
		usecase.WithQueryClassifier(usecase.NewQueryClassifier(nil, 0)),
	}
	// Tool dispatcher (Agentic RAG: subintent-driven tool selection + synthesis tools)
	relatedArticlesTool := tools.NewRelatedArticlesTool(searchClient)

	// Connect-RPC client for alt-data-hub — the single owner of alt_db
	// (ADR-000954 D3) and the only route this service has to it. Every
	// alt_db-backed adapter below shares this one client: they all speak
	// services.datahub.v1.DataHubService to the same mTLS listener.
	//
	// Failing to build the transport is fatal by design. The predecessor of
	// this call dialled http://alt-backend:9102 in plaintext, and that
	// surface no longer exists — carrying on without a client would mean
	// every tag-cloud and morning-letter request erroring at request time
	// instead of the container refusing to start (CLAUDE.md rules 8/9).
	dataHubHTTP, err := httpclient.NewPeerMTLSClient(httpclient.PeerMTLSConfig{
		CertFile:   cfg.DataHub.CertFile,
		KeyFile:    cfg.DataHub.KeyFile,
		CAFile:     cfg.DataHub.CAFile,
		ServerName: cfg.DataHub.ServerName,
	}, time.Duration(cfg.DataHub.Timeout)*time.Second)
	if err != nil {
		log.Error("datahub_mtls_client_init_failed", slog.String("error", err.Error()))
		panic(fmt.Errorf("alt-data-hub mTLS client: %w", err))
	}
	dataHubClient := altdb.NewDataHubServiceClient(dataHubHTTP, cfg.DataHub.MTLSURL)
	log.Info("datahub_client_enabled",
		slog.String("url", cfg.DataHub.MTLSURL),
		slog.String("server_name", cfg.DataHub.ServerName),
		slog.Int("timeout_seconds", cfg.DataHub.Timeout))

	tagCloudClient := altdb.NewDataHubTagCloudClient(dataHubClient, log)
	articlesByTagClient := altdb.NewDataHubArticlesByTagClient(dataHubClient, log)

	toolMap := map[string]domain.Tool{
		"related_articles":  relatedArticlesTool,
		"tag_cloud_explore": tools.NewTagCloudExploreTool(tagCloudClient),
		"articles_by_tag":   tools.NewArticlesByTagTool(articlesByTagClient),
		// search_recaps: Connect-RPC to recap service pending (requires recap-worker internal API)
		// "search_recaps":     tools.NewSearchRecapsTool(recapSearchClient),
		"tag_search":        tools.NewTagSearchTool(searchClient),
		"date_range_filter": tools.NewDateRangeFilterTool(searchClient),
	}
	toolDispatcher := usecase.NewToolDispatcher(toolMap, log)
	answerOpts = append(answerOpts, usecase.WithToolDispatcher(toolDispatcher))
	log.Info("tool_dispatcher_enabled", slog.Int("tools", len(toolMap)))

	// Synthesis strategy (ADR-000617: Tool-Use Agentic RAG)
	toolDescriptors := make([]domain.ToolDescriptor, 0, len(toolMap))
	for _, t := range toolMap {
		toolDescriptors = append(toolDescriptors, domain.ToolDescriptor{
			Name:        t.Name(),
			Description: t.Description(),
		})
	}
	toolPlanner := usecase.NewToolPlanner(generator, toolDescriptors, log)
	synthStrategy := usecase.NewAgenticSynthesisStrategy(toolPlanner, toolDispatcher, retrieveUsecase, generator, log)
	answerOpts = append(answerOpts, usecase.WithStrategy(usecase.IntentSynthesis, synthStrategy))
	log.Info("synthesis_agentic_strategy_enabled")

	if cfg.QualityGate.Enabled {
		causalAssessor = usecase.NewRetrievalQualityAssessor(
			cfg.QualityGate.GoodThreshold,
			cfg.QualityGate.MarginalThreshold,
			cfg.QualityGate.MinContexts,
		)
		answerOpts = append(answerOpts, usecase.WithQualityAssessor(causalAssessor, queryExpander))
		log.Info("quality_gate_enabled",
			slog.Float64("good_threshold", float64(cfg.QualityGate.GoodThreshold)),
			slog.Float64("marginal_threshold", float64(cfg.QualityGate.MarginalThreshold)))
	}

	answerOpts = append(answerOpts, usecase.WithStrategy(usecase.IntentCausalExplanation, usecase.NewCausalStrategy(retrieveUsecase, causalAssessor, log)))
	log.Info("causal_strategy_enabled")

	// Conversation planner + state store (ADR-000604)
	classifier := usecase.NewQueryClassifier(nil, 0)
	planner := usecase.NewConversationPlanner(classifier)
	conversationStore := usecase.NewConversationStore(1024, 30*time.Minute)
	answerOpts = append(answerOpts, usecase.WithConversationPlanner(planner, conversationStore))
	log.Info("conversation_planner_enabled")

	// LLM-based query planner via news-creator (ADR-000630)
	// Uses dedicated PlannerTimeout (default 60s) for thinking mode.
	queryPlannerClient := rag_augur.NewQueryPlannerClient(
		cfg.QueryExpansion.URL, cfg.QueryExpansion.PlannerTimeout, log,
		httpclient.NewPooledClient(time.Duration(cfg.QueryExpansion.PlannerTimeout)*time.Second),
	)
	answerOpts = append(answerOpts, usecase.WithQueryPlanner(queryPlannerClient))
	log.Info("query_planner_enabled", slog.String("url", cfg.QueryExpansion.URL))

	// Cross-encoder relevance gate (ADR-000630)
	relevanceGate := usecase.NewRelevanceGate(0.5, 0.25)
	answerOpts = append(answerOpts, usecase.WithRelevanceGate(relevanceGate))
	log.Info("relevance_gate_enabled")

	// Ask Augur related-citation inline projection (ADR-000927). Wired
	// unconditionally so the done-event INSERT carries the neighbor snapshot
	// regardless of which bm25_source primary retrieval uses. The encoder is
	// part of that wiring, not an extra: without a query vector the neighbor
	// SQL drops its pgvector arm and the lexical arm alone returns nothing on
	// a Japanese corpus.
	answerOpts = append(answerOpts,
		usecase.WithNeighborSearcher(neighborSearcher),
		usecase.WithNeighborEncoder(embedder),
	)
	log.Info("neighbor_searcher_enabled",
		slog.String("bm25_source", cfg.Hybrid.BM25Source),
		slog.String("vector_arm", "pgvector"),
		slog.String("embedder_model", cfg.Embedder.Model))

	answerOpts = append(answerOpts,
		usecase.WithArticleContextTokens(cfg.RAG.ArticleContextTokens),
		usecase.WithPromptBudget(promptBudgetCfg),
	)
	log.Info("article_context_budget",
		slog.Int("article_context_tokens", cfg.RAG.ArticleContextTokens),
		slog.Int("max_prompt_tokens", cfg.RAG.MaxPromptTokens))

	answerUsecase := usecase.NewAnswerWithRAGUsecase(
		retrieveUsecase, promptBuilder, generator, usecase.NewOutputValidator(cfg.RAG.MinAnswerLength),
		cfg.RAG.MaxChunks, cfg.RAG.MaxTokens, cfg.RAG.MaxPromptTokens,
		cfg.RAG.PromptVersion, cfg.RAG.Locale, log,
		answerOpts...,
	)

	// Morning letter usecase. Recent-article lookup used to be a REST GET
	// against alt-backend's internal port; it is now
	// DataHubService/ListRecentArticles over the same mTLS client as the
	// tools above (ADR-000954 D6).
	articleClient := altdb.NewDataHubArticleClient(dataHubClient, log)
	morningLetterPromptBuilder := usecase.NewMorningLetterPromptBuilder()
	temporalBoostConfig := usecase.TemporalBoostConfig{
		Boost6h:  cfg.Temporal.Boost6h,
		Boost12h: cfg.Temporal.Boost12h,
		Boost18h: cfg.Temporal.Boost18h,
	}
	morningLetterUsecase := usecase.NewMorningLetterUsecase(
		articleClient, retrieveUsecase, morningLetterPromptBuilder,
		generator, cfg.RAG.MorningLetterMaxTokens, cfg.RAG.MaxPromptTokens, temporalBoostConfig, log,
	)

	// Ask Augur chat persistence (append-first rows in rag-db)
	conversationUsecase := usecase.NewAugurConversationUsecase(augurConvRepo, nil)

	// Candidate-set similarity for reading connections
	candidateSimilarityUsecase := usecase.NewCandidateSimilarityUsecase(candidateSimilarityRepo)
	log.Info("candidate_similarity_enabled",
		slog.Int("max_candidates", domain.MaxCandidateSimilarityArticles))

	// Morning letter fetcher for chat grounding (recap-worker REST).
	// The URL is resolved in config.Load() (RECAP_WORKER_URL, default
	// https://recap-worker:9443) — DI does not re-derive a fallback, so a
	// misconfigured URL is visible in this startup log rather than hidden
	// behind a hardcoded default (CLAUDE.md rule 8/9).
	recapWorkerURL := cfg.Backend.RecapWorkerURL
	recapWorkerHTTP, err := httpclient.NewPeerMTLSClient(httpclient.PeerMTLSConfig{
		CertFile: cfg.DataHub.CertFile,
		KeyFile:  cfg.DataHub.KeyFile,
		CAFile:   cfg.DataHub.CAFile,
	}, 10*time.Second)
	if err != nil {
		log.Error("recap_worker_mtls_client_init_failed", slog.String("error", err.Error()))
		panic(fmt.Errorf("recap-worker mTLS client: %w", err))
	}
	log.Info("recap-worker letter fetcher configured", "url", recapWorkerURL)
	letterFetcher := recap_worker.NewClient(recapWorkerURL, recapWorkerHTTP)

	// Factories for hyper-boost
	embedderFactory := NewEmbedderFactory(cfg.Embedder, log)
	indexUsecaseFactory := func(encoder domain.VectorEncoder) usecase.IndexArticleUsecase {
		return usecase.NewIndexArticleUsecase(docRepo, chunkRepo, txManager, hasher, chunker, encoder)
	}

	// Answer-path metrics need one deployment fact a single request cannot
	// show: whether reranking was supposed to happen at all.
	metrics.ConfigureAugur(cfg.Rerank.Enabled, log)

	// Corpus census. The target pair is read from the live chunker and
	// embedder rather than a constant, so changing EMBEDDING_MODEL moves the
	// target on its own instead of leaving the gauge lying.
	coverageSampler := metrics.NewCoverageSampler(
		pool,
		time.Duration(cfg.RAG.CoverageSampleIntervalMinutes)*time.Minute,
		string(chunker.Version()),
		embedder.Version(),
		log,
	)

	// Worker
	jobWorker := worker.NewJobWorker(jobRepo, indexUsecase, log)

	// EventEmitter — wire the real sovereign client when
	// RAG_ORCHESTRATOR_KNOWLEDGE_EVENT_EMIT=true, which also requires
	// RAG_ORCHESTRATOR_KNOWLEDGE_SOVEREIGN_URL. Emit left unset (false)
	// stays a no-op; emit explicitly requested without a URL is a
	// misconfiguration, not "disabled", so it must fail startup rather
	// than silently degrade to no-op (CLAUDE.md rule 8).
	var eventEmitter usecase.KnowledgeEventEmitter = usecase.NoopKnowledgeEventEmitter{}
	if os.Getenv("RAG_ORCHESTRATOR_KNOWLEDGE_EVENT_EMIT") == "true" {
		sovereignURL := os.Getenv("RAG_ORCHESTRATOR_KNOWLEDGE_SOVEREIGN_URL")
		if sovereignURL == "" {
			panic("RAG_ORCHESTRATOR_KNOWLEDGE_EVENT_EMIT=true but RAG_ORCHESTRATOR_KNOWLEDGE_SOVEREIGN_URL is empty")
		}
		tokenFile := cfg.SovereignEventTokenFile
		if tokenFile == "" {
			tokenFile = os.Getenv("SOVEREIGN_EVENT_TOKEN_FILE")
		}
		authMode := cfg.SovereignEventAuth
		if authMode == "" {
			authMode = os.Getenv("SOVEREIGN_EVENT_AUTH")
		}
		token, err := sovereign_client.LoadSovereignEventToken(tokenFile, authMode)
		if err != nil {
			panic("knowledge-sovereign caller authentication failed: " + err.Error())
		}
		var opts []sovereign_client.Option
		if token != "" {
			opts = append(opts, sovereign_client.WithToken(token))
			log.Info("knowledge-sovereign caller authentication enabled", "binary", "rag-orchestrator")
		} else {
			log.Warn("knowledge-sovereign caller authentication disabled", "binary", "rag-orchestrator",
				"reason", "SOVEREIGN_EVENT_AUTH=disabled")
		}
		sovereignHTTPClient := httpclient.NewPooledClient(10 * time.Second)
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(sovereignURL)), "https://") {
			sovereignHTTPClient, err = httpclient.NewPeerMTLSClient(httpclient.PeerMTLSConfig{
				CertFile: os.Getenv("MTLS_CERT_FILE"),
				KeyFile:  os.Getenv("MTLS_KEY_FILE"),
				CAFile:   os.Getenv("MTLS_CA_FILE"),
			}, 10*time.Second)
			if err != nil {
				panic("knowledge-sovereign URL is https but mTLS client construction failed: " + err.Error())
			}
			log.Info("knowledge-sovereign mTLS enabled", "url", sovereignURL)
		}
		eventEmitter = sovereign_client.NewAppendEventClient(
			sovereignURL,
			sovereignHTTPClient,
			opts...,
		)
		log.Info("knowledge-sovereign event emitter enabled",
			"url", sovereignURL)
	} else {
		log.Info("knowledge-sovereign event emitter disabled",
			"reason", "RAG_ORCHESTRATOR_KNOWLEDGE_EVENT_EMIT is not true")
	}

	return &ApplicationComponents{
		ChunkRepo:                  chunkRepo,
		DocRepo:                    docRepo,
		JobRepo:                    jobRepo,
		IndexUsecase:               indexUsecase,
		RetrieveUsecase:            retrieveUsecase,
		AnswerUsecase:              answerUsecase,
		MorningLetterUsecase:       morningLetterUsecase,
		ConversationUsecase:        conversationUsecase,
		CandidateSimilarityUsecase: candidateSimilarityUsecase,
		EventEmitter:               eventEmitter,
		CoverageSampler:            coverageSampler,
		Worker:                     jobWorker,
		EmbedderFactory:            embedderFactory,
		IndexUsecaseFactory:        indexUsecaseFactory,
		ArticleClient:              articleClient,
		LetterFetcher:              letterFetcher,
		EmbeddingModel:             cfg.Embedder.Model,
		EmbedderTimeout:            cfg.Embedder.Timeout,
	}
}

// LogInferenceAuth states once at startup whether calls to the inference
// proxies carry the bearer, so an explicit opt-out is never mistaken for a
// forgotten secret mount.
func LogInferenceAuth(cfg config.InferenceAuthConfig, log *slog.Logger) {
	if cfg.Enabled {
		log.Info("inference_auth_enabled",
			slog.String("token_source", "INFERENCE_SERVICE_TOKEN_FILE"),
			slog.String("surfaces", "embedding-proxy,rerank-local,generation-proxy"))
		return
	}
	log.Warn("inference_auth_disabled",
		slog.String("reason", "INFERENCE_AUTH=disabled (explicit opt-out); inference proxy calls carry no Authorization header"))
}

// newSearchIndexerClient dials search-indexer's mTLS listener with the
// in-process leaf. The search API has no plaintext listener to fall back to,
// so missing cert material is an error rather than a plaintext client.
func newSearchIndexerClient(cfg config.SearchConfig) (*rag_http.SearchIndexerClient, error) {
	client, err := httpclient.NewPeerMTLSClient(httpclient.PeerMTLSConfig{
		CertFile: cfg.CertFile,
		KeyFile:  cfg.KeyFile,
		CAFile:   cfg.CAFile,
	}, time.Duration(cfg.Timeout)*time.Second)
	if err != nil {
		return nil, err
	}
	return rag_http.NewSearchIndexerClient(cfg.IndexerURL, client), nil
}

// NewEmbedderFactory builds embedders for the X-Embedder-URL override
// (hyper-boost backfill). The inference bearer goes only to the configured
// embedder's origin; an override origin is a raw Ollama that must never see
// the shared secret.
func NewEmbedderFactory(embedderCfg config.EmbedderConfig, log *slog.Logger) rag_http.EmbedderFactory {
	return func(url string, model string, timeout int) domain.VectorEncoder {
		token := ""
		if sameCanonicalOrigin(url, embedderCfg.URL) {
			token = embedderCfg.InferenceToken
		}
		return rag_augur.NewOllamaEmbedder(url, model, timeout, log, token, httpclient.NewPooledClient(time.Duration(timeout)*time.Second))
	}
}

func sameCanonicalOrigin(target, configured string) bool {
	tURL, err1 := url.Parse(strings.TrimSpace(target))
	cURL, err2 := url.Parse(strings.TrimSpace(configured))
	if err1 != nil || err2 != nil || tURL.Host == "" || cURL.Host == "" {
		return false
	}
	if !strings.EqualFold(tURL.Scheme, cURL.Scheme) {
		return false
	}
	tPort := tURL.Port()
	if tPort == "" {
		if strings.EqualFold(tURL.Scheme, "https") {
			tPort = "443"
		} else if strings.EqualFold(tURL.Scheme, "http") {
			tPort = "80"
		}
	}
	cPort := cURL.Port()
	if cPort == "" {
		if strings.EqualFold(cURL.Scheme, "https") {
			cPort = "443"
		} else if strings.EqualFold(cURL.Scheme, "http") {
			cPort = "80"
		}
	}
	return strings.EqualFold(tURL.Hostname(), cURL.Hostname()) && tPort == cPort
}

// augurEndpointPurpose resolves AUGUR_ENDPOINT_PURPOSE, defaulting to
// news_mtls for news-creator's mTLS listener and authenticated_proxy otherwise.
func augurEndpointPurpose(cfg *config.AugurConfig) string {
	if cfg.EndpointPurpose != "" {
		return cfg.EndpointPurpose
	}
	if sameCanonicalOrigin(cfg.URL, "https://news-creator:9443") {
		return "news_mtls"
	}
	return "authenticated_proxy"
}

// validateEinoBackend refuses LLM_BACKEND=eino for any Augur endpoint that
// needs a credential: the eino Ollama client builds its own transport, so it
// can carry neither the inference bearer nor the mTLS leaf and would reach
// the generation endpoint unauthenticated.
func validateEinoBackend(cfg *config.Config) error {
	if cfg.InferenceAuth.Enabled {
		return fmt.Errorf("LLM_BACKEND=eino cannot send the inference bearer; it requires INFERENCE_AUTH=disabled")
	}
	switch purpose := augurEndpointPurpose(&cfg.Augur); purpose {
	case "authenticated_proxy":
		return fmt.Errorf("LLM_BACKEND=eino cannot send the inference bearer that AUGUR_ENDPOINT_PURPOSE=authenticated_proxy requires (URL: %s)", cfg.Augur.URL)
	case "news_mtls":
		if httpclient.MTLSEnforced() {
			return fmt.Errorf("LLM_BACKEND=eino cannot present the mTLS client certificate that MTLS_ENFORCE=true requires (URL: %s)", cfg.Augur.URL)
		}
		return nil
	default:
		return fmt.Errorf("unknown AUGUR_ENDPOINT_PURPOSE %q; valid values are news_mtls, authenticated_proxy", purpose)
	}
}

func BuildOllamaGenerator(cfg *config.AugurConfig, httpClient *http.Client, log *slog.Logger) *rag_augur.OllamaGenerator {
	augurToken := cfg.InferenceToken
	purpose := augurEndpointPurpose(cfg)

	switch purpose {
	case "news_mtls":
		augurToken = ""
	case "authenticated_proxy":
		if augurToken == "" {
			panic(fmt.Errorf("INFERENCE_SERVICE_TOKEN_FILE must provide a valid token when AUGUR_ENDPOINT_PURPOSE is authenticated_proxy (URL: %s)", cfg.URL))
		}
	default:
		panic(fmt.Errorf("unknown AUGUR_ENDPOINT_PURPOSE %q; valid values are news_mtls, authenticated_proxy", purpose))
	}

	return rag_augur.NewOllamaGenerator(cfg.URL, cfg.Model, cfg.Timeout, log, augurToken, httpClient)
}
