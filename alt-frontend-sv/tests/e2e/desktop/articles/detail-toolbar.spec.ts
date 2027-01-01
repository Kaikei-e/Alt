import { expect, test } from "../../fixtures/pomFixtures";
import { fulfillJson } from "../../utils/mockHelpers";

const FETCH_CONTENT =
	"**/api/v2/alt.articles.v2.ArticleService/FetchArticleContent";

test.describe("Desktop Article Detail — toolbar layout", () => {
	test.beforeEach(async ({ page }) => {
		await page.route(FETCH_CONTENT, (route) =>
			fulfillJson(route, {
				content: "<p>body</p>",
				article_id: "art-tb-1",
			}),
		);
		await page.route("**/api/client/articles/content**", (route) =>
			fulfillJson(route, {
				content: "<p>body</p>",
				article_id: "art-tb-1",
			}),
		);

		await page.goto(
			"./articles/art-tb-1?url=https%3A%2F%2Fexample.com%2Ftb&title=Toolbar%20Test",
		);
		await page.waitForLoadState("domcontentloaded");
		await expect(page.getByText("body")).toBeVisible({ timeout: 10000 });
	});

	test("every action is a word, on one line", async ({ page }) => {
		const actions = page.getByRole("group", { name: "Article actions" });
		await expect(actions.getByRole("button")).toHaveText([
			"Summarize",
			"Translate",
		]);
		await expect(
			actions.getByRole("link", { name: "Open original" }),
		).toBeVisible();
	});

	test("open-original link and summarize button share the same height", async ({
		page,
	}) => {
		const summarizeBtn = page.getByTestId("summarize-button");
		const openOriginal = page.getByRole("link", { name: /open original/i });

		await expect(summarizeBtn).toBeVisible();
		await expect(openOriginal).toBeVisible();

		const btnBox = await summarizeBtn.boundingBox();
		const linkBox = await openOriginal.boundingBox();
		expect(btnBox).not.toBeNull();
		expect(linkBox).not.toBeNull();
		if (!btnBox || !linkBox) {
			throw new Error("toolbar control bounding box was null");
		}
		// Visual parity check: toolbar controls must align. Allow 2px of AA/
		// sub-pixel rounding slack.
		expect(Math.abs(btnBox.height - linkBox.height)).toBeLessThanOrEqual(2);
	});
});
