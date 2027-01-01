import type { Page } from "@playwright/test";
import { expect, test } from "../../fixtures/pomFixtures";
import { fulfillJson } from "../../utils/mockHelpers";

const FILLER = Array.from(
	{ length: 40 },
	(_, i) => `<p>Paragraph ${i + 1} of an article written for this test.</p>`,
).join("");
const BODY = `<p>The claim.<sup id="ref1"><a href="#note1">1</a></sup></p>${FILLER}<ol><li id="note1">The note. <a href="#ref1">Back to the claim</a></li></ol>${FILLER}`;

async function serveArticle(page: Page) {
	await page.route(
		"**/api/v2/alt.articles.v2.ArticleService/FetchArticleContent",
		(route) => fulfillJson(route, { content: BODY, articleId: "art-notes" }),
	);
}

async function followTheNoteAndReturn(page: Page) {
	const claim = page.getByText("The claim.");
	const note = page.getByText("The note.");
	await expect(claim).toBeVisible();
	// The body brings the article's own id, which goes into the address.
	await expect(page).toHaveURL(/\/articles\/art-notes/);
	const address = page.url();
	const entries = await page.evaluate(() => history.length);
	await expect(note).not.toBeInViewport();

	await page.locator("sup a").tap();
	await expect(note).toBeInViewport();
	await expect(claim).not.toBeInViewport();

	await page.getByRole("link", { name: /^Back to the claim/ }).tap();
	await expect(claim).toBeInViewport();

	expect(page.context().pages()).toHaveLength(1);
	expect(page.url()).toBe(address);
	expect(await page.evaluate(() => history.length)).toBe(entries);
}

test.describe("Footnotes in an article", () => {
	test("move inside the article's own page", async ({ page }) => {
		await serveArticle(page);
		await page.goto(
			"./articles/art-notes?url=https%3A%2F%2Fexample.com%2Fnotes&title=Notes",
		);
		await followTheNoteAndReturn(page);
	});

	test("move inside the article opened over a list, which still closes at once", async ({
		page,
		mobileFeedsPage,
	}) => {
		await serveArticle(page);
		await mobileFeedsPage.goto();
		await page
			.getByRole("button", { name: /^Show details/ })
			.first()
			.tap();
		const reader = page.getByTestId("reader-overlay");
		await expect(reader).toBeVisible();
		await followTheNoteAndReturn(page);

		await page.getByTestId("reader-overlay-close").tap();
		await expect(reader).toHaveCount(0);
		await expect(page).toHaveURL(/\/feeds$/);
	});
});
