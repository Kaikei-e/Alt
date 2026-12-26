/**
 * クライアントサイドAPI呼び出しのエントリーポイント
 * 各モジュールから必要な関数を再エクスポート
 */

// 記事関連のAPI
export {
	type ArticleSummaryItem,
	archiveContentClient,
	batchPrefetchImagesClient,
	type FeedContentOnTheFlyResponse,
	type FetchArticleSummaryResponse,
	getArticleSummaryClient,
	getFeedContentOnTheFlyClient,
	type MessageResponse,
	registerFavoriteFeedClient,
	removeFavoriteFeedClient,
	type SummarizeArticleResponse,
	summarizeArticleClient,
} from "./articles";
// 共通のAPI呼び出しロジック
export { callClientAPI } from "./core";
// フィードリンク管理関連のAPI
export {
	deleteFeedLinkClient,
	listFeedLinksClient,
	registerRssFeedClient,
} from "./feedLinks";
// フィード関連のAPI
export {
	getFavoriteFeedsWithCursorClient,
	getFeedInflowStatsClient,
	getFeedsWithCursorClient,
	getReadFeedsWithCursorClient,
	listSubscriptionsClient,
	searchFeedsClient,
	setSubscriptionDailyCapClient,
	subscribeClient,
	unsubscribeClient,
	updateFeedReadStatusClient,
} from "./feeds";
// OPML Import/Export
export { exportOPMLClient, importOPMLClient, opmlFileName } from "./opml";
// NOTE: Recap API migrated to Connect-RPC (see src/lib/connect/recap.ts)
// Tag Trail関連のAPI
export {
	getArticlesByTagClient,
	getArticleTagsClient,
	getFeedTagsByIdClient,
	getRandomSubscriptionClient,
} from "./tagTrail";
