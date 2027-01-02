import type { Page } from "@playwright/test";
import { daysAgo, fulfillJson, hoursAgo } from "../helpers";

export const SWIPE_RPCS = {
	swipeData: "**/feeds/swipe/visual-preview/__data.json*",
	getUnreadFeeds: "**/api/v2/alt.feeds.v2.FeedService/GetUnreadFeeds",
	getAllFeeds: "**/api/v2/alt.feeds.v2.FeedService/GetAllFeeds",
	getReadFeeds: "**/api/v2/alt.feeds.v2.FeedService/GetReadFeeds",
	markAsRead: "**/api/v2/alt.feeds.v2.FeedService/MarkAsRead",
	listSubscriptions: "**/api/v2/alt.feeds.v2.FeedService/ListSubscriptions",
	resolveOgImages: "**/api/v2/alt.feeds.v2.FeedService/ResolveOgImages",
	fetchArticleContent:
		"**/api/v2/alt.articles.v2.ArticleService/FetchArticleContent",
	batchPrefetchImages:
		"**/api/v2/alt.articles.v2.ArticleService/BatchPrefetchImages",
	batchPrefetchArticleContent:
		"**/api/v2/alt.articles.v2.ArticleService/BatchPrefetchArticleContent",
	getReadTodayQueue:
		"**/api/v2/alt.reading.v1.ReadingService/GetReadTodayQueue",
	recordReadingEvents:
		"**/api/v2/alt.reading.v1.ReadingService/RecordReadingEvents",
	imageProxy: "**/v1/images/proxy/**",
} as const;

