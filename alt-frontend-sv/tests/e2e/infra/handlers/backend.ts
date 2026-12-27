/**
 * Backend Mock Handlers
 * Handles REST v1 and Connect-RPC v2 API endpoints
 */

import http from "node:http";
import {
	CONNECT_ARTICLE_CONTENT,
	CONNECT_DETAILED_STATS,
	CONNECT_FEEDS_LAST_PAGE_RESPONSE,
	CONNECT_FEEDS_RESPONSE,
	CONNECT_READ_FEEDS_RESPONSE,
	CONNECT_TAG_TRAIL_ARTICLES,
	CONNECT_TAG_TRAIL_FEED,
	CONNECT_UNREAD_COUNT,
	DETAILED_FEED_STATS,
	FEED_STATS,
	FEEDS_RESPONSE,
	INITIAL_FEED_INFLOW_STATS,
	MOCK_CONNECT_FEEDS,
	type MockFeedInflowStat,
	RSS_FEED_LINKS,
	UNREAD_COUNT,
	VIEWED_FEEDS_RESPONSE,
} from "../data/feeds";
import {
	CONNECT_KNOWLEDGE_LOOP_ACT_RESPONSE,
	CONNECT_KNOWLEDGE_LOOP_CONTINUATION_ADVANCED_RESPONSE,
	CONNECT_KNOWLEDGE_LOOP_CONTINUATION_RESPONSE,
	CONNECT_KNOWLEDGE_LOOP_DECIDE_RESPONSE,
	CONNECT_KNOWLEDGE_LOOP_INTERNALIZED_RESPONSE,
	CONNECT_KNOWLEDGE_LOOP_NO_SOURCE_RESPONSE,
	CONNECT_KNOWLEDGE_LOOP_RECAP_RESPONSE,
	CONNECT_KNOWLEDGE_LOOP_RESPONSE,
	CONNECT_TRANSITION_LOOP_RESPONSE,
} from "../data/knowledge-loop";
import {
	AUGUR_CONNECT_MESSAGES,
	AUGUR_SSE_CHUNKS,
	CONNECT_MORNING_LETTER_DOCUMENT,
	CONNECT_MORNING_LETTER_STREAM_MESSAGES,
	CONNECT_RECAP_CARDS_RESPONSE,
	CONNECT_RECAP_RESPONSE,
	JOB_PROGRESS_RESPONSE,
} from "../data/recap";
import {
	buildConnectionFixtures,
	buildTakeawaySeed,
	CONNECTIONS_ORIGIN_ARTICLE_ID,
	type MockConnection,
	type MockTakeaway,
	REVISIT_INSIGHT_ID,
	REVISIT_QUESTION_ID,
	REVISIT_RELATED_ID,
} from "../data/takeaways";
import { createInitialThemesStore, type MockThemeRecord } from "../data/themes";

export const BACKEND_PORT = 4003;

/**
 * Log helper for Backend server
 */
function log(msg: string) {
	console.log(`[Mock Backend] ${msg}`);
}

/**
 * Read and JSON-parse a request body. Returns `{}` for an empty or unparseable
 * body so callers can treat "no cursor sent" and "first page" identically.
 */
function readJsonBody(
	req: http.IncomingMessage,
): Promise<Record<string, unknown>> {
	return new Promise((resolve) => {
		const chunks: Buffer[] = [];
		req.on("data", (chunk: Buffer) => chunks.push(chunk));
		req.on("end", () => {
			try {
				const raw = Buffer.concat(chunks).toString("utf-8");
				resolve(raw ? (JSON.parse(raw) as Record<string, unknown>) : {});
			} catch {
				resolve({});
			}
		});
		req.on("error", (err) => {
			log(`ERROR reading body (${req.method} ${req.url}): ${String(err)}`);
			resolve({});
		});
	});
}

function encodeConnectEnvelope(message: unknown, flags = 0x00): Buffer {
	const payload = Buffer.from(JSON.stringify(message), "utf-8");
	const envelope = Buffer.alloc(5 + payload.length);
	envelope[0] = flags;
	envelope.writeUInt32BE(payload.length, 1);
	payload.copy(envelope, 5);
	return envelope;
}

const UUID_PATTERN =
	/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const MIN_READ_DWELL_MS = 1000;

/**
 * Create the Backend mock server
 */
