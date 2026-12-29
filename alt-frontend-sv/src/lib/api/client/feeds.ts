import {
	type ConnectFeedItem,
	type ConnectFeedSource,
	type FeedInflowStatsResult,
	getAllFeeds,
	getFavoriteFeeds,
	getFeedInflowStats,
	getReadFeeds,
	getUnreadFeeds,
	listSubscriptions,
	markAsRead,
	type SetSubscriptionDailyCapResult,
	searchFeeds as searchFeedsConnect,
	setSubscriptionDailyCap,
} from "#lib/connect/feeds.js";
import { createKeepaliveTransport } from "#lib/connect/reading-transport.js";
import { createClientTransport } from "#lib/connect/transport-client.js";
import { decodeHtmlEntities } from "#lib/domain/feed/sanitize.js";
import { getLocalMidnight } from "#lib/reading/read-today-queue.svelte.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import type { FeedSearchResult, SearchFeedItem } from "#lib/schema/search.js";
import type {
	DetailedFeedStatsSummary,
	FeedStatsSummary,
	UnreadCountResponse,
} from "#lib/schema/stats.js";
import type { CursorResponse } from "#lib/server/feed-api.js";
import { serverMessage } from "#lib/utils/errorClassification.js";
import {
	generateExcerptFromDescription,
	normalizeUrl,
} from "#lib/utils/feed.js";
import { sanitizeHrefUrl } from "#lib/utils/urlSafety.js";

/**
 * ConnectFeedItem を RenderFeed に変換
 * バックエンドで既に sanitize/format 済みのデータを RenderFeed 形式に変換
 */
function connectFeedToRenderFeed(item: ConnectFeedItem): RenderFeed {
	const safeLink = sanitizeHrefUrl(item.link) ?? "";
	const description = decodeHtmlEntities(item.description);
	return {
		id: item.id,
		title: decodeHtmlEntities(item.title),
		description,
		link: safeLink,
		published: item.published, // Already formatted as "2h ago" etc.
		created_at: item.createdAt,
		author: item.author || undefined,
		// Article ID in the articles table - used to determine if mark-as-read is available
		articleId: item.articleId,
		// feeds.id - what the cards hand to ogImageResolver().resolve()
		feedId: item.feedId,
		isRead: item.isRead,
		// Generate display values from the already-sanitized data
		mergedTagsLabel: "", // Tags not available in Connect-RPC response
		normalizedUrl: normalizeUrl(safeLink),
		excerpt: generateExcerptFromDescription(description),
		ogImageProxyUrl: item.ogImageProxyUrl,
	};
}

/**
 * カーソルベースでフィードを取得（クライアントサイド）
 * Connect-RPC を使用
 */
export async function getFeedsWithCursorClient(
	cursor?: string,
	limit: number = 20,
	excludeFeedLinkIds?: string[],
): Promise<CursorResponse<RenderFeed>> {
	const transport = createClientTransport();
	const response = await getUnreadFeeds(
		transport,
		cursor,
		limit,
		undefined,
		excludeFeedLinkIds,
	);

	return {
		data: response.data.map(connectFeedToRenderFeed),
		next_cursor: response.nextCursor,
		has_more: response.hasMore,
	};
}

/**
 * 全フィード（既読＋未読）をカーソルベースで取得（クライアントサイド）
 * Connect-RPC を使用
 */
export async function getAllFeedsWithCursorClient(
	cursor?: string,
	limit: number = 20,
	excludeFeedLinkIds?: string[],
): Promise<CursorResponse<RenderFeed>> {
	const transport = createClientTransport();
	const response = await getAllFeeds(
		transport,
		cursor,
		limit,
		excludeFeedLinkIds,
	);

	return {
		data: response.data.map(connectFeedToRenderFeed),
		next_cursor: response.nextCursor,
		has_more: response.hasMore,
	};
}

/**
 * お気に入りフィードをカーソルベースで取得（クライアントサイド）
 * Connect-RPC を使用
 */
export async function getFavoriteFeedsWithCursorClient(
	cursor?: string,
	limit: number = 20,
): Promise<CursorResponse<RenderFeed>> {
	const transport = createClientTransport();
	const response = await getFavoriteFeeds(transport, cursor, limit);

	return {
		data: response.data.map(connectFeedToRenderFeed),
		next_cursor: response.nextCursor,
		has_more: response.hasMore,
	};
}

/**
 * フィードを既読にする（クライアントサイド）
 * Connect-RPC を使用
 */
export async function updateFeedReadStatusClient(
	feedUrl: string,
	options?: { keepalive?: boolean },
): Promise<void> {
	const transport = options?.keepalive
		? createKeepaliveTransport()
		: createClientTransport();
	await markAsRead(transport, feedUrl);
}

/**
 * カーソルベースで既読フィードを取得（クライアントサイド）
 * Connect-RPC を使用
 */
export async function getReadFeedsWithCursorClient(
	cursor?: string,
	limit: number = 32,
): Promise<CursorResponse<RenderFeed>> {
	const transport = createClientTransport();
	const response = await getReadFeeds(transport, cursor, limit);

	return {
		data: response.data.map(connectFeedToRenderFeed),
		next_cursor: response.nextCursor,
		has_more: response.hasMore,
	};
}

