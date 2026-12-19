package di

import (
	"alt/config"
	"alt/orchestrator/driver/health_checker"
	"alt/orchestrator/driver/sovereign_admin_driver"
	"alt/orchestrator/gateway/feature_flag_gateway"
	"alt/orchestrator/gateway/knowledge_backfill_gateway"
	"alt/orchestrator/gateway/knowledge_metrics_gateway"
	"alt/orchestrator/gateway/rag_gateway"
	"alt/orchestrator/gateway/reading_connections_read_gateway"
	"alt/orchestrator/gateway/reading_curation_gateway"
	"alt/orchestrator/gateway/reading_theme_gateway"
	"alt/orchestrator/gateway/sovereign_admin_gateway"
	"alt/orchestrator/gateway/trail_thumbnail_gateway"
	"alt/orchestrator/gateway/trending_tags_gateway"
	"alt/orchestrator/usecase/append_knowledge_event_usecase"
	"alt/orchestrator/usecase/archive_lens_usecase"
	"alt/orchestrator/usecase/create_lens_usecase"
	"alt/orchestrator/usecase/emit_trail_outcome_usecase"
	"alt/orchestrator/usecase/get_item_branches_usecase"
	"alt/orchestrator/usecase/get_knowledge_home_usecase"
	"alt/orchestrator/usecase/get_knowledge_trail_usecase"
	"alt/orchestrator/usecase/knowledge_audit_usecase"
	"alt/orchestrator/usecase/knowledge_backfill_usecase"
	"alt/orchestrator/usecase/knowledge_metrics_usecase"
	"alt/orchestrator/usecase/knowledge_projection_health_usecase"
	"alt/orchestrator/usecase/knowledge_reproject_usecase"
	"alt/orchestrator/usecase/knowledge_slo_usecase"
	"alt/orchestrator/usecase/knowledge_url_backfill_usecase"
	"alt/orchestrator/usecase/list_lenses_usecase"
	"alt/orchestrator/usecase/reading_curation_usecase"
	"alt/orchestrator/usecase/reading_queue_usecase"
	"alt/orchestrator/usecase/reading_theme_usecase"
	"alt/orchestrator/usecase/recall_dismiss_usecase"
	"alt/orchestrator/usecase/recall_rail_usecase"
	"alt/orchestrator/usecase/recall_snooze_usecase"
	"alt/orchestrator/usecase/record_reading_events_usecase"
	"alt/orchestrator/usecase/resolve_trail_branch_usecase"
	"alt/orchestrator/usecase/search_trail_usecase"
	"alt/orchestrator/usecase/select_lens_usecase"
	"alt/orchestrator/usecase/sovereign_admin_usecase"
	"alt/orchestrator/usecase/track_home_action_usecase"
	"alt/orchestrator/usecase/track_home_seen_usecase"
	"alt/orchestrator/usecase/update_lens_usecase"
	"alt/shared/driver/sovereign_client"
	"alt/shared/usecase/create_summary_version_usecase"
	"alt/tlsutil"
	altotel "alt/utils/otel"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
)

func newSovereignHTTPClient(binary, sovereignURL string) *http.Client {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(sovereignURL)), "https://") {
		return nil
	}
	client, err := tlsutil.NewMTLSClient(
		os.Getenv("MTLS_CERT_FILE"),
		os.Getenv("MTLS_KEY_FILE"),
		os.Getenv("MTLS_CA_FILE"),
	)
	if err != nil {
		slog.Default().Error("sovereign_mtls_client_failed", "binary", binary, "url", sovereignURL, "error", err)
		panic("sovereign URL is https but mTLS client construction failed: " + err.Error())
	}
	slog.Default().Info("sovereign_mtls_enabled", "binary", binary, "url", sovereignURL)
	return client
}

