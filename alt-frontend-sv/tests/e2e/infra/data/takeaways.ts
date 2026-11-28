/**
 * Fixtures for the takeaway revisit / index and article-end connection RPCs.
 * Wire format mirrors the Connect JSON mapping of alt.reading.v1.
 */

export interface MockTakeaway {
	annotationId: string;
	articleId: string;
	stance: string;
	excerpt: string;
	note: string;
	createdAt: string;
	articleTitle: string;
	articleUrl: string;
	themeIds: string[];
	hiddenAt?: string;
	resolvedAt?: string;
	resolutionNote: string;
}

export interface MockConnection {
	targetArticleId: string;
	title: string;
	url: string;
	readAt: string;
	takeaways: Array<{
		annotationId: string;
		articleId: string;
		stance: string;
		excerpt: string;
		note: string;
		createdAt: string;
	}>;
	judgment: string;
}

export const TAKEAWAY_SEED_COUNT = 34;
export const REVISIT_INSIGHT_ID = "01938e82-7c00-7a7b-9b20-000000000001";
export const REVISIT_QUESTION_ID = "01938e82-7c00-7a7b-9b20-000000000002";
export const REVISIT_RELATED_ID = "01938e82-7c00-7a7b-9b20-000000000003";

/** Origin article whose connections the mock returns; every other origin gets none. */
export const CONNECTIONS_ORIGIN_ARTICLE_ID =
	"01938e82-7c00-7a7b-9b10-000000000001";

const DAY_MS = 24 * 60 * 60 * 1000;

function seedId(n: number): string {
	return `01938e82-7c00-7a7b-9b20-${String(n).padStart(12, "0")}`;
}

/** 34 takeaways, newest first; the oldest ones fall in October so the index spans two months. */
export function buildTakeawaySeed(now: Date = new Date()): MockTakeaway[] {
	return Array.from({ length: TAKEAWAY_SEED_COUNT }, (_, i) => {
		const n = i + 1;
		const stance =
			n === 2 ? "ANNOTATION_STANCE_QUESTION" : "ANNOTATION_STANCE_INSIGHT";
		return {
			annotationId: seedId(n),
			articleId: `01938e82-7c00-7a7b-9b11-${String(n).padStart(12, "0")}`,
			stance,
			excerpt: n === 1 ? "Arenas avoid per-object frees." : "",
			note:
				n === 2
					? "Does this hold under backpressure?"
					: `Takeaway note number ${n}`,
			createdAt: new Date(now.getTime() - (n * 2 + 8) * DAY_MS).toISOString(),
			articleTitle: `Seed article ${n}`,
			articleUrl: `https://example.com/seed-${n}`,
			themeIds: n === 1 ? ["01938e82-7c00-7a7b-9b10-100000000001"] : [],
			resolutionNote: "",
		};
	});
}

export function buildConnectionFixtures(): MockConnection[] {
	return [
		{
			targetArticleId: "01938e82-7c00-7a7b-9b10-000000000101",
			title: "Zero-copy parsing in practice",
			url: "https://example.com/zero-copy",
			readAt: "2026-11-03T08:00:00Z",
			takeaways: [
				{
					annotationId: "01938e82-7c00-7a7b-9b20-000000000901",
					articleId: "01938e82-7c00-7a7b-9b10-000000000101",
					stance: "ANNOTATION_STANCE_INSIGHT",
					excerpt: "",
					note: "Allocation count matters more than raw throughput",
					createdAt: "2026-11-03T09:00:00Z",
				},
			],
			judgment: "CONNECTION_JUDGMENT_UNSPECIFIED",
		},
		{
			targetArticleId: "01938e82-7c00-7a7b-9b10-000000000102",
			title: "Backpressure in log pipelines",
			url: "https://example.com/backpressure",
			readAt: "2026-10-21T08:00:00Z",
			takeaways: [],
			judgment: "CONNECTION_JUDGMENT_UNSPECIFIED",
		},
	];
}
