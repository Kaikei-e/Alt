package di

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"alt/config"
	connectmiddleware "alt/connect/v2/middleware"
	"alt/domain"
	"alt/orchestrator/driver/preprocessor_connect"
	"alt/orchestrator/usecase/feed_inflow_stats_usecase"
	"alt/orchestrator/usecase/reading_theme_usecase"

	"github.com/google/uuid"
)

// NewBackendComponents is cmd/backend's composition root: the browser-facing
// REST listener, the user Connect-RPC listener, and the loopback operator
// listener.
//
// Compared with the pre-split container it deliberately does not build:
//
//   - KratosClient — only DataHubService.GetSystemUser reads it (cmd/datahub)
//   - EventPublisher — only DataHubService reads it (cmd/datahub)
//   - RecapArticlesUsecase / FetchRecentArticlesUsecase /
//     CreateTagSetVersionUsecase — data-plane reads served by cmd/datahub
//   - ConfigPort / RateLimiterPort / ErrorHandlerPort /
//     AppendKnowledgeEventUsecase — no consumer anywhere (plan R11)
//   - AltDBRepository, and any database pool at all — ADR-000954 Wave 3
//     batch 6 moved the last two reads (the Tag Trail's paging and the recall
//     rail's article fallback) onto alt-data-hub, so this root takes no pool
//     and there is nothing here to give one to
//
// Those are absent fields, not nil ones. A handler that reaches for them fails
// to compile, which is the strongest available form of "no silent fallback for
// unwired dependencies" (CLAUDE.md rule 8). For the database the guarantee is
// stronger still and is checked rather than asserted: cmd/backend's transitive
// dependency graph contains neither alt/shared/driver/alt_db nor pgx — see
// di/import_boundary_test.go.
//
// The catalog gateways are gone with the pool. They were the internal-looking
// components the backend kept, for RecallRailUsecase's article fallback, and
// that read is now a procedure (catalog §2.C).
func NewBackendComponents(cfg *config.Config) (*ApplicationComponents, error) {
	// 1. Infrastructure (shared deps)
	infra, err := newInfraModule(cfg)
	if err != nil {
		return nil, fmt.Errorf("infra module: %w", err)
	}

	// 2. Subscription module (needed by feed module for auto-subscribe)
	sub := newSubscriptionModule(infra)

	// 3. Feed module (depends on subscription module for auto-subscribe)
	feed := newFeedModule(infra, sub, slog.Default())

	// 4. RAG module (depends on feed)
	rag := newRAGModule(infra, feed)

	// 5a. Per-user quotas (the article module charges batch summarization to it)
	quotaCfg, err := config.LoadUserQuotaConfig()
	if err != nil {
		return nil, fmt.Errorf("user quota config: %w", err)
	}
	config.LogUserQuotaConfig(slog.Default(), quotaCfg)
	userQuotaLimiter, err := connectmiddleware.NewUserQuotaLimiter(quotaCfg, time.Now, slog.Default())
	if err != nil {
		return nil, fmt.Errorf("user quota limiter: %w", err)
	}

	// 5. Article module (depends on feed and the summarize quota)
	article, err := newArticleModule(infra, feed, userQuotaLimiter, userQuotaLimiter)
	if err != nil {
		return nil, fmt.Errorf("article module: %w", err)
	}

	// 6. Knowledge module (depends on article module)
	knowledge := newKnowledgeModule(infra, article)

	// Feed inflow stats combines alt-data-hub inflow counts with knowledge-sovereign
	// reading sources, so it is wired once both modules exist.
	feedInflowStatsUC := feed_inflow_stats_usecase.NewFeedInflowStatsUsecase(infra.FeedGateway, knowledge.SovereignClient)
	slog.Info("set_subscription_daily_cap_enabled")
	slog.Info("feed_inflow_stats_enabled",
		"sovereign_enabled", knowledge.SovereignClient.Enabled(),
		"window_days", domain.FeedInflowWindowDays,
	)

	// Wire two-way read/dismiss/open synchronization between Feeds and Knowledge Home
	dismissFromFeedFn := func(ctx context.Context, userID, tenantID uuid.UUID, itemKey string) error {
		return knowledge.TrackHomeActionUsecase.Execute(ctx, userID, tenantID, "dismiss", itemKey, `{"source":"feeds_mark_read"}`)
	}
	feed.ArticlesReadingStatusUsecase.WithHomeDismiss(infra.ArticleStoreGateway, dismissFromFeedFn)
	slog.Info("articles_reading_status_home_dismiss_enabled")
	feed.FeedsReadingStatusUsecase.WithHomeDismiss(infra.ArticleStoreGateway, dismissFromFeedFn)
	slog.Info("feeds_reading_status_home_dismiss_enabled")
	feed.RegisterFavoriteFeedUsecase.WithHomeOpen(infra.ArticleStoreGateway, func(ctx context.Context, userID, tenantID uuid.UUID, itemKey string) error {
		return knowledge.TrackHomeActionUsecase.Execute(ctx, userID, tenantID, "open", itemKey, `{"source":"favorite_feed"}`)
	})
	slog.Info("register_favorite_feed_home_open_enabled")

	// 7. Image module
	image := newImageModule(infra)

	// 8. Recap module
	recap := newRecapModule(infra)

	getThemeUC := reading_theme_usecase.NewGetThemeUsecase(recap.RecapGateway)
	slog.Info("reading_themes_enabled",
		"sovereign_enabled", knowledge.SovereignClient.Enabled(),
		"recap_worker_url", recap.RecapGateway.BaseURL(),
	)

	// 9. Search module (global federated search)
	search := newSearchModule(infra)

	// 10. Admin observability (gated by AdminMonitor.Enabled)
	adminMonitor := newAdminMonitorModule(infra.Config, slog.Default())

	preprocConnectClient, err := preprocessor_connect.NewConnectPreProcessorClient(infra.Config.PreProcessor.ConnectURL, "")
	if err != nil {
		return nil, fmt.Errorf("preprocessor connect client: %w", err)
	}

	return &ApplicationComponents{
		// Modules
		Infra:        infra,
		Feed:         feed,
		Article:      article,
		Knowledge:    knowledge,
		RAG:          rag,
		Image:        image,
		Recap:        recap,
		Search:       search,
		Subscription: sub,

		// ===== Backward-compat fields populated from modules =====

		// Ports (RAG)
		RagIntegration:   rag.RagAdapter,
		RagConnectClient: rag.RagConnectClient,
		StreamChatPort:   rag.StreamChatPort,

		// Feed usecases
		FetchSingleFeedUsecase:              feed.FetchSingleFeedUsecase,
		FetchFeedsListUsecase:               feed.FetchFeedsListUsecase,
		FetchFeedsListCursorUsecase:         feed.FetchFeedsListCursorUsecase,
		CachedFeedListUsecase:               feed.CachedFeedListUsecase,
		FetchReadFeedsListCursorUsecase:     feed.FetchReadFeedsListCursorUsecase,
		FetchFavoriteFeedsListCursorUsecase: feed.FetchFavoriteFeedsListCursorUsecase,
		RegisterFeedsUsecase:                feed.RegisterFeedsUsecase,
		RegisterFavoriteFeedUsecase:         feed.RegisterFavoriteFeedUsecase,
		RemoveFavoriteFeedUsecase:           feed.RemoveFavoriteFeedUsecase,
		ListFeedLinksUsecase:                feed.ListFeedLinksUsecase,
		ListFeedLinksWithHealthUsecase:      feed.ListFeedLinksWithHealthUsecase,
		FeedsReadingStatusUsecase:           feed.FeedsReadingStatusUsecase,
		ArticlesReadingStatusUsecase:        feed.ArticlesReadingStatusUsecase,
		FeedsSummaryUsecase:                 feed.FeedsSummaryUsecase,
		FeedAmountUsecase:                   feed.FeedAmountUsecase,
		UnsummarizedArticlesCountUsecase:    feed.UnsummarizedArticlesCountUsecase,
		SummarizedArticlesCountUsecase:      feed.SummarizedArticlesCountUsecase,
		TotalArticlesCountUsecase:           feed.TotalArticlesCountUsecase,
		TodayUnreadArticlesCountUsecase:     feed.TodayUnreadArticlesCountUsecase,
		TrendStatsUsecase:                   feed.TrendStatsUsecase,
		FeedSearchUsecase:                   feed.FeedSearchUsecase,
		FetchFeedTagsUsecase:                feed.FetchFeedTagsUsecase,
		FetchFeedTagsByIDUsecase:            feed.FetchFeedTagsByIDUsecase,
		FetchInoreaderSummaryUsecase:        feed.FetchInoreaderSummaryUsecase,
		FetchRandomSubscriptionUsecase:      feed.FetchRandomSubscriptionUsecase,
		ScrapingDomainUsecase:               feed.ScrapingDomainUsecase,
		ResolveArticleUsecase:               feed.ResolveArticleUsecase,

		// Article usecases
		ArticleUsecase:             article.ArticleUsecase,
		ArchiveArticleUsecase:      article.ArchiveArticleUsecase,
		FetchArticlesCursorUsecase: article.FetchArticlesCursorUsecase,
		FetchArticleTagsUsecase:    article.FetchArticleTagsUsecase,
		FetchArticlesByTagUsecase:  article.FetchArticlesByTagUsecase,
		FetchLatestArticleUsecase:  article.FetchLatestArticleUsecase,
		FetchArticleSummaryUsecase: article.FetchArticleSummaryUsecase,
		StreamArticleTagsUsecase:   article.StreamArticleTagsUsecase,
		ArticleSearchUsecase:       article.ArticleSearchUsecase,
		BatchArticleFetcher:        article.BatchArticleFetcher,
		FetchArticleGateway:        article.FetchArticleGateway,
		FetchTagCloudUsecase:       article.FetchTagCloudUsecase,
		GetArticleSourceURLUsecase: article.GetArticleSourceURLUsecase,

		PrefetchArticleUsecase: article.PrefetchArticleUsecase,
		PrefetchArticleProbe:   article.PrefetchArticleProbe,
		PrefetchHostSlots:      article.PrefetchHostSlots,
		PrefetchWiring:         article.PrefetchWiring,

		SummarizeArticleUsecase:      article.SummarizeArticleUsecase,
		FetchArticleSummariesUsecase: article.FetchArticleSummariesUsecase,
		PreProcessorSummarizeGateway: article.PreProcessorSummarizeGateway,

		// RAG usecases
		RetrieveContextUsecase: rag.RetrieveContextUsecase,
		AnswerChatUsecase:      rag.AnswerChatUsecase,
		MorningUsecase:         rag.MorningUsecase,
		MorningLetterUsecase:   rag.MorningLetterUsecase,

		// Image usecases
		ImageFetchUsecase:      image.ImageFetchUsecase,
		ImageProxyUsecase:      image.ImageProxyUsecase,
		ResolveOgImagesUsecase: image.ResolveOgImagesUsecase,

		// Recap / Dashboard usecases
		RecapUsecase:            recap.RecapUsecase,
		GetRecapJobsUsecase:     recap.GetRecapJobsUsecase,
		DashboardMetricsUsecase: recap.DashboardMetricsUsecase,

		// Subscription / OPML / CSRF usecases
		ListSubscriptionsUsecase:       sub.ListSubscriptionsUsecase,
		SubscribeUsecase:               sub.SubscribeUsecase,
		UnsubscribeUsecase:             sub.UnsubscribeUsecase,
		SetSubscriptionDailyCapUsecase: sub.SetSubscriptionDailyCapUsecase,
		FeedInflowStatsUsecase:         feedInflowStatsUC,
		ExportOPMLUsecase:              sub.ExportOPMLUsecase,
		ImportOPMLUsecase:              sub.ImportOPMLUsecase,
		CSRFTokenUsecase:               sub.CSRFTokenUsecase,

		// Service-to-service Connect-RPC clients
		PreProcessorConnectClient: preprocConnectClient,

		// Knowledge Home
		GetKnowledgeHomeUsecase:          knowledge.GetKnowledgeHomeUsecase,
		GetKnowledgeTrailUsecase:         knowledge.GetKnowledgeTrailUsecase,
		ResolveTrailBranchUsecase:        knowledge.ResolveTrailBranchUsecase,
		EmitTrailOutcomeUsecase:          knowledge.EmitTrailOutcomeUsecase,
		SearchTrailUsecase:               knowledge.SearchTrailUsecase,
		GetItemBranchesUsecase:           knowledge.GetItemBranchesUsecase,
		TrackHomeSeenUsecase:             knowledge.TrackHomeSeenUsecase,
		TrackHomeActionUsecase:           knowledge.TrackHomeActionUsecase,
		RecordReadingEventsUsecase:       knowledge.RecordReadingEventsUsecase,
		QueueArticleUsecase:              knowledge.QueueArticleUsecase,
		UnqueueArticleUsecase:            knowledge.UnqueueArticleUsecase,
		GetReadTodayQueueUsecase:         knowledge.GetReadTodayQueueUsecase,
		ListThemesUsecase:                knowledge.ListThemesUsecase,
		GetThemeUsecase:                  getThemeUC,
		RecordThemeOpenedUsecase:         knowledge.RecordThemeOpenedUsecase,
		SaveArticleAnnotationUsecase:     knowledge.SaveArticleAnnotationUsecase,
		DeleteArticleAnnotationUsecase:   knowledge.DeleteArticleAnnotationUsecase,
		ListArticleAnnotationsUsecase:    knowledge.ListArticleAnnotationsUsecase,
		CurateThemeItemUsecase:           knowledge.CurateThemeItemUsecase,
		RemoveThemeCurationUsecase:       knowledge.RemoveThemeCurationUsecase,
		ListThemeCurationsUsecase:        knowledge.ListThemeCurationsUsecase,
		ListRevisitTakeawaysUsecase:      knowledge.ListRevisitTakeawaysUsecase,
		ListTakeawaysUsecase:             knowledge.ListTakeawaysUsecase,
		HideTakeawayUsecase:              knowledge.HideTakeawayUsecase,
		ResolveTakeawayQuestionUsecase:   knowledge.ResolveTakeawayQuestionUsecase,
		ListArticleConnectionsUsecase:    knowledge.ListArticleConnectionsUsecase,
		JudgeArticleConnectionUsecase:    knowledge.JudgeArticleConnectionUsecase,
		ReadingConnections:               knowledge.ReadingConnections,
		CreateSummaryVersionUsecase:      knowledge.CreateSummaryVersionUsecase,
		FeatureFlagGateway:               knowledge.FeatureFlagGateway,
		KnowledgeBackfillUsecase:         knowledge.KnowledgeBackfillUsecase,
		KnowledgeURLBackfillUsecase:      knowledge.KnowledgeURLBackfillUsecase,
		KnowledgeProjectionHealthUsecase: knowledge.KnowledgeProjectionHealthUsecase,
		ReprojectUsecase:                 knowledge.ReprojectUsecase,
		SLOUsecase:                       knowledge.SLOUsecase,
		AuditUsecase:                     knowledge.AuditUsecase,
		MetricsUsecase:                   knowledge.MetricsUsecase,
		SovereignAdminUsecase:            knowledge.SovereignAdminUsecase,

		// RecallRail, Lens
		RecallRailUsecase:    knowledge.RecallRailUsecase,
		RecallSnoozeUsecase:  knowledge.RecallSnoozeUsecase,
		RecallDismissUsecase: knowledge.RecallDismissUsecase,
		CreateLensUsecase:    knowledge.CreateLensUsecase,
		UpdateLensUsecase:    knowledge.UpdateLensUsecase,
		ListLensesUsecase:    knowledge.ListLensesUsecase,
		SelectLensUsecase:    knowledge.SelectLensUsecase,
		ArchiveLensUsecase:   knowledge.ArchiveLensUsecase,

		// Knowledge Sovereign (all knowledge data access)
		SovereignClient: knowledge.SovereignClient,

		// Observability
		KnowledgeHomeMetrics: knowledge.KnowledgeHomeMetrics,

		// Admin observability
		AdminMonitor: adminMonitor,

		UserQuotaLimiter: userQuotaLimiter,
	}, nil
}
