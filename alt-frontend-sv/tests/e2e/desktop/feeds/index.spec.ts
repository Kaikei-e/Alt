import {
	CONNECT_ARTICLE_CONTENT_RESPONSE,
	CONNECT_FEEDS_EMPTY_RESPONSE,
	CONNECT_FEEDS_NAVIGATION_RESPONSE,
	CONNECT_FEEDS_RESPONSE,
	CONNECT_FEEDS_WITHOUT_ARTICLE_ID,
	CONNECT_MARK_AS_READ_RESPONSE,
	CONNECT_READ_FEEDS_EMPTY_RESPONSE,
	CONNECT_RPC_PATHS,
} from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import { expectTextBesideRail } from "../../helpers/readerLayout";
import { DesktopFeedsPage } from "../../pages/desktop/DesktopFeedsPage";
import { fulfillJson } from "../../utils/mockHelpers";

test.describe("Desktop Feeds", () => {
	let feedsPage: DesktopFeedsPage;

	test.beforeEach(async ({ page }) => {
		feedsPage = new DesktopFeedsPage(page);

		// Mock Connect-RPC endpoints
		await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
			fulfillJson(route, CONNECT_FEEDS_RESPONSE),
		);

		// Mock read feeds (empty)
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);

		// Mock article content (auto-fetched on modal open)
		await page.route(CONNECT_RPC_PATHS.fetchArticleContent, (route) =>
			fulfillJson(route, CONNECT_ARTICLE_CONTENT_RESPONSE),
		);
	});

	test("renders feed grid with cards", async () => {
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Verify page title
		await expect(feedsPage.pageTitle).toBeVisible();

		// Verify feeds are displayed
		const feedCount = await feedsPage.getFeedCount();
		expect(feedCount).toBe(2);
	});

	test("displays feed card titles correctly", async () => {
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Check specific feed titles exist
		await expect(feedsPage.getFeedCardByTitle("AI Trends")).toBeVisible();
		await expect(feedsPage.getFeedCardByTitle("Svelte 5 Tips")).toBeVisible();
	});

	test("opens feed detail modal on card click", async ({ page }) => {
		let markAsReadCalled = false;
		await page.route(CONNECT_RPC_PATHS.markAsRead, (route) => {
			markAsReadCalled = true;
			return fulfillJson(route, CONNECT_MARK_AS_READ_RESPONSE);
		});

		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Click on a feed card
		await feedsPage.selectFeed("AI Trends");

		// Verify overlay is open with correct content and URL
		await expect(feedsPage.feedDetailModal).toBeVisible();
		await feedsPage.expectModalTitle("AI Trends");
		await expect
			.poll(() => new URL(page.url()).pathname)
			.toBe("/articles/article-123");

		// Opening must not mark the article as read
		expect(markAsReadCalled).toBe(false);

		// Verify action buttons are present
		await expect(feedsPage.markAsReadButton).toBeVisible();
		await expect(
			page.getByRole("button", {
				name: /fetch article|fetch again|fetching/i,
			}),
		).toBeVisible();
	});

	test("closes feed detail modal", async () => {
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Open and close modal
		await feedsPage.selectFeed("AI Trends");
		await expect(feedsPage.feedDetailModal).toBeVisible();

		await feedsPage.closeModal();
		await expect(feedsPage.feedDetailModal).not.toBeVisible();
	});

	test("marks feed as read and navigates to next feed", async ({ page }) => {
		// Mock mark as read endpoint (Connect-RPC)
		await page.route(CONNECT_RPC_PATHS.markAsRead, (route) =>
			fulfillJson(route, CONNECT_MARK_AS_READ_RESPONSE),
		);

		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		await expect(feedsPage.getFeedCards().first()).toBeVisible();
		const initialCount = await feedsPage.getFeedCount();

		// Open first feed and mark as read
		await feedsPage.selectFeed("AI Trends");
		await feedsPage.expectModalTitle("AI Trends");

		// Mark as read - should navigate to next feed (Svelte 5 Tips)
		await feedsPage.markAsReadButton.click();

		// Modal should still be visible but showing next feed
		await expect(feedsPage.feedDetailModal).toBeVisible();
		await feedsPage.expectModalTitle("Svelte 5 Tips");

		// Feed count should decrease by 1
		const newCount = await feedsPage.getFeedCount();
		expect(newCount).toBe(initialCount - 1);
	});

	test("marks last feed as read and closes modal", async ({ page }) => {
		// Override the feeds mock to prevent infinite scroll from fetching more
		await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
			fulfillJson(route, {
				...CONNECT_FEEDS_RESPONSE,
				hasMore: false, // Prevent infinite scroll from loading more
				nextCursor: "",
			}),
		);

		// Mock mark as read endpoint (Connect-RPC)
		await page.route(CONNECT_RPC_PATHS.markAsRead, (route) =>
			fulfillJson(route, CONNECT_MARK_AS_READ_RESPONSE),
		);

		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Open last feed (Svelte 5 Tips is second and last)
		await feedsPage.selectFeed("Svelte 5 Tips");
		await feedsPage.expectModalTitle("Svelte 5 Tips");

		// Mark as read - should close modal since it's the last feed
		await feedsPage.markAsReadButton.click();

		// Modal should close
		await expect(feedsPage.feedDetailModal).not.toBeVisible();
	});

	test("shows empty state when no feeds", async ({ page }) => {
		// Override with empty response (Connect-RPC)
		await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
			fulfillJson(route, CONNECT_FEEDS_EMPTY_RESPONSE),
		);

		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Verify empty state
		await expect(feedsPage.emptyState).toBeVisible();
	});

	test("shows error state on API failure", async ({ page }) => {
		// Mock error response (Connect-RPC)
		await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
			fulfillJson(route, { code: "internal", message: "Server error" }, 500),
		);

		await feedsPage.goto();

		// Wait for loading to complete
		await expect(feedsPage.loadingSpinner).not.toBeVisible({ timeout: 15000 });

		// Verify error message
		await expect(feedsPage.errorMessage).toBeVisible();
	});

	test("auto-fetches article content when modal opens", async () => {
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Open modal - article should be auto-fetched (mock is set in beforeEach)
		await feedsPage.selectFeed("AI Trends");

		// "Fetch again" appears once the content has loaded, without a click
		await expect(
			feedsPage.page.getByRole("button", { name: "Fetch again" }),
		).toBeVisible({ timeout: 10000 });
	});

	test("mark as read is always enabled regardless of articleId", async ({
		page,
	}) => {
		// Override feeds with feed that has no articleId (not saved)
		await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
			fulfillJson(route, CONNECT_FEEDS_WITHOUT_ARTICLE_ID),
		);

		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Open modal - Mark as Read should be immediately available
		await feedsPage.selectFeed("AI Trends");
		await expect(feedsPage.markAsReadButton).toBeVisible();
		await expect(feedsPage.markAsReadButton).toBeEnabled();
	});

	test("renders editorial rail inside FeedDetailModal on wide viewport", async ({
		page,
	}) => {
		await page.setViewportSize({ width: 1440, height: 900 });
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		await feedsPage.selectFeed("AI Trends");
		await expect(feedsPage.feedDetailModal).toBeVisible();

		const rail = feedsPage.feedDetailModal.getByTestId("article-rail");
		await expect(rail).toBeVisible({ timeout: 10000 });
		// Rail carries the excerpt copy surfaced from feed.description
		await expect(rail.getByText(/deep dive into the ecosystem/i)).toBeVisible();
		// Rail carries the EXCERPT and SOURCE kicker labels
		await expect(rail.getByText(/^excerpt$/i)).toBeVisible();
		await expect(rail.getByText(/^source$/i)).toBeVisible();
		await expect(rail.getByText(/example\.com/i)).toBeVisible();
	});

	for (const width of [1280, 1442, 1920]) {
		test(`the overlay's text reaches its side column at ${width}px`, async ({
			page,
		}) => {
			await page.setViewportSize({ width, height: 900 });
			await feedsPage.goto();
			await feedsPage.waitForFeedsLoaded();
			await feedsPage.selectFeed("AI Trends");
			await expect(
				feedsPage.feedDetailModal.locator(".article-content").first(),
			).toBeVisible();
			await expectTextBesideRail(feedsPage.feedDetailModal);
		});
	}

	test("comes back from a tag's page to the article that was selected", async ({
		page,
	}) => {
		await page.setViewportSize({ width: 1280, height: 800 });
		await page.route("**/FetchArticleTags", (route) =>
			fulfillJson(route, { tags: [{ id: "1", name: "tls" }] }),
		);
		const withIds = {
			...CONNECT_FEEDS_RESPONSE,
			data: CONNECT_FEEDS_RESPONSE.data.map((feed, i) => ({
				...feed,
				articleId: `article-${i}`,
			})),
		};
		await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
			fulfillJson(route, withIds),
		);
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		await feedsPage.getFeedCardByTitle("Svelte 5 Tips").click();
		const panel = page.getByRole("region", { name: "Selected article" });
		await panel.getByRole("link", { name: "tls" }).click();
		await expect(page).toHaveURL(/articles\/by-tag/);
		await page.goBack();

		await expect(panel.getByRole("heading", { level: 2 })).toHaveText(
			"Svelte 5 Tips",
		);
	});

	test("lists the rows one under another on large screens", async ({
		page,
	}) => {
		await page.setViewportSize({ width: 1280, height: 800 });
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		const [first, second] = await Promise.all(
			["AI Trends", "Svelte 5 Tips"].map((title) =>
				feedsPage.getFeedCardByTitle(title).boundingBox(),
			),
		);
		expect(second?.x).toBe(first?.x);
		expect(second?.y).toBeGreaterThan(first?.y ?? 0);
		await expect(page.getByRole("heading", { level: 1 })).toHaveText("Library");
		await expect(page).toHaveTitle("Library - Alt");
	});
});

