/**
 * ArticleService client for Connect-RPC
 *
 * Provides type-safe methods to call ArticleService endpoints.
 */

import type { Client, Transport } from "@connectrpc/connect";
import { createClient } from "@connectrpc/connect";
import {
	decodeHtmlEntities,
	stripHtmlToText,
} from "#lib/domain/feed/sanitize.js";
import {
	type ArchiveArticleResponse,
	ArticleService,
	type BatchPrefetchArticleContentResponse,
	type BatchPrefetchImagesResponse,
	type FetchArticleContentResponse,
	type FetchArticleSummaryResponse,
	type FetchArticlesByTagResponse,
	type FetchArticlesCursorResponse,
	type FetchArticleTagsResponse,
	type FetchRandomFeedResponse,
	type FetchTagCloudResponse,
	type ArticleSummaryItem as ProtoArticleSummaryItem,
	type ArticleTagItem as ProtoArticleTagItem,
	type ImageProxyInfo as ProtoImageProxyInfo,
	type TagCloudEdge as ProtoTagCloudEdge,
	type TagCloudItem as ProtoTagCloudItem,
	type TagTrailArticleItem as ProtoTagTrailArticleItem,
	type StreamArticleTagsResponse,
	StreamArticleTagsResponse_EventType,
} from "#lib/gen/alt/articles/v2/articles_pb.js";

/** Type-safe ArticleService client */
type ArticleClient = Client<typeof ArticleService>;

// =============================================================================
// Types
// =============================================================================

/**
 * Article content response
 */
export interface FetchArticleContentResult {
	url: string;
	content: string;
	articleId: string;
	ogImageUrl: string;
	ogImageProxyUrl: string;
	summaryUnavailable?: boolean;
}

/**
 * Archive article response
 */
export interface ArchiveArticleResult {
	message: string;
}

/**
 * What an id-only caller learns about an article: where it lives and what it
 * is called. An empty title is a data gap to render around — never a cue to
 * derive a headline from the URL.
 */
export interface ArticleSource {
	url: string;
	title: string;
}

/**
 * Article item from Connect-RPC (converted from proto)
 */
export interface ConnectArticleItem {
	id: string;
	title: string;
	url: string;
	content: string;
	publishedAt: string;
	tags: string[];
}

/**
 * Cursor response for articles
 */
export interface ArticleCursorResponse {
	data: ConnectArticleItem[];
	nextCursor: string | null;
	hasMore: boolean;
}

/**
 * Article summary item
 */
export interface ArticleSummaryItem {
	title: string;
	content: string;
	author: string;
	publishedAt: string;
	fetchedAt: string;
	sourceId: string;
}

/**
 * Article summary response
 */
export interface FetchArticleSummaryResult {
	matchedArticles: ArticleSummaryItem[];
	totalMatched: number;
	requestedCount: number;
}

// =============================================================================
// Tag Trail Types (ADR-167, ADR-168, ADR-169)
// =============================================================================

/**
 * Tag Trail article item
 * Note: feedTitle is optional for compatibility with schema TagTrailArticle
 */
export interface TagTrailArticle {
	id: string;
	title: string;
	link: string;
	publishedAt: string;
	feedTitle?: string;
}

/**
 * Tag Trail tag item
 * Note: createdAt is optional for compatibility with schema TagTrailTag
 */
export interface TagTrailTag {
	id: string;
	name: string;
	createdAt?: string;
}

/**
 * Random feed response
 * ADR-173: Includes tags for the feed's latest article (generated on-the-fly if not in DB)
 */
export interface RandomFeed {
	id: string;
	url: string;
	title: string;
	description: string;
	tags: TagTrailTag[];
	latestArticleId?: string;
}

/**
 * Tag Trail articles response with pagination
 */
export interface TagTrailArticlesResponse {
	articles: TagTrailArticle[];
	nextCursor: string | null;
	hasMore: boolean;
}

// =============================================================================
// Client Factory
// =============================================================================

/**
 * Creates an ArticleService client with the given transport.
 */
export function createArticleClient(transport: Transport): ArticleClient {
	return createClient(ArticleService, transport);
}

