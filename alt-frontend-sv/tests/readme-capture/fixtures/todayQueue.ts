import type { Page } from "@playwright/test";
import { daysAgo, fulfillJson, hoursAgo, hoursFromNow } from "../helpers";
import {
	IDEMPOTENCY_QUESTION_ANNOTATION,
	THEME_ID,
	THEME_SOURCES,
} from "./themes";

export const TODAY_RPCS = {
	getReadTodayQueue:
		"**/api/v2/alt.reading.v1.ReadingService/GetReadTodayQueue",
	recordReadingEvents:
		"**/api/v2/alt.reading.v1.ReadingService/RecordReadingEvents",
	listRevisitTakeaways:
		"**/api/v2/alt.reading.v1.ReadingService/ListRevisitTakeaways",
} as const;

export const TODAY_QUEUE_ITEMS = [
	{
		articleId: "019a9f00-3000-7000-8000-000000000001",
		title: "Structured concurrency patterns for Go worker pipelines",
		url: "https://example.com/systems/structured-concurrency-go",
		sourceName: "Example Systems Blog",
		imageUrl: "",
		queuedAt: hoursAgo(2),
		expiresAt: hoursFromNow(46),
	},
	{
		articleId: "019a9f00-3000-7000-8000-000000000002",
		title: "Incremental materialized views over append-only event logs",
		url: "https://example.org/dev/incremental-views-event-logs",
		sourceName: "Example Dev Weekly",
		imageUrl: "",
		queuedAt: hoursAgo(5),
		expiresAt: hoursFromNow(43),
	},
	{
		articleId: "019a9f00-3000-7000-8000-000000000003",
		title: "Optical lattice clocks measure indoor gravitational redshift",
		url: "https://example.com/science/optical-lattice-clocks",
		sourceName: "Example Science Desk",
		imageUrl: "",
		queuedAt: hoursAgo(10),
		expiresAt: hoursFromNow(38),
	},
	{
		articleId: "019a9f00-3000-7000-8000-000000000004",
		title: "Paper-first color tokens for low-glare reading screens",
		url: "https://example.org/design/paper-first-color-tokens",
		sourceName: "Example Design Review",
		imageUrl: "",
		queuedAt: hoursAgo(16),
		expiresAt: hoursFromNow(32),
	},
	{
		articleId: "019a9f00-3000-7000-8000-000000000005",
		title: "Sandboxing untrusted plugins with WebAssembly memory keys",
		url: "https://example.org/systems/wasm-memory-keys",
		sourceName: "Example Systems Blog",
		imageUrl: "",
		queuedAt: hoursAgo(20),
		expiresAt: hoursFromNow(28),
	},
];

export const TODAY_QUEUE_TITLES = TODAY_QUEUE_ITEMS.map((item) => item.title);

export const TODAY_QUEUE_RESPONSE = {
	items: TODAY_QUEUE_ITEMS,
	cap: 7,
	readCountSince: 2,
};

const IDEMPOTENCY_SOURCE = THEME_SOURCES.find(
	(source) => source.articleId === IDEMPOTENCY_QUESTION_ANNOTATION.articleId,
);

export const TODAY_REVISIT_ITEMS = [
	{
		takeaway: {
			annotation: {
				annotationId: "019a9f00-6300-7000-8000-000000000011",
				articleId: "019a9f00-6100-7000-8000-000000000011",
				stance: "ANNOTATION_STANCE_INSIGHT",
				excerpt:
					"Allocating per request from an arena and dropping it whole removed most allocator time from the hot path.",
				note: "Arenas beat per-object frees on hot request paths.",
				createdAt: daysAgo(9),
			},
			articleTitle: "Memory arenas for short-lived request data",
			articleUrl: "https://example.com/systems/memory-arenas",
			themeIds: [],
			resolutionNote: "",
		},
		reason: "REVISIT_REASON_SAVED_DAYS_AGO",
		daysSinceSaved: 9,
	},
	{
		takeaway: {
			annotation: IDEMPOTENCY_QUESTION_ANNOTATION,
			articleTitle: IDEMPOTENCY_SOURCE?.title ?? "",
			articleUrl: IDEMPOTENCY_SOURCE?.url ?? "",
			themeIds: [THEME_ID],
			resolutionNote: "",
		},
		reason: "REVISIT_REASON_OPEN_QUESTION",
		daysSinceSaved: 12,
	},
	{
		takeaway: {
			annotation: {
				annotationId: "019a9f00-6300-7000-8000-000000000012",
				articleId: "019a9f00-6100-7000-8000-000000000012",
				stance: "ANNOTATION_STANCE_CONTRADICTION",
				excerpt: "",
				note: "This says a rebuild needs a write freeze; shadow projections say it does not.",
				createdAt: daysAgo(14),
			},
			articleTitle: "Planning maintenance windows for schema changes",
			articleUrl: "https://example.org/databases/maintenance-windows",
			themeIds: [THEME_ID],
			resolutionNote: "",
		},
		reason: "REVISIT_REASON_RELATED_RECENT_READ",
		daysSinceSaved: 14,
		relatedArticleId: THEME_SOURCES[0]?.articleId ?? "",
		relatedArticleTitle: THEME_SOURCES[0]?.title ?? "",
	},
];

export async function mockTodayRoutes(page: Page): Promise<void> {
	await Promise.all([
		page.route(TODAY_RPCS.getReadTodayQueue, (route) =>
			fulfillJson(route, TODAY_QUEUE_RESPONSE),
		),
		page.route(TODAY_RPCS.recordReadingEvents, (route) =>
			fulfillJson(route, {
				accepted: 1,
				duplicates: 0,
				readArticleIds: [],
			}),
		),
		page.route(TODAY_RPCS.listRevisitTakeaways, (route) =>
			fulfillJson(route, {
				items: TODAY_REVISIT_ITEMS,
				selectorVersion: 1,
				totalCount: 23,
				totalCountCapped: false,
			}),
		),
	]);
}
