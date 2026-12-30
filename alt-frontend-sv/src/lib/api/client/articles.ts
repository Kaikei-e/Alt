import type {
	ArticleSource,
	BatchPrefetchArticleContentResult,
} from "#lib/connect/articles.js";
import {
	type AltFetchPriority,
	createClientTransport,
	fetchPriorityHeaders,
} from "#lib/connect/transport-client.js";

/**
 * Safe HTML string type (server-sanitized)
 */
export type SafeHtmlString = string;

/**
 * Article summary item from API
 */
export interface ArticleSummaryItem {
	article_url: string;
	title: string;
	author?: string;
	content: SafeHtmlString;
	content_type: string;
	published_at: string;
	fetched_at: string;
	source_id: string;
}

/**
 * Fetch article summary response
 */
export interface FetchArticleSummaryResponse {
	matched_articles: ArticleSummaryItem[];
	total_matched: number;
	requested_count: number;
}

/**
 * Feed content on-the-fly response
 */
export interface FeedContentOnTheFlyResponse {
	content: SafeHtmlString;
	article_id: string;
	og_image_url: string;
	og_image_proxy_url: string;
	summary_unavailable?: boolean;
}

/**
 * Message response from API
 */
export interface MessageResponse {
	message: string;
}

/**
 * Summarize article response
 */
export interface SummarizeArticleResponse {
	success: boolean;
	summary: string;
	article_id: string;
	feed_url: string;
}

/**
 * Get article summary (クライアントサイド)
 * Connect-RPCを使用
 */
export async function getArticleSummaryClient(
	feedUrl: string,
): Promise<FetchArticleSummaryResponse> {
	const transport = createClientTransport();
	const { fetchArticleSummary } = await import("#lib/connect/articles.js");
	const response = await fetchArticleSummary(transport, [feedUrl]);

	// Convert camelCase to snake_case for API compatibility
	return {
		matched_articles: response.matchedArticles.map((item) => ({
			article_url: feedUrl,
			title: item.title,
			author: item.author || undefined,
			content: item.content,
			content_type: "text/html",
			published_at: item.publishedAt,
			fetched_at: item.fetchedAt,
			source_id: item.sourceId,
		})),
		total_matched: response.totalMatched,
		requested_count: response.requestedCount,
	};
}

const pendingFeedContent = new Map<
	string,
	Promise<FeedContentOnTheFlyResponse>
>();

/**
 * Get feed content on-the-fly (クライアントサイド)
 * Connect-RPC を使用
 * Callers that ask for a URL already in flight share that one request.
 */
export async function getFeedContentOnTheFlyClient(
	feedUrl: string,
	options?: {
		signal?: AbortSignal;
		forceRefresh?: boolean;
		/**
		 * Fetch priority for this one call. `"high"` for a body the reader is
		 * looking at, `"low"` for a lookahead. Omitted means "no hint", which
		 * is the browser's own default of `auto`.
		 */
		priority?: AltFetchPriority;
	},
): Promise<FeedContentOnTheFlyResponse> {
	if (options?.signal || options?.forceRefresh) {
		return requestFeedContent(feedUrl, options);
	}
	const pending = pendingFeedContent.get(feedUrl);
	if (pending !== undefined) return pending;

	const request = requestFeedContent(feedUrl, options).finally(() =>
		pendingFeedContent.delete(feedUrl),
	);
	pendingFeedContent.set(feedUrl, request);
	return request;
}

const ADOPTED_CONTENT_TIMEOUT_MS = 10_000;

/** Lets callers join a text that is already on its way with the page's own data. */
export function adoptFeedContent(
	feedUrl: string,
	arriving: Promise<FeedContentOnTheFlyResponse | null>,
): void {
	// SvelteKit never settles a streamed value when the connection is cut before it arrives.
	const cut = new Promise<null>((resolve) => {
		setTimeout(() => resolve(null), ADOPTED_CONTENT_TIMEOUT_MS);
	});
	const request = Promise.race([arriving, cut])
		.then((text) => text ?? requestFeedContent(feedUrl, { priority: "high" }))
		.finally(() => pendingFeedContent.delete(feedUrl));
	// A preloaded page may never be opened, and then nobody handles a failure.
	request.catch(() => {});
	pendingFeedContent.set(feedUrl, request);
}