export const SWIPE_DECK_ITEMS = [
	{
		id: "swipe-feed-0",
		feedId: "019a9f00-5000-7000-8000-000000000000",
		articleId: "019a9f00-5100-7000-8000-000000000000",
		title: "Structured concurrency patterns for Go worker pipelines",
		description:
			"Bounded worker pools with explicit context cancellation keep background ingestion predictable under upstream latency spikes.",
		link: "https://example.com/systems/structured-concurrency-go",
		published: "1 hour ago",
		createdAt: hoursAgo(1),
		author: "Example Systems Blog",
		ogImageProxyUrl: "/v1/images/proxy/readme-sig-0/cover-0",
	},
	{
		id: "swipe-feed-1",
		feedId: "019a9f00-5000-7000-8000-000000000001",
		articleId: "019a9f00-5100-7000-8000-000000000001",
		title: "Designing editorial grids with variable display type",
		description:
			"Fluid measure constraints and optical font sizing preserve scanning rhythm across wide desktop desks and compact mobile screens. Pairing high-contrast ink tokens with warm paper backgrounds reduces eye fatigue during long morning reading sessions. Column rules and monospace datelines create clear structural hierarchy without heavy borders or decorative cards. Consistent vertical spacing keeps dense multi-column headlines readable even on narrow portrait viewports.",
		link: "https://example.org/design/editorial-grids-variable-type",
		published: "2 hours ago",
		createdAt: hoursAgo(2),
		author: "Example Design Review",
		ogImageProxyUrl: "/v1/images/proxy/readme-sig-1/cover-1",
	},
	{
		id: "swipe-feed-2",
		feedId: "019a9f00-5000-7000-8000-000000000002",
		articleId: "019a9f00-5100-7000-8000-000000000002",
		title: "Deep-ocean acoustic arrays map coastal methane plumes",
		description:
			"Autonomous seafloor hydrophones track seasonal gas seeps across continental slopes and reveal how winter currents redistribute dissolved plumes.",
		link: "https://example.com/science/deep-ocean-acoustic-arrays",
		published: "5 hours ago",
		createdAt: hoursAgo(5),
		author: "Example Science Desk",
		ogImageProxyUrl: "/v1/images/proxy/readme-sig-2/cover-2",
	},
	{
		id: "swipe-feed-3",
		feedId: "019a9f00-5000-7000-8000-000000000003",
		articleId: "019a9f00-5100-7000-8000-000000000003",
		title: "Zero-copy ring buffers for faster Rust services",
		description:
			"Lock-free ring buffers eliminate intermediate heap copies across socket boundaries under sustained traffic and cut tail latency.",
		link: "https://example.com/systems/zero-copy-ring-buffers",
		published: "9 hours ago",
		createdAt: hoursAgo(9),
		author: "Example Systems Blog",
		ogImageProxyUrl: "/v1/images/proxy/readme-sig-3/cover-3",
	},
	{
		id: "swipe-feed-4",
		feedId: "019a9f00-5000-7000-8000-000000000004",
		articleId: "019a9f00-5100-7000-8000-000000000004",
		title: "Sparse attention routing for edge reasoning models",
		description:
			"Block-level token selection cuts key-value cache memory in half during multi-document synthesis while keeping local latency predictable.",
		link: "https://example.com/ai/sparse-attention-routing",
		published: "1 day ago",
		createdAt: daysAgo(1),
		author: "Example Science Desk",
		ogImageProxyUrl: "/v1/images/proxy/readme-sig-4/cover-4",
	},
	{
		id: "swipe-feed-5",
		feedId: "019a9f00-5000-7000-8000-000000000005",
		articleId: "019a9f00-5100-7000-8000-000000000005",
		title: "Tuning PostgreSQL vacuum workers for heavy writes",
		description:
			"Bounded autovacuum cost limits prevent transaction ID wraparound without starving foreground queries on busy append tables.",
		link: "https://example.org/dev/postgresql-vacuum-workers",
		published: "2 days ago",
		createdAt: daysAgo(2),
		author: "Example Dev Weekly",
		ogImageProxyUrl: "/v1/images/proxy/readme-sig-5/cover-5",
	},
	{
		id: "swipe-feed-6",
		feedId: "019a9f00-5000-7000-8000-000000000006",
		articleId: "019a9f00-5100-7000-8000-000000000006",
		title: "Deterministic replay testing for Kubernetes controllers",
		description:
			"Simulated network clocks reproduce rare split-brain failovers deterministically without waiting on live cluster timing.",
		link: "https://example.com/systems/deterministic-replay-kubernetes",
		published: "3 days ago",
		createdAt: daysAgo(3),
		author: "Example Systems Blog",
		ogImageProxyUrl: "/v1/images/proxy/readme-sig-6/cover-6",
	},
];

export const SWIPE_EXPECTED_TITLES = SWIPE_DECK_ITEMS[1]
	? [SWIPE_DECK_ITEMS[1].title]
	: [];

/**
 * Generates an edge-to-edge abstract geometric SVG cover in the Alt-Paper palette:
 * #faf9f7 paper, #2f4f4f slate, #8c1d1d oxblood accent, and neutral greys.
 */
const COVER_INK = "#2f4f4f";
const COVER_NAVY = "#1e3a5f";
const COVER_CHARCOAL = "#333333";
const COVER_WINE = "#8c1d1d";
const COVER_PAPER = "#faf9f7";
const COVER_SURFACE = "#f5f4f1";
const COVER_BORDER = "#c8c8c8";
const COVER_GREY = "#696969";
const COVER_TERTIARY = "#808080";
const COVER_ASH = "#999999";