// =============================================================================
// API Functions
// =============================================================================

/** Deadline for one fire-and-forget warm batch. See batchPrefetchArticleContent. */
const PREFETCH_WARM_TIMEOUT_MS = 5_000;

/**
 * Fetches and extracts compliant article content via Connect-RPC.
 *
 * @param transport - The Connect transport to use
 * @param url - The article URL to fetch
 * @param signal - Optional AbortSignal to cancel the request
 * @param forceRefresh - Skip the server-side store and re-fetch from the origin
 * @param headers - Extra call headers. The only one Alt sets here is the
 *   in-process fetch-priority sentinel, chosen by the browser-side caller in
 *   `#lib/api/client/articles`; this module stays free of `transport-client`
 *   (and so of `$app/paths`) because the BFF imports it server-side.
 * @returns The fetched article content
 */
export async function fetchArticleContent(
	transport: Transport,
	url: string,
	signal?: AbortSignal,
	forceRefresh?: boolean,
	headers?: HeadersInit,
): Promise<FetchArticleContentResult> {
	const client = createArticleClient(transport);
	const response = (await client.fetchArticleContent(
		{ url, forceRefresh },
		{
			timeoutMs: 120_000,
			...(signal ? { signal } : {}),
			...(headers ? { headers } : {}),
		},
	)) as FetchArticleContentResponse;

	return {
		url: response.url,
		content: response.content,
		articleId: response.articleId,
		ogImageUrl: response.ogImageUrl,
		ogImageProxyUrl: response.ogImageProxyUrl,
		summaryUnavailable: Boolean(response.summaryUnavailable),
	};
}

/**
 * Archives an article for later reading via Connect-RPC.
 *
 * @param transport - The Connect transport to use
 * @param feedUrl - The article URL to archive
 * @param title - Optional title override
 * @returns The archive result message
 */
export async function archiveArticle(
	transport: Transport,
	feedUrl: string,
	title?: string,
): Promise<ArchiveArticleResult> {
	const client = createArticleClient(transport);
	const response = (await client.archiveArticle({
		feedUrl,
		title,
	})) as ArchiveArticleResponse;

	return {
		message: response.message,
	};
}

/**
 * Fetches articles with cursor-based pagination via Connect-RPC.
 *
 * @param transport - The Connect transport to use
 * @param cursor - Optional cursor for pagination (RFC3339 timestamp)
 * @param limit - Maximum number of items to return (default: 20)
 * @returns Articles with pagination info
 */
export async function fetchArticlesCursor(
	transport: Transport,
	cursor?: string,
	limit: number = 20,
): Promise<ArticleCursorResponse> {
	const client = createArticleClient(transport);
	const response = (await client.fetchArticlesCursor({
		cursor,
		limit,
	})) as FetchArticlesCursorResponse;

	return {
		data: response.data.map(convertProtoArticle),
		nextCursor: response.nextCursor ?? null,
		hasMore: response.hasMore,
	};
}

/**
 * Fetches article summaries for multiple URLs via Connect-RPC.
 *
 * @param transport - The Connect transport to use
 * @param feedUrls - List of feed URLs to fetch summaries for (max 50)
 * @returns Article summaries with metadata
 */
export async function fetchArticleSummary(
	transport: Transport,
	feedUrls: string[],
): Promise<FetchArticleSummaryResult> {
	const client = createArticleClient(transport);
	const response = (await client.fetchArticleSummary({
		feedUrls,
	})) as FetchArticleSummaryResponse;

	return {
		matchedArticles: response.matchedArticles.map(
			(item: ProtoArticleSummaryItem) => ({
				title: item.title,
				content: item.content,
				author: item.author,
				publishedAt: item.publishedAt,
				fetchedAt: item.fetchedAt,
				sourceId: item.sourceId,
			}),
		),
		totalMatched: response.totalMatched,
		requestedCount: response.requestedCount,
	};
}

// =============================================================================
// Helper Functions
// =============================================================================

/**
 * Convert proto ArticleItem to ConnectArticleItem.
 */
