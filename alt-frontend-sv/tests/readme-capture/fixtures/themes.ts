import type { Page } from "@playwright/test";
import { daysAgo, fulfillJson } from "../helpers";

export const THEME_RPCS = {
	listThemes: "**/api/v2/alt.reading.v1.ReadingService/ListThemes",
	getTheme: "**/api/v2/alt.reading.v1.ReadingService/GetTheme",
	recordThemeOpened:
		"**/api/v2/alt.reading.v1.ReadingService/RecordThemeOpened",
	listThemeCurations:
		"**/api/v2/alt.reading.v1.ReadingService/ListThemeCurations",
	listArticleAnnotations:
		"**/api/v2/alt.reading.v1.ReadingService/ListArticleAnnotations",
} as const;

/** Here and not in augur.ts, which takes its sources from this file. */
export const AUGUR_CONVERSATION_ID = "019a9f00-4000-7000-8000-000000000001";

export const THEME_ID = "019a9f00-6000-7000-8000-000000000001";

export const SRC_SHADOW = "019a9f00-6100-7000-8000-000000000001";
export const SRC_IDEMPOTENCY = "019a9f00-6100-7000-8000-000000000002";
export const SRC_CHECKPOINTS = "019a9f00-6100-7000-8000-000000000003";
export const SRC_REPLAY = "019a9f00-6100-7000-8000-000000000004";
const SRC_COMPACTION = "019a9f00-6100-7000-8000-000000000005";

export const THEME_SOURCES = [
	{
		articleId: SRC_SHADOW,
		title: "Shadow projections: rebuilding read models without downtime",
		url: "https://example.org/dev/shadow-projections",
	},
	{
		articleId: SRC_IDEMPOTENCY,
		title: "Idempotency keys for at-least-once event consumers",
		url: "https://example.com/systems/idempotency-keys",
	},
	{
		articleId: SRC_CHECKPOINTS,
		title: "Checkpointing projectors on partitioned Postgres tables",
		url: "https://example.org/databases/partitioned-checkpoints",
	},
	{
		articleId: SRC_REPLAY,
		title: "What we learned replaying two years of events",
		url: "https://example.com/engineering/replaying-two-years-of-events",
	},
	{
		articleId: SRC_COMPACTION,
		title: "Compacting closed partitions after projector checkpoints",
		url: "https://example.org/databases/compacting-closed-partitions",
	},
];

export const THEME_PAGE = {
	themeId: THEME_ID,
	title: "Rebuilding read models from event logs",
	version: 3,
	latestVersion: 3,
	createdAt: daysAgo(1),
	keyPoints: [
		{
			text: "A projector should read only the event payload; looking up the latest row makes a replay disagree with the original run.",
			sourceArticleIds: [SRC_REPLAY],
		},
		{
			text: "A shadow projection can be rebuilt from offset zero while readers stay on the live table, then swapped in a single transaction.",
			sourceArticleIds: [SRC_SHADOW, SRC_REPLAY],
		},
		{
			text: "Consumers need idempotency keys, because at-least-once delivery hands the same event over again after a crash.",
			sourceArticleIds: [SRC_IDEMPOTENCY],
		},
		{
			text: "Checkpoints kept per partition let a rebuild resume where it stopped instead of starting over.",
			sourceArticleIds: [SRC_CHECKPOINTS, SRC_COMPACTION],
		},
	],
	timeline: [
		{
			date: daysAgo(18).slice(0, 10),
			text: "Shadow rebuilds described as a way to change a read model without downtime.",
			sourceArticleIds: [SRC_SHADOW],
		},
		{
			date: daysAgo(11).slice(0, 10),
			text: "A two-year replay traced most drift to projectors that read the latest row.",
			sourceArticleIds: [SRC_REPLAY],
		},
		{
			date: daysAgo(3).slice(0, 10),
			text: "Partition compaction moved after durable projector checkpoints.",
			sourceArticleIds: [SRC_COMPACTION],
		},
	],
	whatChanged: [
		{
			text: "Added per-partition checkpoints, from the two articles read since version 2.",
			sourceArticleIds: [SRC_CHECKPOINTS, SRC_COMPACTION],
		},
	],
	openQuestions: [
		{
			text: "How long should closed partitions be kept before compaction is safe?",
			sourceArticleIds: [SRC_COMPACTION],
		},
		{
			text: "Can a shadow rebuild share a database with live writes without starving vacuum?",
			sourceArticleIds: [SRC_SHADOW, SRC_CHECKPOINTS],
		},
	],
	sources: THEME_SOURCES,
	versions: [
		{ version: 3, createdAt: daysAgo(1), articleCount: 5 },
		{ version: 2, createdAt: daysAgo(8), articleCount: 3 },
		{ version: 1, createdAt: daysAgo(15), articleCount: 2 },
	],
};