export function createBackendServer(): http.Server {
	const READ_TODAY_CAP = 7;
	const readTodayQueue = new Map<
		string,
		{
			articleId: string;
			title: string;
			url: string;
			sourceName: string;
			imageUrl: string;
			queuedAt: string;
			expiresAt: string;
		}
	>();
	const readArticles = new Set<string>();
	let themesStore: Map<string, MockThemeRecord> = createInitialThemesStore();
	const themeOpenedCalls: Array<{
		themeId: string;
		version: number;
		clientEventId: string;
		openedAt: string;
	}> = [];
	const articleAnnotations = new Map<
		string,
		{
			annotationId: string;
			articleId: string;
			stance: string;
			excerpt: string;
			note: string;
			createdAt: string;
		}
	>();
	const themeCurations = new Map<
		string,
		{
			curationId: string;
			themeId: string;
			kind: string;
			targetHash: string;
			targetText: string;
			userNote: string;
			augurConversationId: string;
			createdAt: string;
		}
	>();
	let curationSeq = 0;
	let takeawayStore: MockTakeaway[] = buildTakeawaySeed();
	let connectionStore: MockConnection[] = buildConnectionFixtures();
	const connectionJudgeCalls: Array<{
		originArticleId: string;
		targetArticleId: string;
		judgment: string;
	}> = [];

	function takeawayWire(t: MockTakeaway) {
		return {
			annotation: {
				annotationId: t.annotationId,
				articleId: t.articleId,
				stance: t.stance,
				excerpt: t.excerpt,
				note: t.note,
				createdAt: t.createdAt,
			},
			articleTitle: t.articleTitle,
			articleUrl: t.articleUrl,
			themeIds: t.themeIds,
			...(t.hiddenAt ? { hiddenAt: t.hiddenAt } : {}),
			...(t.resolvedAt ? { resolvedAt: t.resolvedAt } : {}),
			resolutionNote: t.resolutionNote,
		};
	}

	// Feed Inflow Stats & Daily Cap stateful store (isolated block for clean merges)
	const feedInflowStats = new Map<string, MockFeedInflowStat>(
		INITIAL_FEED_INFLOW_STATS.map((item) => [item.feedLinkId, { ...item }]),
	);
	const UUID_REGEX =
		/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

	async function handle(
		req: http.IncomingMessage,
		res: http.ServerResponse,
	): Promise<void> {
		const url = new URL(req.url ?? "/", `http://${req.headers.host}`);
		const path = url.pathname;

		log(`${req.method} ${path}`);

		// Health check
		if (path === "/health") {
			res.writeHead(200, { "Content-Type": "text/plain" });
			res.end("OK");
			return;
		}

		// The client may reuse the keep-alive socket before it finishes sending a chunked body if the mock answers first, so read the whole body before answering.
		const body = await readJsonBody(req);

		res.setHeader("Content-Type", "application/json");

		// =============================================================================
		// REST v1 Endpoints
		// =============================================================================

		// Feeds - cursor-based pagination
		if (
			path === "/api/v1/feeds/fetch/cursor" ||
			path === "/v1/feeds/fetch/cursor"
		) {
			res.writeHead(200);
			res.end(JSON.stringify(FEEDS_RESPONSE));
			return;
		}

		// Viewed feeds
		if (
			path === "/api/v1/feeds/fetch/viewed/cursor" ||
			path === "/v1/feeds/fetch/viewed/cursor"
		) {
			res.writeHead(200);
			res.end(JSON.stringify(VIEWED_FEEDS_RESPONSE));
			return;
		}

		// RSS Feed Link List
		if (
			path === "/api/v1/rss-feed-link/list" ||
			path === "/v1/rss-feed-link/list"
		) {
			res.writeHead(200);
			res.end(JSON.stringify(RSS_FEED_LINKS));
			return;
		}

		// Stats
		if (path === "/api/v1/feeds/stats" || path === "/v1/feeds/stats") {
			res.writeHead(200);
			res.end(JSON.stringify(FEED_STATS));
			return;
		}

		// Stats detailed
		if (
			path === "/api/v1/feeds/stats/detailed" ||
			path === "/v1/feeds/stats/detailed"
		) {
			res.writeHead(200);
			res.end(JSON.stringify(DETAILED_FEED_STATS));
			return;
		}

		// Unread count
		if (
			path === "/api/v1/feeds/count/unreads" ||
			path === "/v1/feeds/count/unreads"
		) {
			res.writeHead(200);
			res.end(JSON.stringify(UNREAD_COUNT));
			return;
		}

		// Mark as read
		if (path === "/api/v1/feeds/read" || path === "/v1/feeds/read") {
			res.writeHead(200);
			res.end(JSON.stringify({ ok: true }));
			return;
		}

		if (
			path === "/api/v1/generate/topic-cards" ||
			path === "/v1/generate/topic-cards"
		) {
			res.writeHead(202, { "Content-Type": "application/json" });
			res.end(
				JSON.stringify({
					job_id: "mock-cards-job-123",
					genres: [],
					status: "running",
				}),
			);
			return;
		}

		// Job progress dashboard (handles both /api/v1 and /v1 paths for recap-worker)
		if (
			path === "/api/v1/dashboard/job-progress" ||
			path.startsWith("/api/v1/dashboard/job-progress") ||
			path === "/v1/dashboard/job-progress" ||
			path.startsWith("/v1/dashboard/job-progress")
		) {
			res.writeHead(200);
			res.end(JSON.stringify(JOB_PROGRESS_RESPONSE));
			return;
		}

		// Augur chat (streaming SSE)
		if (path === "/api/v1/augur/chat" || path === "/v1/augur/chat") {
			res.writeHead(200, {
				"Content-Type": "text/event-stream",
				"Cache-Control": "no-cache",
				Connection: "keep-alive",
			});
			for (const chunk of AUGUR_SSE_CHUNKS) {
				res.write(chunk);
			}
			res.end();
			return;
		}

		// Article content
		if (
			path === "/api/v1/articles/content" ||
			path === "/v1/articles/content"
		) {
			res.writeHead(200);
			res.end(
				JSON.stringify({
					content: "<p>This is a mocked article content.</p>",
					article_id: "mock-article-id",
				}),
			);
			return;
		}

		// =============================================================================
		// Connect-RPC v2 Endpoints
		// =============================================================================

		// GetAllFeeds / GetUnreadFeeds — cursor-paginated.
		if (
			path === "/alt.feeds.v2.FeedService/GetAllFeeds" ||
			path === "/alt.feeds.v2.FeedService/GetUnreadFeeds"
		) {
			const cursor = typeof body.cursor === "string" ? body.cursor : "";
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(
				JSON.stringify(
					cursor ? CONNECT_FEEDS_LAST_PAGE_RESPONSE : CONNECT_FEEDS_RESPONSE,
				),
			);
			return;
		}

		// ResolveOgImages — on-demand og:image resolution.
		if (path === "/alt.feeds.v2.FeedService/ResolveOgImages") {
			const feedIds = Array.isArray(body.feedIds)
				? (body.feedIds as string[])
				: [];
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(
				JSON.stringify({
					images: [],
					unresolved: feedIds.map((feedId) => ({
						feedId,
						retryAfterSeconds: "0",
					})),
				}),
			);
			return;
		}

		// GetReadFeeds
		if (path === "/alt.feeds.v2.FeedService/GetReadFeeds") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify(CONNECT_READ_FEEDS_RESPONSE));
			return;
		}

		// MarkAsRead
		if (path === "/alt.feeds.v2.FeedService/MarkAsRead") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify({ message: "Feed marked as read" }));
			return;
		}

		// GetDetailedFeedStats
		if (path === "/alt.feeds.v2.FeedService/GetDetailedFeedStats") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify(CONNECT_DETAILED_STATS));
			return;
		}

		// GetUnreadCount
		if (path === "/alt.feeds.v2.FeedService/GetUnreadCount") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify(CONNECT_UNREAD_COUNT));
			return;
		}

		// StreamFeedStats (Connect-RPC streaming)
		if (path === "/alt.feeds.v2.FeedService/StreamFeedStats") {
			res.setHeader("Content-Type", "application/connect+json");
			res.setHeader("Connect-Content-Encoding", "identity");
			res.setHeader("Connect-Accept-Encoding", "identity");
			res.setHeader("Cache-Control", "no-cache, no-transform");
			res.writeHead(200);
			const msg = {
				feedAmount: String(CONNECT_DETAILED_STATS.feedAmount),
				unsummarizedFeedAmount: String(
					CONNECT_DETAILED_STATS.unsummarizedFeedAmount,
				),
				totalArticles: String(CONNECT_DETAILED_STATS.articleAmount),
				metadata: {
					timestamp: String(Math.floor(Date.now() / 1000)),
					isHeartbeat: false,
				},
			};
			res.write(encodeConnectEnvelope(msg));
			res.end(encodeConnectEnvelope({}, 0x02));
			return;
		}

		// FetchRandomFeed (ArticleService, not FeedService)
		if (path === "/alt.articles.v2.ArticleService/FetchRandomFeed") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify(CONNECT_TAG_TRAIL_FEED));
			return;
		}

		// FetchArticlesByTag
		if (path === "/alt.articles.v2.ArticleService/FetchArticlesByTag") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify(CONNECT_TAG_TRAIL_ARTICLES));
			return;
		}

		// StreamArticleTags (Connect-RPC streaming)
		if (path === "/alt.articles.v2.ArticleService/StreamArticleTags") {
			res.setHeader("Content-Type", "application/connect+json");
			res.setHeader("Connect-Content-Encoding", "identity");
			res.setHeader("Connect-Accept-Encoding", "identity");
			res.setHeader("Cache-Control", "no-cache, no-transform");
			res.writeHead(200);
			const msg = {
				articleId: "article-123",
				tags: [
					{ id: "tag-1", name: "AI", createdAt: "2026-01-01T00:00:00Z" },
					{
						id: "tag-2",
						name: "Machine Learning",
						createdAt: "2026-01-01T00:00:00Z",
					},
					{
						id: "tag-3",
						name: "Technology",
						createdAt: "2026-01-01T00:00:00Z",
					},
				],
				eventType: "EVENT_TYPE_COMPLETED",
			};
			res.write(encodeConnectEnvelope(msg));
			res.end(encodeConnectEnvelope({}, 0x02));
			return;
		}

		// FetchArticleContent
		if (path === "/alt.articles.v2.ArticleService/FetchArticleContent") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify(CONNECT_ARTICLE_CONTENT));
			return;
		}

		// GetConversation (Augur) — default empty shell so unmocked E2E
		// navigations settle instead of hanging on the SvelteKit proxy.
		// Specs that assert citation shape override this via page.route.
		if (path === "/alt.augur.v2.AugurService/GetConversation") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(
				JSON.stringify({
					id: "",
					title: "",
					createdAt: "2023-11-14T22:13:20Z",
					messages: [],
				}),
			);
			return;
		}

		// ListConversations (Augur)
		if (path === "/alt.augur.v2.AugurService/ListConversations") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(
				JSON.stringify({
					conversations: [],
					nextPageToken: "",
				}),
			);
			return;
		}

		// DeleteConversation (Augur)
		if (path === "/alt.augur.v2.AugurService/DeleteConversation") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify({}));
			return;
		}

		// StreamChat (Augur) - Connect-RPC streaming
		if (path === "/alt.augur.v2.AugurService/StreamChat") {
			res.setHeader("Content-Type", "application/connect+json");
			res.setHeader("Connect-Content-Encoding", "identity");
			res.setHeader("Connect-Accept-Encoding", "identity");
			res.setHeader("Cache-Control", "no-cache, no-transform");
			res.writeHead(200);
			for (const msg of AUGUR_CONNECT_MESSAGES) {
				res.write(encodeConnectEnvelope(msg));
			}
			res.end(encodeConnectEnvelope({}, 0x02));
			return;
		}

		// MorningLetterReadService endpoints
		if (
			path ===
				"/alt.morning_letter.v2.MorningLetterReadService/GetLatestLetter" ||
			path === "/alt.morning_letter.v2.MorningLetterReadService/GetLetterByDate"
		) {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify({ letter: CONNECT_MORNING_LETTER_DOCUMENT }));
			return;
		}

		if (
			path ===
			"/alt.morning_letter.v2.MorningLetterReadService/GetLetterSources"
		) {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify({ sources: [] }));
			return;
		}

		if (
			path ===
			"/alt.morning_letter.v2.MorningLetterReadService/GetLetterEnrichment"
		) {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify({ enrichments: [] }));
			return;
		}

		if (
			path ===
			"/alt.morning_letter.v2.MorningLetterReadService/RegenerateLatest"
		) {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(
				JSON.stringify({
					letter: CONNECT_MORNING_LETTER_DOCUMENT,
					regenerated: true,
					retryAfterSeconds: 3600,
				}),
			);
			return;
		}

		// MorningLetterService/StreamChat (Connect-RPC streaming)
		if (path === "/alt.morning_letter.v2.MorningLetterService/StreamChat") {
			res.setHeader("Content-Type", "application/connect+json");
			res.setHeader("Connect-Content-Encoding", "identity");
			res.setHeader("Connect-Accept-Encoding", "identity");
			res.setHeader("Cache-Control", "no-cache, no-transform");
			res.writeHead(200);
			for (const msg of CONNECT_MORNING_LETTER_STREAM_MESSAGES) {
				res.write(encodeConnectEnvelope(msg));
			}
			res.end(encodeConnectEnvelope({}, 0x02));
			return;
		}

		// StreamSummarize (FeedService) - Connect-RPC streaming with delayed chunks
		if (path === "/alt.feeds.v2.FeedService/StreamSummarize") {
			res.setHeader("Content-Type", "application/connect+json");
			res.setHeader("Connect-Content-Encoding", "identity");
			res.setHeader("Connect-Accept-Encoding", "identity");
			res.setHeader("Cache-Control", "no-cache, no-transform");
			res.writeHead(200);

			const messages = [
				{
					chunk: "First streamed sentence.",
					isFinal: false,
					articleId: "article-123",
					isCached: false,
				},
				{
					chunk: " Second streamed sentence.",
					isFinal: false,
					articleId: "article-123",
					isCached: false,
				},
				{
					chunk: " Final streamed sentence.",
					isFinal: false,
					articleId: "article-123",
					isCached: false,
				},
				{
					chunk: "",
					isFinal: true,
					articleId: "article-123",
					isCached: false,
					fullSummary:
						"First streamed sentence. Second streamed sentence. Final streamed sentence.",
				},
			];

			void (async () => {
				for (const [index, msg] of messages.entries()) {
					if (index > 0) {
						await new Promise((resolve) => setTimeout(resolve, 250));
					}
					res.write(encodeConnectEnvelope(msg));
				}
				res.end(encodeConnectEnvelope({}, 0x02));
			})();
			return;
		}

		// GetThreeDayRecap (Connect-RPC)
		if (path === "/alt.recap.v2.RecapService/GetThreeDayRecap") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify(CONNECT_RECAP_RESPONSE));
			return;
		}

		// GetTopicCards (Connect-RPC)
		if (path === "/alt.recap.v2.RecapService/GetTopicCards") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify(CONNECT_RECAP_CARDS_RESPONSE));
			return;
		}

		// GetKnowledgeLoop (Connect-RPC) — body-aware switch
		if (
			path === "/alt.knowledge.loop.v1.KnowledgeLoopService/GetKnowledgeLoop"
		) {
			const lensModeId =
				typeof body.lensModeId === "string" ? body.lensModeId : "default";
			let payload: unknown = CONNECT_KNOWLEDGE_LOOP_RESPONSE;
			if (lensModeId === "e2e-act") {
				payload = CONNECT_KNOWLEDGE_LOOP_ACT_RESPONSE;
			} else if (lensModeId === "e2e-no-source") {
				payload = CONNECT_KNOWLEDGE_LOOP_NO_SOURCE_RESPONSE;
			} else if (lensModeId === "e2e-decide") {
				payload = CONNECT_KNOWLEDGE_LOOP_DECIDE_RESPONSE;
			} else if (lensModeId === "e2e-recap") {
				payload = CONNECT_KNOWLEDGE_LOOP_RECAP_RESPONSE;
			} else if (lensModeId === "e2e-internalized") {
				payload = CONNECT_KNOWLEDGE_LOOP_INTERNALIZED_RESPONSE;
			} else if (lensModeId === "e2e-continuation") {
				payload = CONNECT_KNOWLEDGE_LOOP_CONTINUATION_RESPONSE;
			} else if (lensModeId === "e2e-continuation-advanced") {
				payload = CONNECT_KNOWLEDGE_LOOP_CONTINUATION_ADVANCED_RESPONSE;
			}
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify(payload));
			return;
		}

		// TransitionKnowledgeLoop (Connect-RPC)
		if (
			path ===
			"/alt.knowledge.loop.v1.KnowledgeLoopService/TransitionKnowledgeLoop"
		) {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify(CONNECT_TRANSITION_LOOP_RESPONSE));
			return;
		}

		// ReadingService (Connect-RPC)
		if (path === "/alt.reading.v1.ReadingService/RecordReadingEvents") {
			const events = Array.isArray(body.events)
				? (body.events as Array<Record<string, unknown>>)
				: [];
			const readArticleIds: string[] = [];
			const seenReadIds = new Set<string>();
			for (const evt of events) {
				const sessionEnded = evt?.sessionEnded as
					| {
							articleId?: unknown;
							reachedEnd?: unknown;
							activeDwellMs?: unknown;
					  }
					| undefined;
				if (!sessionEnded) continue;
				const articleId =
					typeof sessionEnded.articleId === "string"
						? sessionEnded.articleId.trim()
						: "";
				const dwellMs = Number(sessionEnded.activeDwellMs ?? 0);
				if (
					UUID_PATTERN.test(articleId) &&
					sessionEnded.reachedEnd === true &&
					Number.isFinite(dwellMs) &&
					dwellMs >= MIN_READ_DWELL_MS
				) {
					if (!seenReadIds.has(articleId)) {
						seenReadIds.add(articleId);
						readArticleIds.push(articleId);
					}
					const startedAt = Date.parse(String(evt.occurredAt)) - dwellMs;
					const queuedAt = readTodayQueue.get(articleId)?.queuedAt;
					if (queuedAt && Date.parse(queuedAt) <= startedAt) {
						readTodayQueue.delete(articleId);
					}
					readArticles.add(articleId);
				}
			}
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(
				JSON.stringify({
					accepted: events.length,
					duplicates: 0,
					readArticleIds,
				}),
			);
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/QueueArticle") {
			const articleId =
				typeof body.articleId === "string" ? body.articleId.trim() : "";
			res.setHeader("Content-Type", "application/json");
			if (!articleId || !UUID_PATTERN.test(articleId)) {
				res.writeHead(400);
				res.end(
					JSON.stringify({
						code: "invalid_argument",
						message: "article_id must be a valid UUID",
					}),
				);
				return;
			}
			res.writeHead(200);
			if (readTodayQueue.has(articleId)) {
				res.end(
					JSON.stringify({
						outcome: "QUEUE_ARTICLE_OUTCOME_ALREADY_QUEUED",
						items: [...readTodayQueue.values()],
						cap: READ_TODAY_CAP,
					}),
				);
				return;
			}
			if (readTodayQueue.size >= READ_TODAY_CAP) {
				res.end(
					JSON.stringify({
						outcome: "QUEUE_ARTICLE_OUTCOME_QUEUE_FULL",
						items: [...readTodayQueue.values()],
						cap: READ_TODAY_CAP,
					}),
				);
				return;
			}
			const feedMatch = MOCK_CONNECT_FEEDS.find(
				(f) => f.articleId === articleId,
			);
			const now =
				typeof body.occurredAt === "string"
					? Date.parse(body.occurredAt)
					: Date.now();
			readTodayQueue.set(articleId, {
				articleId,
				title: feedMatch?.title ?? `Article ${articleId}`,
				url: feedMatch?.link ?? `https://example.com/${articleId}`,
				sourceName: feedMatch?.author ?? "Example",
				imageUrl: "",
				queuedAt: new Date(now).toISOString(),
				expiresAt: new Date(now + 48 * 3600_000).toISOString(),
			});
			res.end(
				JSON.stringify({
					outcome: "QUEUE_ARTICLE_OUTCOME_QUEUED",
					items: [...readTodayQueue.values()],
					cap: READ_TODAY_CAP,
				}),
			);
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/UnqueueArticle") {
			const articleId =
				typeof body.articleId === "string" ? body.articleId.trim() : "";
			res.setHeader("Content-Type", "application/json");
			if (!articleId || !UUID_PATTERN.test(articleId)) {
				res.writeHead(400);
				res.end(
					JSON.stringify({
						code: "invalid_argument",
						message: "article_id must be a valid UUID",
					}),
				);
				return;
			}
			readTodayQueue.delete(articleId);
			res.writeHead(200);
			res.end(JSON.stringify({}));
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/GetReadTodayQueue") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(
				JSON.stringify({
					items: [...readTodayQueue.values()],
					cap: READ_TODAY_CAP,
					readCountSince: readArticles.size,
				}),
			);
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/ListThemes") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			const themes = [...themesStore.values()]
				.map((entry) => ({ ...entry.summary }))
				.sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt));
			res.end(JSON.stringify({ themes }));
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/GetTheme") {
			const themeId =
				typeof body.themeId === "string" ? body.themeId.trim() : "";
			res.setHeader("Content-Type", "application/json");
			if (!themeId || !UUID_PATTERN.test(themeId)) {
				res.writeHead(400);
				res.end(
					JSON.stringify({
						code: "invalid_argument",
						message: "theme_id must be a valid UUID",
					}),
				);
				return;
			}
			const record = themesStore.get(themeId);
			if (!record) {
				res.writeHead(404);
				res.end(
					JSON.stringify({
						code: "not_found",
						message: "theme not found",
					}),
				);
				return;
			}
			const requestedVersion =
				typeof body.version === "number"
					? body.version
					: record.summary.latestVersion;
			const versionPage = record.versions.get(requestedVersion);
			if (!versionPage) {
				res.writeHead(404);
				res.end(
					JSON.stringify({
						code: "not_found",
						message: "theme version not found",
					}),
				);
				return;
			}
			res.writeHead(200);
			res.end(JSON.stringify(versionPage));
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/RecordThemeOpened") {
			const themeId =
				typeof body.themeId === "string" ? body.themeId.trim() : "";
			const version = typeof body.version === "number" ? body.version : 0;
			const clientEventId =
				typeof body.clientEventId === "string" ? body.clientEventId : "";
			const openedAt =
				typeof body.openedAt === "string"
					? body.openedAt
					: new Date().toISOString();
			res.setHeader("Content-Type", "application/json");
			if (!themeId || !UUID_PATTERN.test(themeId)) {
				res.writeHead(400);
				res.end(
					JSON.stringify({
						code: "invalid_argument",
						message: "theme_id must be a valid UUID",
					}),
				);
				return;
			}
			const record = themesStore.get(themeId);
			if (!record?.versions.has(version)) {
				res.writeHead(404);
				res.end(
					JSON.stringify({
						code: "not_found",
						message: "theme not found",
					}),
				);
				return;
			}
			themeOpenedCalls.push({
				themeId,
				version,
				clientEventId,
				openedAt,
			});
			if (version > record.summary.lastOpenedVersion) {
				record.summary.lastOpenedVersion = version;
			}
			record.summary.lastOpenedAt = openedAt;
			res.writeHead(200);
			res.end(JSON.stringify({}));
			return;
		}

		if (path === "/__mock/themes/opened") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify({ calls: [...themeOpenedCalls] }));
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/SaveArticleAnnotation") {
			const articleId =
				typeof body.articleId === "string" ? body.articleId.trim() : "";
			res.setHeader("Content-Type", "application/json");
			if (!articleId || !UUID_PATTERN.test(articleId)) {
				res.writeHead(400);
				res.end(
					JSON.stringify({
						code: "invalid_argument",
						message: "article_id must be a valid UUID",
					}),
				);
				return;
			}
			const annotationId = `01938e82-7c00-7a7b-9b20-${String(++curationSeq).padStart(12, "0")}`;
			const annotation = {
				annotationId,
				articleId,
				stance:
					typeof body.stance === "string"
						? body.stance
						: "ANNOTATION_STANCE_TAKEAWAY",
				excerpt: typeof body.excerpt === "string" ? body.excerpt : "",
				note: typeof body.note === "string" ? body.note : "",
				createdAt:
					typeof body.createdAt === "string"
						? body.createdAt
						: new Date().toISOString(),
			};
			articleAnnotations.set(annotationId, annotation);
			res.writeHead(200);
			res.end(JSON.stringify({ annotation }));
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/DeleteArticleAnnotation") {
			const annotationId =
				typeof body.annotationId === "string" ? body.annotationId.trim() : "";
			res.setHeader("Content-Type", "application/json");
			if (!annotationId || !UUID_PATTERN.test(annotationId)) {
				res.writeHead(400);
				res.end(
					JSON.stringify({
						code: "invalid_argument",
						message: "annotation_id must be a valid UUID",
					}),
				);
				return;
			}
			articleAnnotations.delete(annotationId);
			res.writeHead(200);
			res.end(JSON.stringify({}));
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/ListArticleAnnotations") {
			const filterIds = Array.isArray(body.articleIds)
				? new Set(
						body.articleIds.filter(
							(id): id is string => typeof id === "string" && id.length > 0,
						),
					)
				: null;
			const limit =
				typeof body.limit === "number" && body.limit > 0 ? body.limit : 100;
			const items = [...articleAnnotations.values()]
				.filter(
					(a) =>
						!filterIds || filterIds.size === 0 || filterIds.has(a.articleId),
				)
				.reverse()
				.slice(0, limit);
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify({ annotations: items }));
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/CurateThemeItem") {
			const themeId =
				typeof body.themeId === "string" ? body.themeId.trim() : "";
			res.setHeader("Content-Type", "application/json");
			if (!themeId || !UUID_PATTERN.test(themeId)) {
				res.writeHead(400);
				res.end(
					JSON.stringify({
						code: "invalid_argument",
						message: "theme_id must be a valid UUID",
					}),
				);
				return;
			}
			const curationId = `01938e82-7c00-7a7b-9b30-${String(++curationSeq).padStart(12, "0")}`;
			const curation = {
				curationId,
				themeId,
				kind:
					typeof body.kind === "string"
						? body.kind
						: "THEME_CURATION_KIND_ADD_SEED_NOTE",
				targetHash: typeof body.targetHash === "string" ? body.targetHash : "",
				targetText: typeof body.targetText === "string" ? body.targetText : "",
				userNote: typeof body.userNote === "string" ? body.userNote : "",
				augurConversationId:
					typeof body.augurConversationId === "string"
						? body.augurConversationId
						: "",
				createdAt:
					typeof body.createdAt === "string"
						? body.createdAt
						: new Date().toISOString(),
			};
			themeCurations.set(curationId, curation);
			res.writeHead(200);
			res.end(JSON.stringify({ curation }));
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/RemoveThemeCuration") {
			const curationId =
				typeof body.curationId === "string" ? body.curationId.trim() : "";
			res.setHeader("Content-Type", "application/json");
			if (!curationId || !UUID_PATTERN.test(curationId)) {
				res.writeHead(400);
				res.end(
					JSON.stringify({
						code: "invalid_argument",
						message: "curation_id must be a valid UUID",
					}),
				);
				return;
			}
			themeCurations.delete(curationId);
			res.writeHead(200);
			res.end(JSON.stringify({}));
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/ListThemeCurations") {
			const themeId =
				typeof body.themeId === "string" ? body.themeId.trim() : "";
			const limit =
				typeof body.limit === "number" && body.limit > 0 ? body.limit : 100;
			const items = [...themeCurations.values()]
				.filter((c) => !themeId || c.themeId === themeId)
				.reverse()
				.slice(0, limit);
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify({ curations: items }));
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/ListRevisitTakeaways") {
			if (
				typeof body.localDate !== "string" ||
				!/^\d{4}-\d{2}-\d{2}$/.test(body.localDate) ||
				(body.utcOffsetMinutes !== undefined &&
					!Number.isInteger(body.utcOffsetMinutes))
			) {
				res.setHeader("Content-Type", "application/json");
				res.writeHead(400);
				res.end(
					JSON.stringify({
						code: "invalid_argument",
						message: "local_date must be YYYY-MM-DD",
					}),
				);
				return;
			}
			const visible = takeawayStore.filter((t) => !t.hiddenAt);
			const pick = (id: string) => visible.find((t) => t.annotationId === id);
			const insight = pick(REVISIT_INSIGHT_ID);
			const question = pick(REVISIT_QUESTION_ID);
			const related = pick(REVISIT_RELATED_ID);
			const items = [
				insight && {
					takeaway: takeawayWire(insight),
					reason: "REVISIT_REASON_SAVED_DAYS_AGO",
					daysSinceSaved: 10,
				},
				question &&
					!question.resolvedAt && {
						takeaway: takeawayWire(question),
						reason: "REVISIT_REASON_OPEN_QUESTION",
						daysSinceSaved: 12,
					},
				related && {
					takeaway: takeawayWire(related),
					reason: "REVISIT_REASON_RELATED_RECENT_READ",
					daysSinceSaved: 14,
					relatedArticleId: "01938e82-7c00-7a7b-9b10-000000000777",
					relatedArticleTitle: "Chip supply chains",
				},
			].filter(Boolean);
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(
				JSON.stringify({
					items,
					selectorVersion: 1,
					totalCount: takeawayStore.length,
					totalCountCapped: false,
				}),
			);
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/ListTakeaways") {
			const requested =
				typeof body.pageSize === "number" && body.pageSize > 0
					? body.pageSize
					: 30;
			const pageSize = Math.min(requested, 50);
			const offset =
				typeof body.pageToken === "string" && /^\d+$/.test(body.pageToken)
					? Number(body.pageToken)
					: 0;
			const slice = takeawayStore.slice(offset, offset + pageSize);
			const next = offset + pageSize;
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(
				JSON.stringify({
					items: slice.map(takeawayWire),
					nextPageToken: next < takeawayStore.length ? String(next) : "",
				}),
			);
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/HideTakeawayFromRevisit") {
			const annotationId =
				typeof body.annotationId === "string" ? body.annotationId.trim() : "";
			res.setHeader("Content-Type", "application/json");
			const target = takeawayStore.find((t) => t.annotationId === annotationId);
			if (!target) {
				res.writeHead(404);
				res.end(
					JSON.stringify({ code: "not_found", message: "takeaway not found" }),
				);
				return;
			}
			target.hiddenAt = target.hiddenAt ?? new Date().toISOString();
			res.writeHead(200);
			res.end(JSON.stringify({}));
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/ResolveTakeawayQuestion") {
			const annotationId =
				typeof body.annotationId === "string" ? body.annotationId.trim() : "";
			res.setHeader("Content-Type", "application/json");
			const target = takeawayStore.find((t) => t.annotationId === annotationId);
			if (target?.stance !== "ANNOTATION_STANCE_QUESTION") {
				res.writeHead(400);
				res.end(
					JSON.stringify({
						code: "invalid_argument",
						message: "annotation must be a question",
					}),
				);
				return;
			}
			if (!target.resolvedAt) {
				target.resolvedAt = new Date().toISOString();
				target.resolutionNote =
					typeof body.resolutionNote === "string" ? body.resolutionNote : "";
			}
			res.writeHead(200);
			res.end(JSON.stringify({}));
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/ListArticleConnections") {
			const articleId =
				typeof body.articleId === "string" ? body.articleId.trim() : "";
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(
				JSON.stringify({
					connections:
						articleId === CONNECTIONS_ORIGIN_ARTICLE_ID ? connectionStore : [],
				}),
			);
			return;
		}

		if (path === "/alt.reading.v1.ReadingService/JudgeArticleConnection") {
			const origin =
				typeof body.originArticleId === "string" ? body.originArticleId : "";
			const target =
				typeof body.targetArticleId === "string" ? body.targetArticleId : "";
			const judgment = typeof body.judgment === "string" ? body.judgment : "";
			res.setHeader("Content-Type", "application/json");
			const row = connectionStore.find((c) => c.targetArticleId === target);
			if (
				origin !== CONNECTIONS_ORIGIN_ARTICLE_ID ||
				!row ||
				(judgment !== "CONNECTION_JUDGMENT_CONNECTED" &&
					judgment !== "CONNECTION_JUDGMENT_NOT_CONNECTED")
			) {
				res.writeHead(400);
				res.end(
					JSON.stringify({
						code: "invalid_argument",
						message: "unknown connection or judgment",
					}),
				);
				return;
			}
			row.judgment = judgment;
			connectionJudgeCalls.push({
				originArticleId: origin,
				targetArticleId: target,
				judgment,
			});
			res.writeHead(200);
			res.end(JSON.stringify({}));
			return;
		}

		if (path === "/__mock/connections/judgments") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify({ calls: [...connectionJudgeCalls] }));
			return;
		}

		if (path === "/__mock/themes/reset") {
			themesStore = createInitialThemesStore();
			takeawayStore = buildTakeawaySeed();
			connectionStore = buildConnectionFixtures();
			connectionJudgeCalls.length = 0;
			themeOpenedCalls.length = 0;
			articleAnnotations.clear();
			themeCurations.clear();
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(JSON.stringify({ ok: true }));
			return;
		}

		// =========================================================================
		// Feed Inflow Stats & Daily Cap (Connect-RPC v2)
		// =========================================================================
		if (path === "/alt.feeds.v2.FeedService/GetFeedInflowStats") {
			res.setHeader("Content-Type", "application/json");
			res.writeHead(200);
			res.end(
				JSON.stringify({
					stats: [...feedInflowStats.values()].map((s) => ({ ...s })),
					windowDays: 30,
				}),
			);
			return;
		}

		if (path === "/alt.feeds.v2.FeedService/SetSubscriptionDailyCap") {
			res.setHeader("Content-Type", "application/json");
			const feedLinkId =
				typeof body.feedLinkId === "string" ? body.feedLinkId.trim() : "";
			if (!UUID_REGEX.test(feedLinkId)) {
				res.writeHead(400);
				res.end(
					JSON.stringify({
						code: "invalid_argument",
						message: "feed_link_id must be a valid UUID",
					}),
				);
				return;
			}

			const hasDailyCap = body.dailyCap !== undefined && body.dailyCap !== null;
			let nextCap: number | undefined;
			if (hasDailyCap) {
				if (
					typeof body.dailyCap !== "number" ||
					!Number.isInteger(body.dailyCap) ||
					body.dailyCap <= 0
				) {
					res.writeHead(400);
					res.end(
						JSON.stringify({
							code: "invalid_argument",
							message: "daily_cap must be a positive integer",
						}),
					);
					return;
				}
				nextCap = body.dailyCap;
			}

			const stat = feedInflowStats.get(feedLinkId);
			if (!stat) {
				res.writeHead(404);
				res.end(
					JSON.stringify({
						code: "not_found",
						message: `subscription not found: ${feedLinkId}`,
					}),
				);
				return;
			}

			if (nextCap === undefined) {
				delete stat.dailyCap;
				res.writeHead(200);
				res.end(JSON.stringify({ message: "Daily cap cleared" }));
				return;
			}

			stat.dailyCap = nextCap;
			res.writeHead(200);
			res.end(
				JSON.stringify({
					message: "Daily cap updated",
					dailyCap: nextCap,
				}),
			);
			return;
		}

		// Default response for unknown endpoints
		res.writeHead(200);
		res.end(JSON.stringify({}));
	}

	return http.createServer((req, res) => {
		handle(req, res).catch((err: unknown) => {
			log(`ERROR ${req.method} ${req.url}: ${String(err)}`);
			if (!res.headersSent) {
				res.writeHead(500);
			}
			res.end();
		});
	});
}