function convertProtoArticle(proto: {
	id: string;
	title: string;
	url: string;
	content: string;
	publishedAt: string;
	tags: string[];
}): ConnectArticleItem {
	return {
		id: proto.id,
		title: proto.title,
		url: proto.url,
		content: proto.content,
		publishedAt: proto.publishedAt,
		tags: proto.tags,
	};
}

// =============================================================================
// Image Proxy Types & Functions
// =============================================================================

/**
 * Image proxy info for an article
 */
export interface ImageProxyInfo {
	articleId: string;
	proxyUrl: string;
	isCached: boolean;
}

/**
 * Batch prefetch images for multiple articles via Connect-RPC.
 * Returns proxy URLs for OGP images.
 *
 * @param transport - The Connect transport to use
 * @param articleIds - Article IDs to prefetch images for (max 10)
 * @returns Proxy URL info for each article
 */
export async function batchPrefetchImages(
	transport: Transport,
	articleIds: string[],
): Promise<ImageProxyInfo[]> {
	const client = createArticleClient(transport);
	const response = (await client.batchPrefetchImages({
		articleIds,
	})) as BatchPrefetchImagesResponse;

	return response.images.map(
		(item: ProtoImageProxyInfo): ImageProxyInfo => ({
			articleId: item.articleId,
			proxyUrl: item.proxyUrl,
			isCached: item.isCached,
		}),
	);
}

// =============================================================================
// Article Content Prefetch (warm)
// =============================================================================

/**
 * Acceptance receipt for a warm batch. Every count describes a decision the
 * server took *before* it answered: what happened to the article afterwards is
 * deliberately not reported, because a client that could see it would start
 * waiting on it.
 */
export interface BatchPrefetchArticleContentResult {
	acceptedCount: number;
	shedCount: number;
	rejectedCount: number;
	skippedSameHostCount: number;
}

/**
 * Asks the server to warm the article bodies the caller believes the reader is
 * about to open, and returns before any publisher is contacted.
 *
 * This is a warm, not a fetch: it returns no content, it must never be awaited
 * on a path a reader is waiting on, and the caller must not resend a URL the
 * server shed. The server takes at most 5 URLs and at most one per host per
 * call, and does not retry — browser, BFF, alt-backend and publisher are four
 * hops, and a retry at each multiplies rather than adds.
 *
 * @param transport - The Connect transport to use
 * @param urls - Article URLs to warm, in the order the reader should reach them
 * @param headers - Extra call headers; see `fetchArticleContent`
 */
export async function batchPrefetchArticleContent(
	transport: Transport,
	urls: string[],
	headers?: HeadersInit,
): Promise<BatchPrefetchArticleContentResult> {
	const client = createArticleClient(transport);
	const response = (await client.batchPrefetchArticleContent(
		{ urls },
		{
			// Short on purpose. Nobody is waiting on the answer, and the whole
			// call is meant to return before any publisher is contacted, so a
			// warm that has not been acknowledged in this long is a warm whose
			// connection slot is better given back to the reader.
			timeoutMs: PREFETCH_WARM_TIMEOUT_MS,
			...(headers ? { headers } : {}),
		},
	)) as BatchPrefetchArticleContentResponse;

	return {
		acceptedCount: response.acceptedCount,
		shedCount: response.shedCount,
		rejectedCount: response.rejectedCount,
		skippedSameHostCount: response.skippedSameHostCount,
	};
}

// =============================================================================
// Tag Trail API Functions (ADR-167, ADR-168, ADR-169)
// =============================================================================

/**
 * Fetches articles by tag (ID or name) via Connect-RPC.
 * ADR-169: tag_name で横断検索、tag_id は後方互換性
 *
 * @param transport - The Connect transport to use
 * @param tagName - Tag name for cross-feed discovery (preferred)
 * @param tagId - Tag ID for backward compatibility
 * @param cursor - Optional cursor for pagination (RFC3339 timestamp)
 * @param limit - Maximum number of items to return (default: 20)
 * @returns Articles with pagination info
 */
