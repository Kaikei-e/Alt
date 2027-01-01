import { buildConnectFeedItem } from "../../fixtures/factories";
import { CONNECT_RPC_PATHS } from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import { fulfillJson } from "../../utils/mockHelpers";

test.describe("Reader controls on a narrow screen", () => {
	test("the list's own buttons keep the width of their labels", async ({
		page,
		mobileViewedPage,
	}) => {
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, {
				data: [buildConnectFeedItem({ title: "Read Article" })],
				nextCursor: "",
				hasMore: false,
			}),
		);
		await mobileViewedPage.goto();

		const button = mobileViewedPage.feedList.getByRole("button", {
			name: "Show details for Read Article",
		});
		await expect(button).toBeVisible();
		const overflow = await button.evaluate((el) => {
			const label = document.createRange();
			label.selectNodeContents(el);
			return (
				label.getBoundingClientRect().width - el.getBoundingClientRect().width
			);
		});
		expect(overflow).toBeLessThanOrEqual(0);
	});

	test("every action stays on screen when the page is zoomed to 200%", async ({
		page,
	}) => {
		await page.setViewportSize({ width: 180, height: 390 });
		await page.route("**/api/v2/**", (route) => fulfillJson(route, {}));
		await page.route(
			"**/api/v2/alt.articles.v2.ArticleService/FetchArticleContent",
			(route) =>
				fulfillJson(route, {
					content: "<p>Zoomed article body.</p>",
					articleId: "art-zoom",
				}),
		);
		await page.goto(
			"./articles/art-zoom?url=https%3A%2F%2Fexample.com%2Fz&title=Zoomed",
		);
		await expect(page.getByText("Zoomed article body.")).toBeVisible();

		await page.getByRole("button", { name: "More", exact: true }).click();
		const row = page.getByRole("group", { name: "Article actions" });
		const controls = [
			page.locator("header").getByRole("link", { name: "Today" }),
			...(await row.getByRole("button").all()),
			...(await row.getByRole("link").all()),
			...(await page
				.getByTestId("reader-more-panel")
				.getByRole("button")
				.all()),
		];
		// Back; Summarize, Translate, Open original, More; two behind it.
		expect(controls).toHaveLength(7);
		for (const control of controls) {
			await control.scrollIntoViewIfNeeded();
			const box = await control.boundingBox();
			expect(box?.x).toBeGreaterThanOrEqual(0);
			expect((box?.x ?? 0) + (box?.width ?? 0)).toBeLessThanOrEqual(180);
		}
		expect(
			await page.evaluate(() => document.documentElement.scrollWidth),
		).toBe(180);
	});
});