test.describe("Desktop Feeds - Accessibility", () => {
	test("feed cards have accessible labels", async ({ page }) => {
		const feedsPage = new DesktopFeedsPage(page);

		// Mock Connect-RPC endpoints
		await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
			fulfillJson(route, CONNECT_FEEDS_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);

		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Verify cards have aria-labels
		const cards = feedsPage.getFeedCards();
		const count = await cards.count();

		for (let i = 0; i < count; i++) {
			const ariaLabel = await cards.nth(i).getAttribute("aria-label");
			expect(ariaLabel).toMatch(/^Open .+$/);
		}
	});
});

test.describe("Desktop Feeds - Modal Navigation", () => {
	let feedsPage: DesktopFeedsPage;

	test.beforeEach(async ({ page }) => {
		feedsPage = new DesktopFeedsPage(page);

		// Mock with 3 feeds for navigation testing
		await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
			fulfillJson(route, CONNECT_FEEDS_NAVIGATION_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);
		// Mock article content
		await page.route(CONNECT_RPC_PATHS.fetchArticleContent, (route) =>
			fulfillJson(route, CONNECT_ARTICLE_CONTENT_RESPONSE),
		);
	});

	test("shows next arrow but not previous arrow on first feed", async () => {
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Click on first feed
		await feedsPage.selectFeed("First Feed");
		await feedsPage.expectModalTitle("First Feed");

		// Next is enabled, previous is disabled on the first feed
		await expect(feedsPage.nextFeedButton).toBeVisible();
		await expect(feedsPage.nextFeedButton).toBeEnabled();
		await expect(feedsPage.prevFeedButton).toBeDisabled();
	});

	test("shows both arrows on middle feed", async () => {
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Click on second feed
		await feedsPage.selectFeed("Second Feed");
		await feedsPage.expectModalTitle("Second Feed");

		// Should enable both arrows
		await expect(feedsPage.prevFeedButton).toBeVisible();
		await expect(feedsPage.prevFeedButton).toBeEnabled();
		await expect(feedsPage.nextFeedButton).toBeVisible();
		await expect(feedsPage.nextFeedButton).toBeEnabled();
	});

	test("shows previous arrow but not next arrow on last feed", async () => {
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Click on last feed
		await feedsPage.selectFeed("Third Feed");
		await feedsPage.expectModalTitle("Third Feed");

		// Previous is enabled, next is disabled on the last feed
		await expect(feedsPage.prevFeedButton).toBeVisible();
		await expect(feedsPage.prevFeedButton).toBeEnabled();
		await expect(feedsPage.nextFeedButton).toBeDisabled();
	});

	test("navigates to next feed using arrow button", async () => {
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Open first feed
		await feedsPage.selectFeed("First Feed");
		await feedsPage.expectModalTitle("First Feed");

		// Click next arrow
		await feedsPage.navigateToNextFeed();

		// Should now show second feed
		await feedsPage.expectModalTitle("Second Feed");
	});

	test("navigates to previous feed using arrow button", async () => {
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Open second feed
		await feedsPage.selectFeed("Second Feed");
		await feedsPage.expectModalTitle("Second Feed");

		// Click previous arrow
		await feedsPage.navigateToPreviousFeed();

		// Should now show first feed
		await feedsPage.expectModalTitle("First Feed");
	});

	test("navigates to next feed using keyboard arrow right", async () => {
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Open first feed
		await feedsPage.selectFeed("First Feed");
		await feedsPage.expectModalTitle("First Feed");

		// Press right arrow
		await feedsPage.navigateToNextFeedWithKeyboard();

		// Should now show second feed
		await feedsPage.expectModalTitle("Second Feed");
	});

	test("navigates to previous feed using keyboard arrow left", async () => {
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Open second feed
		await feedsPage.selectFeed("Second Feed");
		await feedsPage.expectModalTitle("Second Feed");

		// Press left arrow
		await feedsPage.navigateToPreviousFeedWithKeyboard();

		// Should now show first feed
		await feedsPage.expectModalTitle("First Feed");
	});

	test("can navigate through all feeds sequentially", async () => {
		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Open first feed
		await feedsPage.selectFeed("First Feed");
		await feedsPage.expectModalTitle("First Feed");

		// Navigate to second
		await feedsPage.navigateToNextFeed();
		await feedsPage.expectModalTitle("Second Feed");

		// Navigate to third
		await feedsPage.navigateToNextFeed();
		await feedsPage.expectModalTitle("Third Feed");

		// Next arrow should be disabled on last feed
		await expect(feedsPage.nextFeedButton).toBeDisabled();

		// Navigate back to second
		await feedsPage.navigateToPreviousFeed();
		await feedsPage.expectModalTitle("Second Feed");

		// Navigate back to first
		await feedsPage.navigateToPreviousFeed();
		await feedsPage.expectModalTitle("First Feed");

		// Previous arrow should be disabled on first feed
		await expect(feedsPage.prevFeedButton).toBeDisabled();
	});

	test("prefetches next 2 articles when modal opens", async ({ page }) => {
		const fetchRequests: string[] = [];

		// Monitor all requests to the article content endpoint
		page.on("request", (request) => {
			if (request.url().includes("FetchArticleContent")) {
				fetchRequests.push(request.url());
			}
		});

		await feedsPage.goto();
		await feedsPage.waitForFeedsLoaded();

		// Open first feed - should trigger prefetch of next 2 articles
		await feedsPage.selectFeed("First Feed");
		await feedsPage.expectModalTitle("First Feed");

		// Poll on the actual signal (requests observed) instead of guessing
		// a fixed settle time for the prefetch to complete.
		// Should have fetched: current (1st) + prefetched (2nd, 3rd)
		await expect
			.poll(() => fetchRequests.length, { timeout: 5000 })
			.toBeGreaterThanOrEqual(3);
	});
});