async function requestFeedContent(
	feedUrl: string,
	options: Parameters<typeof getFeedContentOnTheFlyClient>[1],
): Promise<FeedContentOnTheFlyResponse> {
	const transport = createClientTransport();
	const { fetchArticleContent } = await import("#lib/connect/articles.js");
	const response = await fetchArticleContent(
		transport,
		feedUrl,
		options?.signal,
		options?.forceRefresh,
		options?.priority ? fetchPriorityHeaders(options.priority) : undefined,
	);

	return {
		content: response.content,
		article_id: response.articleId,
		og_image_url: response.ogImageUrl,
		og_image_proxy_url: response.ogImageProxyUrl,
		summary_unavailable: Boolean(response.summaryUnavailable),
	};
}

/**
 * Resolve an article's canonical source URL by id (server-side, via
 * GetArticleSourceURL). Used by id-only entry points such as the Knowledge Trail
 * spine, so the URL is looked up from the trusted store by id and never travels
 * in the client URL bar.
 */
export async function getArticleSourceURLClient(
	articleId: string,
): Promise<ArticleSource> {
	const transport = createClientTransport();
	const { getArticleSourceURL } = await import("#lib/connect/articles.js");
	return getArticleSourceURL(transport, articleId);
}

/**
 * Archive content (クライアントサイド)
 * Connect-RPC を使用
 */
export async function archiveContentClient(
	feedUrl: string,
	title?: string,
): Promise<MessageResponse> {
	const transport = createClientTransport();
	const { archiveArticle } = await import("#lib/connect/articles.js");
	const response = await archiveArticle(transport, feedUrl, title?.trim());

	return {
		message: response.message,
	};
}

/**
 * Batch prefetch OGP image proxy URLs (クライアントサイド)
 * Connect-RPC を使用
 */
export async function batchPrefetchImagesClient(
	articleIds: string[],
): Promise<{ articleId: string; proxyUrl: string; isCached: boolean }[]> {
	const transport = createClientTransport();
	const { batchPrefetchImages } = await import("#lib/connect/articles.js");
	return batchPrefetchImages(transport, articleIds);
}

/**
 * Ask the server to warm article bodies the reader is heading towards
 * (クライアントサイド). Connect-RPC を使用。
 *
 * Fire-and-forget by contract: the promise resolves to an acceptance receipt,
 * never to content, and the caller must not resend a URL the server shed. Only
 * `articlePrefetcher` should call this — it owns the cooldown state and the
 * per-URL ownership split that keeps a warm from racing the reader's own fetch.
 */
export async function batchPrefetchArticleContentClient(
	urls: string[],
): Promise<BatchPrefetchArticleContentResult> {
	const transport = createClientTransport();
	const { batchPrefetchArticleContent } = await import(
		"#lib/connect/articles.js"
	);
	return batchPrefetchArticleContent(
		transport,
		urls,
		fetchPriorityHeaders("low"),
	);
}

/**
 * Summarize article (クライアントサイド)
 * 内部的にConnect-RPC Server Streamingを使用し、全チャンクを収集してから返す
 */
export async function summarizeArticleClient(
	feedUrl: string,
): Promise<SummarizeArticleResponse> {
	const transport = createClientTransport();
	const { streamSummarize } = await import("#lib/connect/feeds.js");

	const result = await streamSummarize(transport, { feedUrl });

	return {
		success: true,
		summary: result.summary,
		article_id: result.articleId,
		feed_url: feedUrl,
	};
}

/**
 * Register favorite feed (クライアントサイド)
 * Connect-RPC を使用
 */
export async function registerFavoriteFeedClient(
	url: string,
): Promise<MessageResponse> {
	const transport = createClientTransport();
	const { registerFavoriteFeed } = await import("#lib/connect/rss.js");
	const response = await registerFavoriteFeed(transport, url);

	return {
		message: response.message,
	};
}

/**
 * Remove favorite feed (クライアントサイド)
 * Connect-RPC を使用
 */
export async function removeFavoriteFeedClient(
	url: string,
): Promise<MessageResponse> {
	const transport = createClientTransport();
	const { removeFavoriteFeed } = await import("#lib/connect/rss.js");
	const response = await removeFavoriteFeed(transport, url);

	return {
		message: response.message,
	};
}