// KnowledgeModule holds all Knowledge Home domain components.
type KnowledgeModule struct {
	// Usecases
	GetKnowledgeHomeUsecase        *get_knowledge_home_usecase.GetKnowledgeHomeUsecase
	GetKnowledgeTrailUsecase       *get_knowledge_trail_usecase.GetKnowledgeTrailUsecase
	ResolveTrailBranchUsecase      *resolve_trail_branch_usecase.ResolveTrailBranchUsecase
	EmitTrailOutcomeUsecase        *emit_trail_outcome_usecase.EmitTrailOutcomeUsecase
	SearchTrailUsecase             *search_trail_usecase.SearchTrailUsecase
	GetItemBranchesUsecase         *get_item_branches_usecase.GetItemBranchesUsecase
	TrackHomeSeenUsecase           *track_home_seen_usecase.TrackHomeSeenUsecase
	TrackHomeActionUsecase         *track_home_action_usecase.TrackHomeActionUsecase
	RecordReadingEventsUsecase     *record_reading_events_usecase.RecordReadingEventsUsecase
	QueueArticleUsecase            *reading_queue_usecase.QueueArticleUsecase
	UnqueueArticleUsecase          *reading_queue_usecase.UnqueueArticleUsecase
	GetReadTodayQueueUsecase       *reading_queue_usecase.GetReadTodayQueueUsecase
	ListThemesUsecase              *reading_theme_usecase.ListThemesUsecase
	RecordThemeOpenedUsecase       *reading_theme_usecase.RecordThemeOpenedUsecase
	SaveArticleAnnotationUsecase   *reading_curation_usecase.SaveArticleAnnotationUsecase
	DeleteArticleAnnotationUsecase *reading_curation_usecase.DeleteArticleAnnotationUsecase
	ListArticleAnnotationsUsecase  *reading_curation_usecase.ListArticleAnnotationsUsecase
	CurateThemeItemUsecase         *reading_curation_usecase.CurateThemeItemUsecase
	RemoveThemeCurationUsecase     *reading_curation_usecase.RemoveThemeCurationUsecase
	ListThemeCurationsUsecase      *reading_curation_usecase.ListThemeCurationsUsecase
	ListRevisitTakeawaysUsecase    *reading_curation_usecase.ListRevisitTakeawaysUsecase
	ListTakeawaysUsecase           *reading_curation_usecase.ListTakeawaysUsecase
	HideTakeawayUsecase            *reading_curation_usecase.HideTakeawayUsecase
	ResolveTakeawayQuestionUsecase *reading_curation_usecase.ResolveTakeawayQuestionUsecase
	ListArticleConnectionsUsecase  *reading_curation_usecase.ListArticleConnectionsUsecase
	JudgeArticleConnectionUsecase  *reading_curation_usecase.JudgeArticleConnectionUsecase
	// ReadingConnections is the validated ADR-001049 evaluation gate, shared
	// with every consumer of the article-connection feature.
	ReadingConnections               config.ReadingConnections
	AppendKnowledgeEventUsecase      *append_knowledge_event_usecase.AppendKnowledgeEventUsecase
	CreateSummaryVersionUsecase      *create_summary_version_usecase.CreateSummaryVersionUsecase
	KnowledgeBackfillUsecase         *knowledge_backfill_usecase.Usecase
	KnowledgeURLBackfillUsecase      *knowledge_url_backfill_usecase.Usecase
	KnowledgeProjectionHealthUsecase *knowledge_projection_health_usecase.Usecase
	ReprojectUsecase                 *knowledge_reproject_usecase.Usecase
	SLOUsecase                       *knowledge_slo_usecase.Usecase
	AuditUsecase                     *knowledge_audit_usecase.Usecase
	MetricsUsecase                   *knowledge_metrics_usecase.Usecase
	SovereignAdminUsecase            *sovereign_admin_usecase.SovereignAdminUsecase

	// Recall / Lens usecases
	RecallRailUsecase    *recall_rail_usecase.RecallRailUsecase
	RecallSnoozeUsecase  *recall_snooze_usecase.RecallSnoozeUsecase
	RecallDismissUsecase *recall_dismiss_usecase.RecallDismissUsecase
	CreateLensUsecase    *create_lens_usecase.CreateLensUsecase
	UpdateLensUsecase    *update_lens_usecase.UpdateLensUsecase
	ListLensesUsecase    *list_lenses_usecase.ListLensesUsecase
	SelectLensUsecase    *select_lens_usecase.SelectLensUsecase
	ArchiveLensUsecase   *archive_lens_usecase.ArchiveLensUsecase

	// Gateways
	FeatureFlagGateway *feature_flag_gateway.Gateway

	// Sovereign client
	SovereignClient         *sovereign_client.Client
	SovereignOperatorClient *sovereign_client.Client

	// Observability
	KnowledgeHomeMetrics *altotel.KnowledgeHomeMetrics
}

