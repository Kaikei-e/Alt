import {
	CONNECT_FEEDS_RESPONSE,
	CONNECT_READ_FEEDS_EMPTY_RESPONSE,
	CONNECT_RPC_PATHS,
} from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import { fulfillJson } from "../../utils/mockHelpers";

test.describe("mobile feeds routes", () => {
	test("feeds list renders with multiple cards", async ({
		page,
		mobileFeedsPage,
	}) => {
		// Mock Connect-RPC endpoints
		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, CONNECT_FEEDS_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);

		await mobileFeedsPage.goto();

		// Wait for feed cards to render (auto-waits through SystemLoader)
		const cards = page.getByTestId("feed-card-container");
		await expect(cards.first()).toBeVisible({ timeout: 10000 });
		const cardCount = await cards.count();
		expect(cardCount).toBeGreaterThan(0);

		// Check first feed card
		const firstCard = page.getByRole("article", {
			name: /Feed: AI Trends/i,
		});
		await expect(firstCard).toBeVisible();

		// Verify it has the expected content
		await expect(
			firstCard.getByText("Deep dive into the ecosystem"),
		).toBeVisible();

		// Verify mark as read button exists and is clickable
		const markAsReadButton = firstCard.getByRole("button", {
			name: "Mark as read: AI Trends",
		});
		await expect(markAsReadButton).toBeVisible();
		await expect(markAsReadButton).toBeEnabled();
	});

	test("pressing a row opens the article, and the screen is called Library", async ({
		page,
		mobileFeedsPage,
	}) => {
		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, CONNECT_FEEDS_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);

		await mobileFeedsPage.goto();
		await expect(mobileFeedsPage.pageTitle).toBeVisible();
		await expect(page).toHaveTitle("Library - Alt");

		// The excerpt is part of the same target as the title.
		await expect(page.locator("body.hydrated")).toBeAttached();
		const excerpt = page.getByText("Deep dive into the ecosystem.");
		await expect(excerpt).toBeVisible();
		const box = await excerpt.boundingBox();
		if (!box) throw new Error("the excerpt is not on screen");
		await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);

		await expect(page.getByTestId("reader-overlay")).toBeVisible();
	});

	test("a mark-as-read can be undone before the server hears of it", async ({
		page,
		mobileFeedsPage,
	}) => {
		let marked = 0;
		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, CONNECT_FEEDS_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.markAsRead, (route) => {
			marked += 1;
			return fulfillJson(route, { message: "ok" });
		});

		await mobileFeedsPage.goto();
		await page.getByRole("button", { name: "Mark as read: AI Trends" }).click();
		await page.getByRole("button", { name: "Undo" }).click();

		await expect(
			page.getByRole("article", { name: "Feed: AI Trends" }),
		).toBeVisible();
		expect(marked).toBe(0);
	});
});
