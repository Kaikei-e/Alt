import type { Page } from "@playwright/test";
import { CONNECT_RPC_PATHS } from "../fixtures/mockData";
import {
	buildConnectionFixtures,
	CONNECTIONS_ORIGIN_ARTICLE_ID,
	REVISIT_INSIGHT_ID,
	REVISIT_QUESTION_ID,
	REVISIT_RELATED_ID,
} from "../infra/data/takeaways";
import { fulfillJson } from "../utils/mockHelpers";

const FETCH_CONTENT =
	"**/api/v2/alt.articles.v2.ArticleService/FetchArticleContent";

function takeaway(
	id: string,
	n: number,
	stance: string,
	note: string,
): Record<string, unknown> {
	return {
		annotation: {
			annotationId: id,
			articleId: `01938e82-7c00-7a7b-9b11-${String(n).padStart(12, "0")}`,
			stance,
			excerpt: "",
			note,
			createdAt: "2026-11-10T08:00:00Z",
		},
		articleTitle: `Seed article ${n}`,
		articleUrl: `https://example.com/seed-${n}`,
		themeIds: [],
		resolutionNote: "",
	};
}

export interface RevisitMockState {
	hideCalls: string[];
	resolveCalls: Array<{ annotationId: string; resolutionNote: string }>;
}

/**
 * Per-test stateful mock of the revisit RPCs. The shared mock backend is
 * process-wide, so tests that mutate takeaways stay on page.route.
 */
export async function mockRevisitRpcs(
	page: Page,
	options: { dueItems?: boolean } = {},
): Promise<RevisitMockState> {
	const state: RevisitMockState = { hideCalls: [], resolveCalls: [] };
	let rows = [
		{
			takeaway: takeaway(
				REVISIT_INSIGHT_ID,
				1,
				"ANNOTATION_STANCE_INSIGHT",
				"Arenas beat per-object frees",
			),
			reason: "REVISIT_REASON_SAVED_DAYS_AGO",
			daysSinceSaved: 10,
		},
		{
			takeaway: takeaway(
				REVISIT_QUESTION_ID,
				2,
				"ANNOTATION_STANCE_QUESTION",
				"Does this hold under backpressure?",
			),
			reason: "REVISIT_REASON_OPEN_QUESTION",
			daysSinceSaved: 12,
		},
		{
			takeaway: takeaway(
				REVISIT_RELATED_ID,
				3,
				"ANNOTATION_STANCE_INSIGHT",
				"Supply chains are the real constraint",
			),
			reason: "REVISIT_REASON_RELATED_RECENT_READ",
			daysSinceSaved: 14,
			relatedArticleId: "01938e82-7c00-7a7b-9b10-000000000777",
			relatedArticleTitle: "Chip supply chains",
		},
	];
	if (options.dueItems === false) rows = [];
	const idOf = (r: (typeof rows)[number]) =>
		(r.takeaway.annotation as { annotationId: string }).annotationId;

	await page.route(CONNECT_RPC_PATHS.getReadTodayQueue, (route) =>
		fulfillJson(route, { items: [], cap: 7, readCountSince: 0 }),
	);
	await page.route(CONNECT_RPC_PATHS.listRevisitTakeaways, (route) =>
		fulfillJson(route, {
			items: rows,
			selectorVersion: 1,
			totalCount: 42,
			totalCountCapped: false,
		}),
	);
	await page.route(CONNECT_RPC_PATHS.hideTakeawayFromRevisit, (route) => {
		const body = route.request().postDataJSON() as { annotationId: string };
		state.hideCalls.push(body.annotationId);
		rows = rows.filter((r) => idOf(r) !== body.annotationId);
		return fulfillJson(route, {});
	});
	await page.route(CONNECT_RPC_PATHS.resolveTakeawayQuestion, (route) => {
		const body = route.request().postDataJSON() as {
			annotationId: string;
			resolutionNote: string;
		};
		state.resolveCalls.push({
			annotationId: body.annotationId,
			resolutionNote: body.resolutionNote,
		});
		rows = rows.filter((r) => idOf(r) !== body.annotationId);
		return fulfillJson(route, {});
	});
	return state;
}

export interface ConnectionsMockState {
	judgeCalls: Array<{
		originArticleId: string;
		targetArticleId: string;
		judgment: string;
	}>;
}

/** Article page with content, plus per-test connection RPC mocks. */
export async function mockArticleWithConnections(
	page: Page,
	connections:
		| Array<{ targetArticleId: string; judgment: string }>
		| "fixtures",
): Promise<ConnectionsMockState> {
	const state: ConnectionsMockState = { judgeCalls: [] };
	const rows =
		connections === "fixtures" ? buildConnectionFixtures() : connections;
	const content = {
		content: "<p>Article body for connections.</p>",
		article_id: CONNECTIONS_ORIGIN_ARTICLE_ID,
	};
	await page.route(FETCH_CONTENT, (route) => fulfillJson(route, content));
	await page.route("**/api/client/articles/content**", (route) =>
		fulfillJson(route, content),
	);
	await page.route(CONNECT_RPC_PATHS.listArticleConnections, (route) =>
		fulfillJson(route, { connections: rows }),
	);
	await page.route(CONNECT_RPC_PATHS.judgeArticleConnection, (route) => {
		const body = route.request().postDataJSON() as {
			originArticleId: string;
			targetArticleId: string;
			judgment: string;
		};
		state.judgeCalls.push(body);
		for (const row of rows) {
			if (row.targetArticleId === body.targetArticleId) {
				row.judgment = body.judgment;
			}
		}
		return fulfillJson(route, {});
	});
	return state;
}

export const CONNECTIONS_ARTICLE_PATH = `./articles/${CONNECTIONS_ORIGIN_ARTICLE_ID}?url=https%3A%2F%2Fexample.com%2Fai-trends&title=AI%20Trends`;
