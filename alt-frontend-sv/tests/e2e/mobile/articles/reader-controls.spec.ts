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

	test("keeps the actions reachable from the back row, and Read next lands on the next title", async ({
		page,
	}) => {
		const ids = ["1", "2", "3"].map(
			(tail) => `01938e82-7c00-7a7b-9b10-00000000000${tail}`,
		);
		await page.setViewportSize({ width: 390, height: 640 });
		await page.route("**/api/v2/**", (route) => fulfillJson(route, {}));
		await page.route(CONNECT_RPC_PATHS.getReadTodayQueue, (route) =>
			fulfillJson(route, {
				items: ids.map((articleId, index) => ({
					articleId,
					title: `Queued ${index + 1}`,
					url: `https://example.com/q${index + 1}`,
					sourceName: "example.com",
					queuedAt: new Date().toISOString(),
					expiresAt: new Date(Date.now() + 3600_000).toISOString(),
				})),
				cap: 7,
				readCountSince: 0,
			}),
		);
		await page.route(CONNECT_RPC_PATHS.fetchArticleContent, (route) =>
			fulfillJson(route, {
				content: "<p>A long paragraph of the article body.</p>".repeat(80),
				articleId: ids[0],
			}),
		);
		await page.goto(
			`./articles/${ids[0]}?url=https%3A%2F%2Fexample.com%2Fq1&title=Queued+1`,
		);

		const more = page.getByRole("button", { name: "More actions" });
		await expect(page.getByText("A long paragraph").first()).toBeVisible();
		await expect(more).toHaveCount(0);
		await page.getByText("A long paragraph").nth(60).scrollIntoViewIfNeeded();
		await more.click();
		const panel = page.getByRole("group", { name: "All article actions" });
		await expect(
			panel.getByRole("button", { name: "Summarize" }),
		).toBeInViewport();
		await page.keyboard.press("Escape");
		await expect(panel).toHaveCount(0);
		await expect(more).toBeFocused();

		await page.getByRole("button", { name: "Read next" }).click();
		await expect(
			page.getByRole("heading", { level: 1, name: "Queued 2" }),
		).toBeFocused();
	});
});