func newKnowledgeModule(infra *InfraModule, article *ArticleModule) *KnowledgeModule {
	cfg := infra.Config

	// Knowledge Sovereign: all knowledge data access via Connect-RPC
	sovereignURL := cfg.Sovereign.URL
	sovereignEnabled := LogSovereignWiringState("alt-backend", sovereignURL, cfg.AppEnv, cfg.Sovereign.EventToken != "")
	sovereignHTTP := newSovereignHTTPClient("alt-backend", sovereignURL)
	sovereignOpts := []sovereign_client.Option{sovereign_client.WithEventToken(cfg.Sovereign.EventToken)}
	if sovereignHTTP != nil {
		sovereignOpts = append(sovereignOpts, sovereign_client.WithHTTPClient(sovereignHTTP))
	}
	sovereignCli := sovereign_client.NewClient(sovereignURL, sovereignEnabled, sovereignOpts...)

	// Knowledge Sovereign: dedicated operator client for privileged operator usecases
	operatorToken, operatorEnabled, err := config.LoadSovereignOperatorToken(sovereignURL)
	if err != nil {
		panic("sovereign operator client configuration invalid: " + err.Error())
	}
	operatorOpts := []sovereign_client.Option{sovereign_client.WithEventToken(operatorToken)}
	if sovereignHTTP != nil {
		operatorOpts = append(operatorOpts, sovereign_client.WithHTTPClient(sovereignHTTP))
	}
	sovereignOperatorCli := sovereign_client.NewClient(sovereignURL, operatorEnabled, operatorOpts...)

	// Knowledge Home gateways.
	//
	// The two versioned artifacts come from alt-data-hub since ADR-000954
	// Wave 3 batch 5 (catalog §2.K). One gateway satisfies both sets of ports
	// because they are the same three operations asked of two tables; what it
	// deliberately does not carry is the knowledge event, which
	// create_summary_version_usecase still appends through sovereignCli below.
	// The order between "write the version" and "announce it" stays here, where
	// a reader can see it (ADR-000954 D4).
	versionGw := infra.VersionGateway
	featureFlagGw := feature_flag_gateway.NewGateway(&cfg.KnowledgeHome)
	// Catalog §2.N and §2.C W3-C8, served by alt-data-hub since ADR-000954
	// Wave 3 batch 2.
	knowledgeBackfillGw := knowledge_backfill_gateway.NewGateway(infra.KnowledgeBackfillGateway)
	articleURLLookupGw := infra.ArticleURLLookupGateway

	// Knowledge Home usecases
	// The counts come from alt-data-hub (catalog §2.J W3-J5); what counts as
	// trending — the 7-versus-30-day comparison and its thresholds — stays
	// here, because it is a product decision and changing it should not mean
	// redeploying the process that owns the database.
	trendingTagsGw := trending_tags_gateway.NewTrendingTagsGateway(infra.TagGateway, 30*time.Minute)
	getKnowledgeHomeUC := get_knowledge_home_usecase.NewGetKnowledgeHomeUsecase(sovereignCli, sovereignCli, sovereignCli, sovereignCli, sovereignCli, trendingTagsGw)
	trailThumbnailGw := trail_thumbnail_gateway.NewGateway(infra.OgImageGateway)
	getKnowledgeTrailUC := get_knowledge_trail_usecase.NewGetKnowledgeTrailUsecase(sovereignCli, trailThumbnailGw)
	resolveTrailBranchUC := resolve_trail_branch_usecase.NewResolveTrailBranchUsecase(sovereignCli)
	emitTrailOutcomeUC := emit_trail_outcome_usecase.NewEmitTrailOutcomeUsecase(sovereignCli)
	// Trail search (Wave 9, D25): reuses the existing search-indexer article
	// index (no new index) and narrows the trail spine via sovereign's
	// GetTrailFootprints filter_item_keys — no sovereign→Meilisearch coupling.
	searchTrailUC := search_trail_usecase.NewSearchTrailUsecase(infra.SearchIndexerDriver, sovereignCli, trailThumbnailGw)
	// Item-anchored branches (Wave 10, D26): the patch-exit surface shown at
	// the article read-end, reusing the same sovereign client as every other
	// trail read.
	getItemBranchesUC := get_item_branches_usecase.NewGetItemBranchesUsecase(sovereignCli)
	trackHomeSeenUC := track_home_seen_usecase.NewTrackHomeSeenUsecase(sovereignCli, featureFlagGw)
	trackHomeActionUC := track_home_action_usecase.NewTrackHomeActionUsecase(sovereignCli, sovereignCli, featureFlagGw, sovereignCli, sovereignCli, sovereignCli, articleURLLookupGw).
		WithArticleStatusPort(infra.ReadStateGateway)
	slog.Info("track_home_action_article_status_sync_enabled")
	recordReadingEventsUC := record_reading_events_usecase.NewRecordReadingEventsUsecase(
		sovereignCli,
		articleURLLookupGw,
		infra.ReadStateGateway,
		time.Now,
	)
	queueArticleUC := reading_queue_usecase.NewQueueArticleUsecase(
		sovereignCli,
		sovereignCli,
		articleURLLookupGw,
		infra.ArticleBatchGateway,
		trailThumbnailGw,
		cfg.ReadingQueue.Cap,
		cfg.ReadingQueue.TTLHours,
		time.Now,
	)
	unqueueArticleUC := reading_queue_usecase.NewUnqueueArticleUsecase(sovereignCli, time.Now)
	getReadTodayQueueUC := reading_queue_usecase.NewGetReadTodayQueueUsecase(
		sovereignCli,
		sovereignCli,
		infra.ArticleBatchGateway,
		trailThumbnailGw,
		cfg.ReadingQueue.Cap,
		time.Now,
	)
	slog.Info("reading_queue_enabled", "cap", cfg.ReadingQueue.Cap, "ttl_hours", cfg.ReadingQueue.TTLHours)
	readingThemeGw := reading_theme_gateway.NewGateway(sovereignCli)
	listThemesUC := reading_theme_usecase.NewListThemesUsecase(readingThemeGw)
	recordThemeOpenedUC := reading_theme_usecase.NewRecordThemeOpenedUsecase(sovereignCli, time.Now)
	readingCurationGw := reading_curation_gateway.NewGateway(sovereignCli)
	saveAnnotationUC := reading_curation_usecase.NewSaveArticleAnnotationUsecase(sovereignCli, time.Now)
	deleteAnnotationUC := reading_curation_usecase.NewDeleteArticleAnnotationUsecase(sovereignCli, time.Now)
	listAnnotationsUC := reading_curation_usecase.NewListArticleAnnotationsUsecase(readingCurationGw)
	curateThemeItemUC := reading_curation_usecase.NewCurateThemeItemUsecase(sovereignCli, time.Now)
	removeThemeCurationUC := reading_curation_usecase.NewRemoveThemeCurationUsecase(sovereignCli, time.Now)
	listThemeCurationsUC := reading_curation_usecase.NewListThemeCurationsUsecase(readingCurationGw)
	slog.Info("reading_curation_usecases_enabled")

	readingConnections, err := config.ParseReadingConnections(cfg.ReadingConnections)
	if err != nil {
		panic("reading connections configuration invalid: " + err.Error())
	}
	revisitDeps := reading_curation_usecase.RevisitDeps{
		Takeaways: readingCurationGw,
		Themes:    readingCurationGw,
		Articles:  articleURLLookupGw,
		Now:       time.Now,
		Lane: reading_curation_usecase.RevisitLaneConfig{
			Enabled:          readingConnections.Enabled,
			ThresholdVersion: readingConnections.ThresholdVersion,
		},
	}
	connectionsDeps := reading_curation_usecase.ConnectionsDeps{
		Gate: reading_curation_usecase.ConnectionsGate{
			Enabled:          readingConnections.Enabled,
			Representation:   readingConnections.Representation,
			MinSimilarity:    readingConnections.MinSimilarity,
			ThresholdVersion: readingConnections.ThresholdVersion,
		},
		Now: time.Now,
	}
	if readingConnections.Enabled {
		readingConnectionsReadGw := reading_connections_read_gateway.NewGateway(sovereignCli)
		revisitDeps.Connections = readingConnectionsReadGw
		revisitDeps.Reads = readingConnectionsReadGw
		candidateSimilarityGw, err := rag_gateway.NewCandidateSimilarityGateway(cfg.Rag.OrchestratorURL, newRagClientOptions(cfg)...)
		if err != nil {
			panic("reading connections enabled but the candidate similarity gateway could not be built: " + err.Error())
		}
		connectionsDeps.Reads = readingConnectionsReadGw
		connectionsDeps.Connections = readingConnectionsReadGw
		connectionsDeps.Similarity = candidateSimilarityGw
		connectionsDeps.Append = sovereignCli
		connectionsDeps.Takeaways = readingCurationGw
		connectionsDeps.Articles = articleURLLookupGw
	}
	slog.Info("reading_connections_wiring",
		"enabled", readingConnections.Enabled,
		"representation", readingConnections.Representation,
		"threshold_version", readingConnections.ThresholdVersion)
	listArticleConnectionsUC := reading_curation_usecase.NewListArticleConnectionsUsecase(connectionsDeps)
	judgeArticleConnectionUC := reading_curation_usecase.NewJudgeArticleConnectionUsecase(connectionsDeps)
	listRevisitTakeawaysUC := reading_curation_usecase.NewListRevisitTakeawaysUsecase(revisitDeps)
	listTakeawaysUC := reading_curation_usecase.NewListTakeawaysUsecase(readingCurationGw, readingCurationGw, articleURLLookupGw)
	hideTakeawayUC := reading_curation_usecase.NewHideTakeawayUsecase(sovereignCli, readingCurationGw, time.Now)
	resolveTakeawayQuestionUC := reading_curation_usecase.NewResolveTakeawayQuestionUsecase(sovereignCli, readingCurationGw, time.Now)
	slog.Info("reading_takeaway_usecases_enabled", "revisit_connections_lane", readingConnections.Enabled)
	appendKnowledgeEventUC := append_knowledge_event_usecase.NewAppendKnowledgeEventUsecase(sovereignCli)
	createSummaryVersionUC := create_summary_version_usecase.NewCreateSummaryVersionUsecase(versionGw, sovereignCli, versionGw)
	knowledgeBackfillUC := knowledge_backfill_usecase.NewUsecase(
		sovereignOperatorCli,
		sovereignOperatorCli,
		sovereignOperatorCli,
		sovereignOperatorCli,
		knowledgeBackfillGw, // ListBackfillArticlesPort (articles table in alt-db)
	)
	knowledgeURLBackfillUC := knowledge_url_backfill_usecase.NewUsecase(
		knowledgeBackfillGw,  // same articles source as TriggerBackfill
		sovereignOperatorCli, // AppendKnowledgeEventPort
	)
	knowledgeProjectionHealthUC := knowledge_projection_health_usecase.NewUsecase(
		sovereignOperatorCli,
		sovereignOperatorCli,
		sovereignOperatorCli,
		sovereignOperatorCli,
	)

	// Reproject, SLO, Audit
	//
	// No WithExecutor call: nothing currently advances a reproject run past
	// pending. ADR-000421 put that job in this service; ADR-000944 deleted it
	// while re-owning the projectors to knowledge-sovereign and did not name a
	// replacement, so the capability has been absent since 2026-07-15. Leaving
	// the declaration off is what makes StartReproject refuse instead of
	// recording work nobody will do. Whoever rebuilds the executor wires it
	// here by name.
	reprojectUC := knowledge_reproject_usecase.NewUsecase(
		sovereignOperatorCli,
		sovereignOperatorCli,
		sovereignOperatorCli,
		sovereignOperatorCli,
		sovereignOperatorCli,
		sovereignOperatorCli,
		sovereignOperatorCli,
		sovereignOperatorCli,
	).WithUpdateCheckpointPort(sovereignOperatorCli)
	// Rule 8: say the capability's state out loud at startup, so "the executor
	// was never rebuilt" is visible before an operator presses the button
	// rather than after a run has sat at pending for an hour.
	slog.Info("knowledge.reproject.executor.wiring",
		"enabled", reprojectUC.ExecutorWired(),
		"reason", "ADR-000944 removed the scheduled executor without naming a new owner; runs would stay pending",
		"effect", "StartReproject rejects with FAILED_PRECONDITION")
	slog.Info("knowledge.backfill.executor.wiring",
		"enabled", knowledgeBackfillUC.ExecutorWired(),
		"reason", "ADR-000944 removed the scheduled executor without naming a new owner; jobs would stay pending",
		"effect", "TriggerBackfill rejects with FAILED_PRECONDITION")
	sloUC := knowledge_slo_usecase.NewUsecase(sovereignOperatorCli)
	auditUC := knowledge_audit_usecase.NewUsecase(sovereignOperatorCli, sovereignOperatorCli)

	// System metrics: health check endpoints (config already applies defaults)
	sovereignMetricsURL := cfg.Sovereign.MetricsURL
	meiliURL := cfg.Meilisearch.Host
	healthEndpoints := []health_checker.ServiceEndpoint{
		{Name: "knowledge-sovereign", Endpoint: sovereignMetricsURL + "/health"},
		{Name: "meilisearch", Endpoint: meiliURL + "/health"},
	}
	healthChecker := health_checker.NewChecker(healthEndpoints)

	// Knowledge Sovereign admin dashboard operations (:9501 HTTP + Bearer token)
	sovereignAdminDriver := sovereign_admin_driver.NewClient(sovereignMetricsURL, cfg.Sovereign.AdminToken, nil)
	sovereignAdminGw := sovereign_admin_gateway.NewGateway(sovereignAdminDriver)
	sovereignAdminUC := sovereign_admin_usecase.NewSovereignAdminUsecase(sovereignAdminGw)
	slog.Info("sovereign_admin_usecase_enabled",
		"metrics_url", sovereignMetricsURL,
		"auth_enabled", cfg.Sovereign.AdminToken != "",
	)

	// RecallRail, Lens, Supersede.
	//
	// The rail's article fallback — what a candidate looked like when
	// knowledge_home_items has not caught up with it — comes from alt-data-hub
	// since ADR-000954 Wave 3 batch 6 (catalog §2.C). It was the last read
	// cmd/backend performed against its own pool, which is why this line used
	// to reach into the article module for a gateway wrapping alt_db.
	recallRailUC := recall_rail_usecase.NewRecallRailUsecase(sovereignCli, infra.ArticleRefGateway)
	recallSnoozeUC := recall_snooze_usecase.NewRecallSnoozeUsecase(sovereignCli, sovereignCli)
	recallDismissUC := recall_dismiss_usecase.NewRecallDismissUsecase(sovereignCli, sovereignCli)
	createLensUC := create_lens_usecase.NewCreateLensUsecase(sovereignCli, sovereignCli)
	updateLensUC := update_lens_usecase.NewUpdateLensUsecase(sovereignCli, sovereignCli)
	listLensesUC := list_lenses_usecase.NewListLensesUsecase(sovereignCli, sovereignCli)
	selectLensUC := select_lens_usecase.NewSelectLensUsecase(sovereignCli, sovereignCli, sovereignCli, sovereignCli)
	archiveLensUC := archive_lens_usecase.NewArchiveLensUsecase(sovereignCli, sovereignCli)

	// Knowledge Home metrics (optional, fail-open)
	var knowledgeHomeMetrics *altotel.KnowledgeHomeMetrics
	if m, err := altotel.NewKnowledgeHomeMetrics(); err != nil {
		slog.Warn("failed to initialize KnowledgeHomeMetrics, continuing without metrics", "error", err)
	} else {
		knowledgeHomeMetrics = m
	}

	// Wire metrics usecase (uses metrics snapshot from KnowledgeHomeMetrics)
	var metricsSnapshot *altotel.MetricsSnapshot
	if knowledgeHomeMetrics != nil {
		metricsSnapshot = knowledgeHomeMetrics.Snapshot
	}
	metricsGw := knowledge_metrics_gateway.NewGateway(metricsSnapshot)
	healthGw := knowledge_metrics_gateway.NewServiceHealthGateway(healthChecker)
	metricsUC := knowledge_metrics_usecase.NewUsecase(metricsGw, healthGw)

	return &KnowledgeModule{
		GetKnowledgeHomeUsecase:          getKnowledgeHomeUC,
		GetKnowledgeTrailUsecase:         getKnowledgeTrailUC,
		ResolveTrailBranchUsecase:        resolveTrailBranchUC,
		EmitTrailOutcomeUsecase:          emitTrailOutcomeUC,
		SearchTrailUsecase:               searchTrailUC,
		GetItemBranchesUsecase:           getItemBranchesUC,
		TrackHomeSeenUsecase:             trackHomeSeenUC,
		TrackHomeActionUsecase:           trackHomeActionUC,
		RecordReadingEventsUsecase:       recordReadingEventsUC,
		QueueArticleUsecase:              queueArticleUC,
		UnqueueArticleUsecase:            unqueueArticleUC,
		GetReadTodayQueueUsecase:         getReadTodayQueueUC,
		ListThemesUsecase:                listThemesUC,
		RecordThemeOpenedUsecase:         recordThemeOpenedUC,
		SaveArticleAnnotationUsecase:     saveAnnotationUC,
		DeleteArticleAnnotationUsecase:   deleteAnnotationUC,
		ListArticleAnnotationsUsecase:    listAnnotationsUC,
		CurateThemeItemUsecase:           curateThemeItemUC,
		RemoveThemeCurationUsecase:       removeThemeCurationUC,
		ListThemeCurationsUsecase:        listThemeCurationsUC,
		ListRevisitTakeawaysUsecase:      listRevisitTakeawaysUC,
		ListTakeawaysUsecase:             listTakeawaysUC,
		HideTakeawayUsecase:              hideTakeawayUC,
		ResolveTakeawayQuestionUsecase:   resolveTakeawayQuestionUC,
		ListArticleConnectionsUsecase:    listArticleConnectionsUC,
		JudgeArticleConnectionUsecase:    judgeArticleConnectionUC,
		ReadingConnections:               readingConnections,
		AppendKnowledgeEventUsecase:      appendKnowledgeEventUC,
		CreateSummaryVersionUsecase:      createSummaryVersionUC,
		KnowledgeBackfillUsecase:         knowledgeBackfillUC,
		KnowledgeURLBackfillUsecase:      knowledgeURLBackfillUC,
		KnowledgeProjectionHealthUsecase: knowledgeProjectionHealthUC,
		ReprojectUsecase:                 reprojectUC,
		SLOUsecase:                       sloUC,
		AuditUsecase:                     auditUC,
		MetricsUsecase:                   metricsUC,
		SovereignAdminUsecase:            sovereignAdminUC,

		RecallRailUsecase:    recallRailUC,
		RecallSnoozeUsecase:  recallSnoozeUC,
		RecallDismissUsecase: recallDismissUC,
		CreateLensUsecase:    createLensUC,
		UpdateLensUsecase:    updateLensUC,
		ListLensesUsecase:    listLensesUC,
		SelectLensUsecase:    selectLensUC,
		ArchiveLensUsecase:   archiveLensUC,

		FeatureFlagGateway: featureFlagGw,

		SovereignClient:         sovereignCli,
		SovereignOperatorClient: sovereignOperatorCli,

		KnowledgeHomeMetrics: knowledgeHomeMetrics,
	}
}