export async function fetchArticlesByTag(
	transport: Transport,
	tagName?: string,
	tagId?: string,
	cursor?: string,
	limit = 20,
): Promise<TagTrailArticlesResponse> {
	const client = createArticleClient(transport);
	const response = (await client.fetchArticlesByTag({
		tagName,
		tagId,
		cursor,
		limit,
	})) as FetchArticlesByTagResponse;

	return {
		articles: response.articles.map(
			(item: ProtoTagTrailArticleItem): TagTrailArticle => ({
				id: item.id,
				title: item.title,
				link: item.link,
				publishedAt: item.publishedAt,
				feedTitle: item.feedTitle,
			}),
		),
		nextCursor: response.nextCursor ?? null,
		hasMore: response.hasMore,
	};
}

/**
 * Fetches tags for an article via Connect-RPC.
 *
 * @param transport - The Connect transport to use
 * @param articleId - The article ID to fetch tags for
 * @returns Tags for the article
 */
export async function fetchArticleTags(
	transport: Transport,
	articleId: string,
): Promise<TagTrailTag[]> {
	const client = createArticleClient(transport);
	const response = (await client.fetchArticleTags({
		articleId,
	})) as FetchArticleTagsResponse;

	return response.tags.map(
		(item: ProtoArticleTagItem): TagTrailTag => ({
			id: item.id,
			name: item.name,
			createdAt: item.createdAt,
		}),
	);
}

/**
 * Fetches a random feed for Tag Trail via Connect-RPC.
 * ADR-173: Response includes tags for the feed's latest article.
 *
 * @param transport - The Connect transport to use
 * @returns A random feed with tags
 */
export async function fetchRandomFeed(
	transport: Transport,
): Promise<RandomFeed> {
	const client = createArticleClient(transport);
	const response = (await client.fetchRandomFeed(
		{},
	)) as FetchRandomFeedResponse;

	return {
		id: response.id,
		url: response.url,
		title: decodeHtmlEntities(response.title),
		// This RPC sends the publisher's HTML, unlike the feed lists.
		description: stripHtmlToText(response.description),
		tags: (response.tags || []).map(
			(item: ProtoArticleTagItem): TagTrailTag => ({
				id: item.id,
				name: item.name,
				createdAt: item.createdAt,
			}),
		),
		latestArticleId: response.latestArticleId || undefined,
	};
}

// =============================================================================
// Streaming Tag Trail API Functions
// =============================================================================

/**
 * Event types for article tag streaming
 */
export type StreamArticleTagsResponseType =
	"cached" | "generating" | "completed" | "error";

/**
 * Streaming tag event payload
 */
export interface StreamingStreamArticleTagsResponse {
	articleId: string;
	tags: TagTrailTag[];
	eventType: StreamArticleTagsResponseType;
	message?: string;
}

/**
 * Maps proto EventType to string literal for easier handling.
 */
function mapEventType(
	protoEventType: StreamArticleTagsResponse_EventType,
): StreamArticleTagsResponseType {
	switch (protoEventType) {
		case StreamArticleTagsResponse_EventType.CACHED:
			return "cached";
		case StreamArticleTagsResponse_EventType.GENERATING:
			return "generating";
		case StreamArticleTagsResponse_EventType.COMPLETED:
			return "completed";
		case StreamArticleTagsResponse_EventType.ERROR:
			return "error";
		default:
			return "error";
	}
}

/**
 * Streams article tag updates via Connect-RPC Server Streaming.
 *
 * Returns cached tags immediately if available, otherwise streams
 * generation progress with heartbeats.
 *
 * @param transport - The Connect transport to use
 * @param articleId - The article ID to stream tags for
 * @param onEvent - Callback for each streaming event
 * @param onError - Optional error callback
 * @returns AbortController to cancel the stream
 *
 * @example
 * ```typescript
 * const abortController = streamArticleTags(
 *   transport,
 *   articleId,
 *   (event) => {
 *     if (event.eventType === 'cached' || event.eventType === 'completed') {
 *       setTags(event.tags);
 *     } else if (event.eventType === 'generating') {
 *       setIsGenerating(true);
 *     } else if (event.eventType === 'error') {
 *       setError(event.message);
 *     }
 *   },
 *   (error) => console.error('Stream error:', error),
 * );
 *
 * // On cleanup
 * onDestroy(() => abortController.abort());
 * ```
 */