/**
 * フィードを検索（クライアントサイド）
 * Connect-RPC を使用（offsetベースのページネーション）
 */
export async function searchFeedsClient(
	query: string,
	cursor?: number, // Offset for pagination (integer)
	limit: number = 20,
): Promise<FeedSearchResult> {
	try {
		const transport = createClientTransport();
		const response = await searchFeedsConnect(transport, query, cursor, limit);

		// Convert ConnectFeedItem[] to SearchFeedItem[]
		const results: SearchFeedItem[] = response.data.map((item) => ({
			title: item.title,
			description: item.description,
			link: sanitizeHrefUrl(item.link) ?? "",
			published: item.published,
			created_at: item.createdAt,
			author: item.author ? { name: item.author } : undefined,
			article_id: item.articleId,
			tags: item.tags,
		}));

		return {
			results,
			error: null,
			next_cursor: response.nextCursor,
			has_more: response.hasMore,
		};
	} catch (error) {
		return {
			results: [],
			error: serverMessage(error),
			next_cursor: null,
			has_more: false,
		};
	}
}

/**
 * デスクトップ検索用: RenderFeed[] を直接返す
 * connectFeedToRenderFeed を使用し、id/tags/createdAt 等を保持
 */
export async function searchFeedsDesktopClient(
	query: string,
	cursor?: number,
	limit: number = 20,
): Promise<{
	data: RenderFeed[];
	error: string | null;
	next_cursor: number | null;
	has_more: boolean;
}> {
	try {
		const transport = createClientTransport();
		const response = await searchFeedsConnect(transport, query, cursor, limit);
		return {
			data: response.data.map(connectFeedToRenderFeed),
			error: null,
			next_cursor: response.nextCursor ?? null,
			has_more: response.hasMore,
		};
	} catch (error) {
		return {
			data: [],
			error: error instanceof Error ? error.message : "Search failed",
			next_cursor: null,
			has_more: false,
		};
	}
}

/**
 * フィードの統計情報を取得（クライアントサイド）
 * Connect-RPC を使用
 */
export async function getFeedStatsClient(): Promise<FeedStatsSummary> {
	const transport = createClientTransport();
	const { getFeedStats } = await import("#lib/connect/feeds.js");
	const response = await getFeedStats(transport);

	return {
		feed_amount: { amount: response.feedAmount },
		summarized_feed: { amount: response.summarizedFeedAmount },
	};
}

/**
 * フィードの詳細統計情報を取得（クライアントサイド）
 * Connect-RPC を使用
 */
export async function getDetailedFeedStatsClient(): Promise<DetailedFeedStatsSummary> {
	const transport = createClientTransport();
	const { getDetailedFeedStats } = await import("#lib/connect/feeds.js");
	const response = await getDetailedFeedStats(transport);

	return {
		feed_amount: { amount: response.feedAmount },
		total_articles: { amount: response.articleAmount },
		unsummarized_articles: { amount: response.unsummarizedFeedAmount },
	};
}

/**
 * 未読記事数を取得（クライアントサイド）
 * Connect-RPC を使用
 */
export async function getUnreadCountClient(): Promise<UnreadCountResponse> {
	const transport = createClientTransport();
	const { getUnreadCount } = await import("#lib/connect/feeds.js");
	const response = await getUnreadCount(transport, getLocalMidnight());

	return {
		count: response.count,
	};
}

// =============================================================================
// Subscription Management (Client-side)
// =============================================================================

/**
 * 購読ソース一覧を取得（クライアントサイド）
 * Connect-RPC を使用
 */
export async function listSubscriptionsClient(): Promise<ConnectFeedSource[]> {
	const transport = createClientTransport();
	return listSubscriptions(transport);
}

/**
 * フィードソースを購読（クライアントサイド）
 * Connect-RPC を使用
 */
export async function subscribeClient(feedLinkId: string): Promise<string> {
	const transport = createClientTransport();
	const { subscribe } = await import("#lib/connect/feeds.js");
	return subscribe(transport, feedLinkId);
}

/**
 * フィードソースの購読を解除（クライアントサイド）
 * Connect-RPC を使用
 */
export async function unsubscribeClient(feedLinkId: string): Promise<string> {
	const transport = createClientTransport();
	const { unsubscribe } = await import("#lib/connect/feeds.js");
	return unsubscribe(transport, feedLinkId);
}

/**
 * 購読中フィードの直近30日流入・読了統計を取得（クライアントサイド）
 */
export async function getFeedInflowStatsClient(): Promise<FeedInflowStatsResult> {
	const transport = createClientTransport();
	return getFeedInflowStats(transport);
}

/**
 * 購読フィードの日次未読上限を設定または解除（クライアントサイド）
 */
export async function setSubscriptionDailyCapClient(
	feedLinkId: string,
	dailyCap?: number,
): Promise<SetSubscriptionDailyCapResult> {
	const transport = createClientTransport();
	return setSubscriptionDailyCap(transport, feedLinkId, dailyCap);
}
