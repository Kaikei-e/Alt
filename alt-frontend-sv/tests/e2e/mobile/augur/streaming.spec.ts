import type { Page } from "@playwright/test";
import { expect, test } from "../../fixtures/pomFixtures";
import { holdAugurStream } from "../../utils/augurStream";
import { fulfillJson } from "../../utils/mockHelpers";

// Ten passages of eight articles, as retrieval hands them over before anything is cited.
const META = [1, 2, 1, 3, 4, 5, 5, 6, 7, 8].map((n) => ({
	title: `A source with a title long enough to take two lines ${n}`,
	kind: "CITATION_KIND_ARTICLE",
	refId: `article-${n}`,
}));
const ANSWER = Array.from(
	{ length: 12 },
	(_, i) => `Paragraph ${i + 1} of an answer that cites what it found [1].`,
).join("\n\n");

/** How much of the answer's text is inside the thread, in pixels. */
const shown = (page: Page) =>
	page.evaluate(() => {
		const thread = document.querySelector(".augur-thread");
		const answer = document.querySelector(".entry-prose");
		if (!thread || !answer) return 0;
		const a = answer.getBoundingClientRect();
		const t = thread.getBoundingClientRect();
		return Math.min(a.bottom, t.bottom) - Math.max(a.top, t.top);
	});

for (const viewport of [
	{ width: 390, height: 844 },
	{ width: 851, height: 393 },
]) {
	test(`the answer stays on screen while and after it is written at ${viewport.width}px`, async ({
		page,
	}) => {
		await page.setViewportSize(viewport);
		const send = await holdAugurStream(page);
		await page.goto("./augur?q=Why");

		await send({
			kind: "meta",
			meta: { conversationId: "conv-1", citations: META },
		});
		await send({ kind: "delta", delta: ANSWER });

		await expect(page.getByText(/^Paragraph 12/)).toBeInViewport();
		await expect.poll(() => shown(page)).toBeGreaterThan(100);

		await send({
			kind: "done",
			done: { answer: ANSWER, citations: META.slice(0, 7) },
		});

		await expect(page.getByRole("button", { name: "Stop" })).toHaveCount(0);
		await expect(page.getByRole("heading", { name: "Sources" })).toBeAttached();
		await expect(page.getByText(/^Paragraph 12/)).toBeInViewport();
		await expect.poll(() => shown(page)).toBeGreaterThan(100);
	});

	test(`a stored answer opens on the answer, not its sources, at ${viewport.width}px`, async ({
		page,
	}) => {
		await page.setViewportSize(viewport);
		await page.route(
			"**/api/v2/alt.augur.v2.AugurService/GetConversation",
			(route) =>
				fulfillJson(route, {
					id: "conv-1",
					title: "Why",
					messages: [
						{ role: "user", content: "Why" },
						{ role: "assistant", content: ANSWER, citations: META },
					],
				}),
		);

		await page.goto("./augur/conv-1");

		await expect(page.getByRole("heading", { name: "Sources" })).toBeAttached();
		await expect(page.getByText(/^Paragraph 12/)).toBeInViewport();
		await expect.poll(() => shown(page)).toBeGreaterThan(100);
	});
}