export function streamArticleTags(
	transport: Transport,
	articleId: string,
	onEvent: (event: StreamingStreamArticleTagsResponse) => void,
	onError?: (error: Error) => void,
): AbortController {
	const client = createArticleClient(transport);
	const abortController = new AbortController();

	// Start streaming in background
	void (async () => {
		try {
			const stream = client.streamArticleTags(
				{ articleId },
				{ signal: abortController.signal },
			);

			for await (const rawEvent of stream) {
				const event = rawEvent as StreamArticleTagsResponse;
				const tags: TagTrailTag[] = event.tags.map(
					(item: ProtoArticleTagItem): TagTrailTag => ({
						id: item.id,
						name: item.name,
						createdAt: item.createdAt,
					}),
				);

				onEvent({
					articleId: event.articleId,
					tags,
					eventType: mapEventType(event.eventType),
					message: event.message,
				});
			}
		} catch (error) {
			// Check abort BEFORE logging to suppress navigation-related errors
			if (abortController.signal.aborted) {
				return;
			}
			if (onError && error instanceof Error) {
				onError(error);
			}
		}
	})();

	return abortController;
}

// =============================================================================
// Tag Verse API Functions (Tag Cloud)
// =============================================================================

/**
 * Tag cloud item representing a tag with its article count
 */
export interface TagCloudItem {
	tagName: string;
	articleCount: number;
	positionX: number;
	positionY: number;
	positionZ: number;
	clusterId: number;
}

export interface TagCloudEdge {
	sourceIndex: number;
	targetIndex: number;
	weight: number;
}

export interface TagCloudData {
	tags: TagCloudItem[];
	edges: TagCloudEdge[];
}

/**
 * Fetches tag cloud data for Tag Verse visualization via Connect-RPC.
 *
 * @param transport - The Connect transport to use
 * @param limit - Maximum number of tags to return (default: 300, max: 500)
 * @returns Tag cloud tags (sorted by article count descending) and co-occurrence edges
 */
export async function fetchTagCloud(
	transport: Transport,
	limit = 300,
): Promise<TagCloudData> {
	const client = createArticleClient(transport);
	const response = (await client.fetchTagCloud({
		limit,
	})) as FetchTagCloudResponse;

	const tags = response.tags.map(
		(item: ProtoTagCloudItem): TagCloudItem => ({
			tagName: item.tagName,
			articleCount: item.articleCount,
			positionX: item.positionX,
			positionY: item.positionY,
			positionZ: item.positionZ,
			clusterId: item.clusterId,
		}),
	);

	const count = tags.length;
	const edges: TagCloudEdge[] = response.edges
		.filter(
			(edge: ProtoTagCloudEdge) =>
				Number.isInteger(edge.sourceIndex) &&
				Number.isInteger(edge.targetIndex) &&
				edge.sourceIndex >= 0 &&
				edge.targetIndex >= 0 &&
				edge.sourceIndex < count &&
				edge.targetIndex < count &&
				edge.sourceIndex !== edge.targetIndex,
		)
		.map(
			(edge: ProtoTagCloudEdge): TagCloudEdge => ({
				sourceIndex: edge.sourceIndex,
				targetIndex: edge.targetIndex,
				weight: edge.weight,
			}),
		);

	return { tags, edges };
}

/**
 * Resolves the canonical external HTTPS source URL for an article id, scoped
 * to the caller's tenant via the JWT carried by the transport. Used by the
 * Knowledge Loop ACT workspace's Open recovery affordance when the
 * projection's actTargets[].source_url is empty (legacy entry, or
 * producer-side ADR-879 lookup miss).
 *
 * Throws on transport / Connect errors. The caller (BFF route) maps not_found
 * to HTTP 404 and invalid_argument to HTTP 400; everything else is 5xx.
 */
export async function getArticleSourceURL(
	transport: Transport,
	articleId: string,
): Promise<ArticleSource> {
	const client = createArticleClient(transport);
	const response = await client.getArticleSourceURL({ articleId });
	return { url: response.sourceUrl, title: response.title };
}