function svgCover(body: string, background = COVER_SURFACE): string {
	return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 800 480" width="800" height="480" preserveAspectRatio="xMidYMid slice">
  <rect width="800" height="480" fill="${background}"/>
${body}
</svg>`;
}

function columnsCover(accentShift: number): string {
	return svgCover(`  <rect x="0" y="0" width="276" height="480" fill="${COVER_INK}"/>
  <rect x="276" y="0" width="524" height="22" fill="${COVER_BORDER}"/>
  <circle cx="${505 + accentShift}" cy="240" r="168" fill="${COVER_WINE}"/>
  <circle cx="348" cy="184" r="102" fill="${COVER_PAPER}"/>
  <rect x="276" y="318" width="440" height="14" fill="${COVER_GREY}"/>
  <rect x="276" y="350" width="310" height="7" fill="${COVER_CHARCOAL}"/>
  <line x1="64" y1="60" x2="220" y2="420" stroke="${COVER_ASH}" stroke-width="3"/>
  <circle cx="144" cy="176" r="42" fill="none" stroke="${COVER_PAPER}" stroke-width="3"/>`);
}

function horizonCover(): string {
	return svgCover(`  <rect x="0" y="0" width="800" height="200" fill="${COVER_INK}"/>
  <circle cx="560" cy="200" r="150" fill="${COVER_WINE}"/>
  <rect x="0" y="200" width="800" height="280" fill="${COVER_SURFACE}"/>
  <circle cx="560" cy="200" r="150" fill="none" stroke="${COVER_INK}" stroke-width="3"/>
  <rect x="64" y="250" width="320" height="12" fill="${COVER_GREY}"/>
  <rect x="64" y="282" width="240" height="7" fill="${COVER_CHARCOAL}"/>
  <rect x="64" y="304" width="280" height="7" fill="${COVER_TERTIARY}"/>
  <circle cx="180" cy="96" r="34" fill="${COVER_PAPER}"/>`);
}

function barsCover(): string {
	return svgCover(
		`  <rect x="90" y="150" width="96" height="330" fill="${COVER_INK}"/>
  <rect x="214" y="70" width="96" height="410" fill="${COVER_GREY}"/>
  <rect x="338" y="220" width="96" height="260" fill="${COVER_WINE}"/>
  <rect x="462" y="120" width="96" height="360" fill="${COVER_NAVY}"/>
  <circle cx="650" cy="150" r="80" fill="none" stroke="${COVER_INK}" stroke-width="4"/>
  <circle cx="650" cy="150" r="30" fill="${COVER_WINE}"/>
  <rect x="60" y="40" width="680" height="6" fill="${COVER_INK}"/>`,
		COVER_PAPER,
	);
}

function diagonalCover(): string {
	return svgCover(`  <polygon points="0,0 520,0 280,480 0,480" fill="${COVER_INK}"/>
  <circle cx="400" cy="240" r="132" fill="${COVER_WINE}"/>
  <circle cx="400" cy="240" r="62" fill="${COVER_PAPER}"/>
  <rect x="560" y="96" width="180" height="10" fill="${COVER_GREY}"/>
  <rect x="560" y="124" width="130" height="10" fill="${COVER_TERTIARY}"/>
  <rect x="560" y="152" width="160" height="10" fill="${COVER_ASH}"/>
  <line x1="60" y1="420" x2="200" y2="60" stroke="${COVER_ASH}" stroke-width="3"/>`);
}

function buildGeometricCoverSvg(variant: number): string {
	switch (variant % 4) {
		case 0:
			return columnsCover((variant % 3) * 44);
		case 2:
			return barsCover();
		case 3:
			return diagonalCover();
		default:
			return horizonCover();
	}
}

export async function mockSwipeRoutes(page: Page): Promise<void> {
	await Promise.all([
		page.route(SWIPE_RPCS.swipeData, async (route) => {
			const res = await route.fetch();
			// The first line is the screen; the lines after it follow as they are ready.
			const [screen = "", ...later] = (await res.text()).split("\n");
			const json = JSON.parse(screen) as {
				type: string;
				nodes: Array<Record<string, unknown>>;
			};
			if (Array.isArray(json.nodes) && json.nodes.length > 0) {
				const last = json.nodes[json.nodes.length - 1];
				json.nodes[json.nodes.length - 1] = {
					type: "data",
					data: [
						{ initialFeeds: 1, nextCursor: 2, articleData: 3 },
						[],
						null,
						{
							firstArticleImageUrl: 4,
							firstArticleContent: 4,
							firstArticleId: 4,
						},
						null,
					],
					uses: last?.uses ?? {},
				};
			}
			await route.fulfill({
				response: res,
				body: [JSON.stringify(json), ...later].join("\n"),
			});
		}),
		page.route(SWIPE_RPCS.getUnreadFeeds, (route) =>
			fulfillJson(route, {
				data: SWIPE_DECK_ITEMS,
				nextCursor: "",
				hasMore: false,
			}),
		),
		page.route(SWIPE_RPCS.getAllFeeds, (route) =>
			fulfillJson(route, {
				data: SWIPE_DECK_ITEMS,
				nextCursor: "",
				hasMore: false,
			}),
		),
		page.route(SWIPE_RPCS.getReadFeeds, (route) =>
			fulfillJson(route, { data: [], nextCursor: "", hasMore: false }),
		),
		page.route(SWIPE_RPCS.markAsRead, (route) =>
			fulfillJson(route, { message: "Feed marked as read" }),
		),
		page.route(SWIPE_RPCS.listSubscriptions, (route) =>
			fulfillJson(route, { sources: [] }),
		),
		page.route(SWIPE_RPCS.getReadTodayQueue, (route) =>
			fulfillJson(route, { items: [], cap: 7, readCountSince: 0 }),
		),
		page.route(SWIPE_RPCS.recordReadingEvents, (route) =>
			fulfillJson(route, {
				accepted: 1,
				duplicates: 0,
				readArticleIds: [],
			}),
		),
		page.route(SWIPE_RPCS.resolveOgImages, (route) => {
			const body = route.request().postDataJSON() as { feedIds?: string[] };
			const feedIds = Array.isArray(body?.feedIds) ? body.feedIds : [];
			const images = feedIds
				.map((feedId) => {
					const match = SWIPE_DECK_ITEMS.find((item) => item.feedId === feedId);
					return match ? { feedId, proxyUrl: match.ogImageProxyUrl } : null;
				})
				.filter((entry): entry is { feedId: string; proxyUrl: string } =>
					Boolean(entry),
				);
			return fulfillJson(route, { images, unresolved: [] });
		}),
		page.route(SWIPE_RPCS.fetchArticleContent, (route) => {
			const body = route.request().postDataJSON() as { feedUrl?: string };
			const match =
				SWIPE_DECK_ITEMS.find((item) => item.link === body?.feedUrl) ??
				SWIPE_DECK_ITEMS[0];
			if (!match) {
				return fulfillJson(route, {});
			}
			return fulfillJson(route, {
				url: match.link,
				content: `<p>${match.description}</p>`,
				articleId: match.articleId,
				ogImageUrl: "",
				ogImageProxyUrl: match.ogImageProxyUrl,
			});
		}),
		page.route(SWIPE_RPCS.batchPrefetchImages, (route) => {
			const body = route.request().postDataJSON() as {
				articleIds?: string[];
			};
			const ids = Array.isArray(body?.articleIds) ? body.articleIds : [];
			const images = ids
				.map((articleId) => {
					const match = SWIPE_DECK_ITEMS.find(
						(item) => item.articleId === articleId,
					);
					return match
						? {
								articleId,
								proxyUrl: match.ogImageProxyUrl,
								isCached: true,
							}
						: null;
				})
				.filter(
					(
						entry,
					): entry is {
						articleId: string;
						proxyUrl: string;
						isCached: boolean;
					} => Boolean(entry),
				);
			return fulfillJson(route, { images });
		}),
		page.route(SWIPE_RPCS.batchPrefetchArticleContent, (route) =>
			fulfillJson(route, { warmedCount: 0, skippedCount: 0 }),
		),
		page.route(SWIPE_RPCS.imageProxy, (route) => {
			const url = route.request().url();
			const match = /cover-(\d+)/.exec(url);
			const variant = match ? Number(match[1]) : 1;
			return route.fulfill({
				status: 200,
				contentType: "image/svg+xml",
				headers: {
					"Cache-Control": "public, max-age=604800, immutable",
				},
				body: buildGeometricCoverSvg(variant),
			});
		}),
	]);
}