export const THEME_EXPECTED_TEXTS = [
	THEME_PAGE.title,
	"Key points",
	...THEME_PAGE.keyPoints.map((point) => point.text),
];

const THEME_CURATIONS = [
	{
		curationId: "019a9f00-6200-7000-8000-000000000001",
		themeId: THEME_ID,
		kind: "THEME_CURATION_KIND_PROMOTE_AUGUR_INSIGHT",
		targetHash: "",
		targetText: "Do I need to stop writes to rebuild a projection?",
		userNote:
			"No. Build a shadow table from the log and switch readers once it catches up.",
		augurConversationId: AUGUR_CONVERSATION_ID,
		createdAt: daysAgo(2),
	},
];

export const REPLAY_INSIGHT_ANNOTATION = {
	annotationId: "019a9f00-6300-7000-8000-000000000001",
	articleId: SRC_REPLAY,
	stance: "ANNOTATION_STANCE_INSIGHT",
	excerpt:
		"Every drift we found came from a projector that looked up the current row instead of trusting the event.",
	note: "Projectors trust the event, never the current row.",
	createdAt: daysAgo(11),
};

export const IDEMPOTENCY_QUESTION_ANNOTATION = {
	annotationId: "019a9f00-6300-7000-8000-000000000002",
	articleId: SRC_IDEMPOTENCY,
	stance: "ANNOTATION_STANCE_QUESTION",
	excerpt: "",
	note: "Is a natural key enough, or does this need a separate dedupe table?",
	createdAt: daysAgo(12),
};

const THEME_SOURCE_ANNOTATIONS = [
	REPLAY_INSIGHT_ANNOTATION,
	IDEMPOTENCY_QUESTION_ANNOTATION,
];

export const THEME_LIST = [
	{
		themeId: THEME_ID,
		title: THEME_PAGE.title,
		latestVersion: 3,
		articleCount: 5,
		updatedAt: daysAgo(1),
		lastOpenedAt: daysAgo(6),
		lastOpenedVersion: 2,
	},
	{
		themeId: "019a9f00-6000-7000-8000-000000000002",
		title: "Small language models at the edge",
		latestVersion: 1,
		articleCount: 3,
		updatedAt: daysAgo(2),
		lastOpenedVersion: 0,
	},
	{
		themeId: "019a9f00-6000-7000-8000-000000000003",
		title: "Zero-copy I/O in Rust services",
		latestVersion: 2,
		articleCount: 4,
		updatedAt: daysAgo(4),
		lastOpenedAt: daysAgo(3),
		lastOpenedVersion: 2,
	},
	{
		themeId: "019a9f00-6000-7000-8000-000000000004",
		title: "Worker pools and structured concurrency in Go",
		latestVersion: 4,
		articleCount: 7,
		updatedAt: daysAgo(6),
		lastOpenedAt: daysAgo(5),
		lastOpenedVersion: 4,
	},
	{
		themeId: "019a9f00-6000-7000-8000-000000000005",
		title: "Typography for long reading on screens",
		latestVersion: 2,
		articleCount: 3,
		updatedAt: daysAgo(9),
		lastOpenedAt: daysAgo(9),
		lastOpenedVersion: 2,
	},
	{
		themeId: "019a9f00-6000-7000-8000-000000000006",
		title: "Clocks, gravity and precision measurement",
		latestVersion: 1,
		articleCount: 2,
		updatedAt: daysAgo(13),
		lastOpenedAt: daysAgo(12),
		lastOpenedVersion: 1,
	},
];

export async function mockThemeRoutes(page: Page): Promise<void> {
	await Promise.all([
		page.route(THEME_RPCS.listThemes, (route) =>
			fulfillJson(route, { themes: THEME_LIST }),
		),
		page.route(THEME_RPCS.getTheme, (route) => fulfillJson(route, THEME_PAGE)),
		page.route(THEME_RPCS.recordThemeOpened, (route) => fulfillJson(route, {})),
		page.route(THEME_RPCS.listThemeCurations, (route) =>
			fulfillJson(route, { curations: THEME_CURATIONS }),
		),
		page.route(THEME_RPCS.listArticleAnnotations, (route) =>
			fulfillJson(route, { annotations: THEME_SOURCE_ANNOTATIONS }),
		),
	]);
}
