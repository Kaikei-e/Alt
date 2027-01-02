import type { Page } from "@playwright/test";
import { daysAgo, fulfillJson, minutesAgo } from "../helpers";
import {
	AUGUR_CONVERSATION_ID,
	SRC_CHECKPOINTS,
	SRC_IDEMPOTENCY,
	SRC_REPLAY,
	SRC_SHADOW,
	THEME_SOURCES,
} from "./themes";

export { AUGUR_CONVERSATION_ID };

export const AUGUR_RPCS = {
	getConversation: "**/api/v2/alt.augur.v2.AugurService/GetConversation",
	listConversations: "**/api/v2/alt.augur.v2.AugurService/ListConversations",
} as const;

const QUESTION = "Why would a replay disagree with what we served?";

export const AUGUR_CITATIONS = [
	{ articleId: SRC_REPLAY, age: 14 },
	{ articleId: SRC_SHADOW, age: 21 },
	{ articleId: SRC_CHECKPOINTS, age: 6 },
	{ articleId: SRC_IDEMPOTENCY, age: 15 },
].map(({ articleId, age }) => {
	const source = THEME_SOURCES.find((s) => s.articleId === articleId);
	if (!source) throw new Error(`no theme source ${articleId}`);
	return {
		url: source.url,
		title: source.title,
		publishedAt: daysAgo(age),
		kind: "CITATION_KIND_WEB",
		refId: "",
	};
});

export const AUGUR_EXPECTED_TEXTS = [
	QUESTION,
	...AUGUR_CITATIONS.map((c) => c.title),
];

export const AUGUR_CONVERSATION_RESPONSE = {
	id: AUGUR_CONVERSATION_ID,
	title: QUESTION,
	createdAt: minutesAgo(14),
	messages: [
		{
			role: "user",
			content: QUESTION,
			createdAt: minutesAgo(14),
			citations: [],
			relatedCitations: [],
		},
		{
			role: "assistant",
			content: [
				"Because a projector looked something up. One team replayed two years of events and traced every drift to projectors that read the current row instead of the event [1].",
				"Rebuild into a shadow table while readers stay on the live one, then switch in a single transaction [2]. A checkpoint per partition lets a long rebuild resume where it stopped [3].",
			].join("\n\n"),
			createdAt: minutesAgo(13),
			citations: AUGUR_CITATIONS.slice(0, 3),
			relatedCitations: [],
		},
		{
			role: "user",
			content: "Do the consumers need anything else?",
			createdAt: minutesAgo(8),
			citations: [],
			relatedCitations: [],
		},
		{
			role: "assistant",
			content:
				"Yes, an idempotency key. After a crash the same event is delivered again, and the key keeps it from counting twice [4].",
			createdAt: minutesAgo(7),
			citations: AUGUR_CITATIONS,
			relatedCitations: [],
		},
	],
};

export async function mockAugurRoutes(page: Page): Promise<void> {
	await Promise.all([
		page.route(AUGUR_RPCS.getConversation, (route) =>
			fulfillJson(route, AUGUR_CONVERSATION_RESPONSE),
		),
		page.route(AUGUR_RPCS.listConversations, (route) =>
			fulfillJson(route, { conversations: [], nextPageToken: "" }),
		),
	]);
}
