/**
 * Connect-RPC client exports for alt-frontend-sv
 *
 * NOTE: Server-side transport (createServerTransport) must be imported directly
 * from "#lib/connect/transport-server.js" to avoid bundling $app/env/private
 * in browser code.
 */

// Re-export generated Morning Letter types for consumers
export type {
	MorningLetterBody,
	MorningLetterDocument,
	MorningLetterSection,
	MorningLetterSourceProto,
	MorningLetterSourceType,
} from "#lib/gen/alt/morning_letter/v2/morning_letter_pb.js";
// ArticleService client (Phase 4)
export {
	type ArchiveArticleResult,
	type ArticleCursorResponse,
	archiveArticle,
	type ConnectArticleItem,
	createArticleClient,
	type FetchArticleContentResult,
	fetchArticleContent,
	// Tag Trail (ADR-169)
	fetchArticlesByTag,
	fetchArticlesCursor,
	fetchArticleTags,
	fetchRandomFeed,
	// Tag Verse (Tag Cloud)
	fetchTagCloud,
	type RandomFeed,
	type StreamArticleTagsResponseType,
	type StreamingStreamArticleTagsResponse,
	// Streaming Tag Trail
	streamArticleTags,
	type TagCloudItem,
	type TagTrailArticle,
	type TagTrailArticlesResponse,
	type TagTrailTag,
} from "./articles";
// AugurService client (RAG-powered Chat)
export {
	type AugurChatMessage,
	type AugurCitation,
	type AugurContextItem,
	type AugurConversationSummary,
	type AugurStoredConversation,
	type AugurStoredMessage,
	type AugurStreamOptions,
	type AugurStreamResult,
	createAugurClient,
	deleteAugurConversation,
	getAugurConversation,
	listAugurConversations,
	type RetrieveContextOptions,
	retrieveAugurContext,
	streamAugurChat,
	streamAugurChatAsync,
} from "./augur";
// FeedService client
export {
	type ConnectFeedItem,
	type ConnectFeedSource,
	createFeedClient,
	type DetailedFeedStats,
	type FeedCursorResponse,
	type FeedInflowStatItem,
	type FeedInflowStatsResult,
	type FeedSearchResponse,
	type FeedStats,
	getDetailedFeedStats,
	getFavoriteFeeds,
	getFeedInflowStats,
	// Phase 1: Stats
	getFeedStats,
	getReadFeeds,
	getUnreadCount,
	// Phase 2: Feed List
	getUnreadFeeds,
	listSubscriptions,
	type MarkAsReadResult,
	// Phase 7: Mark As Read
	markAsRead,
	type SetSubscriptionDailyCapResult,
	type StreamingFeedStats,
	type StreamSummarizeChunk,
	type StreamSummarizeOptions,
	type StreamSummarizeResult,
	type StreamTranslateChunk,
	type StreamTranslateOptions,
	type StreamTranslateResult,
	// Phase 3: Search
	searchFeeds,
	setSubscriptionDailyCap,
	streamFeedStats,
	// Phase 6: Streaming Summarize
	streamSummarize,
	streamSummarizeWithAbort,
	streamTranslateWithAbort,
	type UnreadCount,
} from "./feeds";
// GlobalSearchService client
export {
	type ArticleSectionData,
	createGlobalSearchClient,
	type GlobalArticleHitData,
	type GlobalRecapHitData,
	type GlobalSearchOptions,
	type GlobalSearchResult,
	type GlobalTagHitData,
	type RecapSectionData,
	searchEverything,
	type TagSectionData,
} from "./global_search";
// KnowledgeHomeService client
export {
	createKnowledgeHomeClient,
	createLens,
	deleteLens,
	type FeatureFlagData,
	getKnowledgeHome,
	type KnowledgeHomeItemData,
	type KnowledgeHomeResult,
	type LensData,
	type LensVersionData,
	type ListLensesResult,
	listLenses,
	type RecallCandidateData,
	type RecallReasonData,
	type ServiceQuality,
	type StreamHomeUpdate,
	type SupersedeInfoData,
	selectLens,
	type TodayDigestData,
	trackHomeAction,
	trackHomeItemsSeen,
	type WhyReasonData,
} from "./knowledge_home";
// KnowledgeHomeAdminService client
export {
	type AlertSummaryData,
	type BackfillJobData,
	compareReproject,
	type FeatureFlagsConfigData,
	getFeatureFlags,
	getProjectionHealth,
	getSLOStatus,
	type KnowledgeHomeAdminData,
	listReprojectRuns,
	type ProjectionHealthData,
	pauseBackfill,
	type ReprojectDiffSummaryData,
	type ReprojectRunData,
	resumeBackfill,
	rollbackReproject,
	type SLIStatusData,
	type SLOStatusData,
	startReproject,
	swapReproject,
	triggerBackfill,
} from "./knowledge_home_admin";
// MorningLetterService client (Time-bounded RAG Chat)
export {
	createMorningLetterClient,
	// MorningLetterReadService (Document-oriented read APIs)
	getLatestLetter,
	getLetterByDate,
	getLetterEnrichment,
	getLetterSources,
	type MorningLetterChatMessage,
	type MorningLetterCitation,
	type MorningLetterMeta,
	type MorningLetterStreamOptions,
	type MorningLetterStreamResult,
	type MorningLetterTimeWindow,
	regenerateLatestLetter,
	streamMorningLetterChat,
	streamMorningLetterChatAsync,
} from "./morning_letter";
export {
	createReadingClient,
	getTheme,
	listThemes,
	type ReadingClient,
	type ReadingEvent,
	type ReadingEventInput,
	ReadingSurface,
	type RecordReadingEventsResult,
	type RecordThemeOpenedOptions,
	recordReadingEvents,
	recordThemeOpened,
	type ThemePageData,
	type ThemeSentenceItem,
	type ThemeSourceItem,
	type ThemeSummaryItem,
	type ThemeTimelineItem,
	type ThemeVersionItem,
} from "./reading";
export {
	createKeepaliveTransport,
	getReadingTransport,
} from "./reading-transport";
// RecapService client
export {
	createRecapClient,
	type DegradationReason,
	getThreeDayRecap,
	getTopicCards,
	type RecapCard,
	type RecapCardSource,
	type RecapCardsJob,
	type RecapGenreWithReferences,
	type RecapReference,
	type RecapSearchResultItem,
	type RecapSummaryWithReferences,
	type SurfaceRun,
	type SurfaceStatus,
	searchRecaps,
	searchRecapsByTag,
	type TopicCardsResponse,
} from "./recap";
// RSSService client (Phase 5)
export {
	createRSSClient,
	type DeleteRSSFeedLinkResult,
	deleteRSSFeedLink,
	type ListRSSFeedLinksResult,
	listRSSFeedLinks,
	type RegisterFavoriteFeedResult,
	type RegisterRSSFeedResult,
	type RSSFeedLink,
	registerFavoriteFeed,
	registerRSSFeed,
} from "./rss";
// Streaming Adapter (Connect-RPC to Renderer bridge)
export {
	type StreamSummarizeAdapterOptions,
	type StreamSummarizeAdapterResult,
	type StreamTranslateAdapterOptions,
	type StreamTranslateAdapterResult,
	streamSummarizeWithAbortAdapter,
	streamSummarizeWithRenderer,
	streamTranslateWithAbortAdapter,
} from "./streamingAdapter";
// Client-side transport (safe for browser)
export { createClientTransport } from "./transport-client";
// TTSService client
export {
	type SpeechChunk,
	type SynthesizeSpeechStreamOptions,
	synthesizeSpeechStream,
} from "./tts";
