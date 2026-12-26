import {
	CONNECT_FEEDS_RESPONSE,
	CONNECT_READ_FEEDS_EMPTY_RESPONSE,
	CONNECT_RPC_PATHS,
} from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import { gotoMobileRoute } from "../../helpers/navigation";
import { MOCK_CONNECT_FEEDS } from "../../infra/data/feeds";
import { fulfillConnectStream, fulfillJson } from "../../utils/mockHelpers";

// Still December 25 for the server, already December 26 for the reader.
const ARRIVED = "2026-12-25T16:30:00Z";

const BROWSER_FEEDS = {
	...CONNECT_FEEDS_RESPONSE,
	data: CONNECT_FEEDS_RESPONSE.data.map((feed) => ({
		...feed,
		createdAt: ARRIVED,
	})),
};

test.describe("mobile feeds — the reader's own clock", () => {
	test.use({ timezoneId: "Asia/Tokyo" });

	test.beforeEach(async ({ page }) => {
		await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
			fulfillJson(route, BROWSER_FEEDS),
		);
		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, BROWSER_FEEDS),
		);
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);
		await page.route(
			"**/api/v2/alt.feeds.v2.FeedService/ListSubscriptions",
			(route) => fulfillJson(route, { subscriptions: [] }),
		);
		await page.route(CONNECT_RPC_PATHS.fetchArticleContent, (route) =>
			fulfillJson(route, { content: "", articleId: "", url: "" }),
		);
	});

	test("the mock server hands out the same arrival time", () => {
		expect(MOCK_CONNECT_FEEDS[0]?.createdAt).toBe(ARRIVED);
	});

	test("the feed list shows the reader's day and time on both visits", async ({
		page,
	}) => {
		await gotoMobileRoute(page, "feeds");
		const card = page.getByRole("article", { name: /Feed: AI Trends/i });
		await expect(card).toContainText("Dec 26, 2026, 1:30 AM");

		await page.reload();
		await expect(card).toContainText("Dec 26, 2026, 1:30 AM");
	});

	test("the gallery shows the reader's day", async ({ page }) => {
		await gotoMobileRoute(page, "feeds/visual-preview");
		await expect(page.getByTestId("gallery-tile").first()).toContainText(
			"Dec 26, 2026",
		);
	});

	test("the swipe card drawn by the server shows the reader's day on both visits", async ({
		page,
	}) => {
		const dateline = page
			.getByTestId("visual-preview-card")
			.first()
			.locator(".card-dateline");

		await gotoMobileRoute(page, "feeds/swipe/visual-preview");
		await expect(dateline).toHaveText("Dec 26, 2026");

		await page.reload();
		await expect(dateline).toHaveText("Dec 26, 2026");
	});

	test("today's unread is counted from the reader's midnight", async ({
		page,
		mobileStatsPage,
	}) => {
		await page.clock.setFixedTime(new Date(ARRIVED));
		await page.route(CONNECT_RPC_PATHS.streamFeedStats, (route) =>
			fulfillConnectStream(route, []),
		);
		await page.route(CONNECT_RPC_PATHS.getDetailedFeedStats, (route) =>
			fulfillJson(route, {
				feedAmount: 12,
				articleAmount: 345,
				unsummarizedFeedAmount: 7,
			}),
		);
		await page.route(CONNECT_RPC_PATHS.getUnreadCount, (route) =>
			fulfillJson(route, { count: 42 }),
		);

		const counted = page.waitForRequest(CONNECT_RPC_PATHS.getUnreadCount);
		await mobileStatsPage.goto();

		expect((await counted).postDataJSON()).toEqual({
			since: "2026-12-25T15:00:00Z",
		});
	});
});
