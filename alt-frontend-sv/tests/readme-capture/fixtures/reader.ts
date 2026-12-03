import type { Page } from "@playwright/test";
import { fulfillConnectStream } from "../../e2e/utils/mockHelpers";
import { daysAgo, fulfillJson } from "../helpers";
import { REPLAY_INSIGHT_ANNOTATION, SRC_REPLAY, THEME_SOURCES } from "./themes";

export const READER_RPCS = {
	fetchArticleContent:
		"**/api/v2/alt.articles.v2.ArticleService/FetchArticleContent",
	legacyArticleContent: "**/api/client/articles/content**",
	streamSummarize: "**/api/v2/alt.feeds.v2.FeedService/StreamSummarize",
	listArticleAnnotations:
		"**/api/v2/alt.reading.v1.ReadingService/ListArticleAnnotations",
	listArticleConnections:
		"**/api/v2/alt.reading.v1.ReadingService/ListArticleConnections",
	recordReadingEvents:
		"**/api/v2/alt.reading.v1.ReadingService/RecordReadingEvents",
	getReadTodayQueue:
		"**/api/v2/alt.reading.v1.ReadingService/GetReadTodayQueue",
} as const;

const READER_SOURCE = THEME_SOURCES.find(
	(source) => source.articleId === SRC_REPLAY,
);
if (!READER_SOURCE) {
	throw new Error("reader fixture expects the replay source in THEME_SOURCES");
}

export const READER_ARTICLE = READER_SOURCE;

export const READER_PATH = `/articles/${READER_ARTICLE.articleId}?url=${encodeURIComponent(
	READER_ARTICLE.url,
)}&title=${encodeURIComponent(READER_ARTICLE.title)}`;

const READER_BODY = [
	"Two years after moving our order history onto an append-only event log, we rebuilt every read model from offset zero to prove that what we serve is what the log describes.",
	"It was not, at first. Every drift we found came from a projector that looked up the current row instead of trusting the event. A refund projector read the latest order status; a loyalty projector read the latest customer tier. Both were correct on the day they ran and wrong on replay.",
	"We changed one rule: a projector reads the event payload and nothing else. With an idempotency key on every consumer and a checkpoint per partition, the second replay matched the original run.",
];

const READER_CONTENT = READER_BODY.map(
	(paragraph) => `<p>${paragraph}</p>`,
).join("");

const READER_SUMMARY_CHUNKS = [
	"A team replayed two years of events into fresh read models.",
	" Most drift came from projectors that read the latest row instead of the event payload.",
	" Carrying those values in the event, adding idempotency keys and checkpointing each partition made the rebuild repeatable.",
];

export const READER_SUMMARY = READER_SUMMARY_CHUNKS.join("");

const READER_SURPRISE_ANNOTATION = {
	annotationId: "019a9f00-6300-7000-8000-000000000003",
	articleId: READER_ARTICLE.articleId,
	stance: "ANNOTATION_STANCE_SURPRISE",
	excerpt: "Both were correct on the day they ran and wrong on replay.",
	note: "Correct today is not the same as correct on replay.",
	createdAt: daysAgo(11),
};

export const READER_EXPECTED_TEXTS = [
	READER_ARTICLE.title,
	"Add a takeaway",
	REPLAY_INSIGHT_ANNOTATION.note,
	READER_SURPRISE_ANNOTATION.note,
	READER_SUMMARY_CHUNKS[0] ?? "",
];

export async function mockReaderRoutes(page: Page): Promise<void> {
	const content = {
		url: READER_ARTICLE.url,
		content: READER_CONTENT,
		articleId: READER_ARTICLE.articleId,
		ogImageUrl: "",
		ogImageProxyUrl: "",
	};
	await Promise.all([
		page.route(READER_RPCS.fetchArticleContent, (route) =>
			fulfillJson(route, content),
		),
		page.route(READER_RPCS.legacyArticleContent, (route) =>
			fulfillJson(route, {
				content: READER_CONTENT,
				article_id: READER_ARTICLE.articleId,
			}),
		),
		page.route(READER_RPCS.streamSummarize, (route) =>
			fulfillConnectStream(
				route,
				READER_SUMMARY_CHUNKS.map((chunk, index) => ({
					chunk,
					isFinal: index === READER_SUMMARY_CHUNKS.length - 1,
					articleId: READER_ARTICLE.articleId,
				})),
			),
		),
		page.route(READER_RPCS.listArticleAnnotations, (route) =>
			fulfillJson(route, {
				annotations: [REPLAY_INSIGHT_ANNOTATION, READER_SURPRISE_ANNOTATION],
			}),
		),
		page.route(READER_RPCS.listArticleConnections, (route) =>
			fulfillJson(route, { connections: [] }),
		),
		page.route(READER_RPCS.recordReadingEvents, (route) =>
			fulfillJson(route, { accepted: 1, duplicates: 0, readArticleIds: [] }),
		),
		page.route(READER_RPCS.getReadTodayQueue, (route) =>
			fulfillJson(route, { items: [], cap: 7, readCountSince: 0 }),
		),
	]);
}
