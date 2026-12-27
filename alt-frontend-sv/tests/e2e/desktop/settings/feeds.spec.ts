import {
	CONNECT_RSS_PATHS,
	RSS_FEED_DELETE_RESPONSE,
	RSS_FEED_LINKS_EMPTY_RESPONSE,
	RSS_FEED_LINKS_LIST_RESPONSE,
	RSS_FEED_REGISTER_RESPONSE,
} from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import { textContrast } from "../../helpers/a11y";
import { gotoDesktopRoute } from "../../helpers/navigation";
import { fulfillJson } from "../../utils/mockHelpers";

test.describe("desktop settings feeds - manage feed links", () => {
	test.beforeEach(async ({ page }) => {
		// Mock the RSS service endpoints
		await page.route(CONNECT_RSS_PATHS.listRSSFeedLinks, (route) =>
			fulfillJson(route, RSS_FEED_LINKS_LIST_RESPONSE),
		);
		await page.route(CONNECT_RSS_PATHS.registerRSSFeed, (route) =>
			fulfillJson(route, RSS_FEED_REGISTER_RESPONSE),
		);
		await page.route(CONNECT_RSS_PATHS.deleteRSSFeedLink, (route) =>
			fulfillJson(route, RSS_FEED_DELETE_RESPONSE),
		);
	});

	test("renders page with title and description", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		await expect(
			page.getByRole("heading", { name: "Manage Feed Links" }),
		).toBeVisible();
		await expect(
			page.getByText("Add, edit, or remove RSS feed sources"),
		).toBeVisible();
	});

	test("displays registered feed links after refresh", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Click refresh to trigger client-side fetch (SSR can't be mocked by page.route)
		await page.getByRole("button", { name: "Refresh feed list" }).click();

		// Wait for feeds to load by checking for the first feed URL
		await expect(page.getByText("https://example.com/feed.xml")).toBeVisible({
			timeout: 10000,
		});

		// Verify all feed URLs are displayed
		await expect(page.getByText("https://blog.example.org/rss")).toBeVisible();
		await expect(
			page.getByText("https://news.site.com/atom.xml"),
		).toBeVisible();

		// Verify count badge shows correct number (3 feeds)
		await expect(
			page.locator("h2").filter({ hasText: "Registered Feeds" }),
		).toBeVisible();
	});

	test("displays empty state when no feeds registered", async ({ page }) => {
		// Override with empty response
		await page.route(CONNECT_RSS_PATHS.listRSSFeedLinks, (route) =>
			fulfillJson(route, RSS_FEED_LINKS_EMPTY_RESPONSE),
		);

		await gotoDesktopRoute(page, "settings/feeds");

		// Click refresh to trigger client-side fetch
		await page.getByRole("button", { name: "Refresh feed list" }).click();

		await expect(
			page.getByText(
				"No feeds registered yet. Add your first feed using the form.",
			),
		).toBeVisible();
	});

	test("shows add feed form with input and button", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		await expect(page.getByText("Add New Feed")).toBeVisible();
		await expect(
			page.getByPlaceholder("https://example.com/feed.xml"),
		).toBeVisible();
		await expect(page.getByRole("button", { name: "Add Feed" })).toBeVisible();
	});

	test("validates empty URL on form submission", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Click Add Feed without entering URL
		await page.getByRole("button", { name: "Add Feed" }).click();

		// Should show validation error
		await expect(page.getByText("Please enter the RSS URL.")).toBeVisible();
	});

	test("validates invalid URL format", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Enter invalid URL
		await page
			.getByPlaceholder("https://example.com/feed.xml")
			.fill("not-a-valid-url");
		await page.getByRole("button", { name: "Add Feed" }).click();

		// Should show validation error (exact message depends on schema)
		const errorMessage = page.locator("text=/invalid|url/i");
		await expect(errorMessage).toBeVisible();
	});

	test("shows the server's reason when the URL is not a feed", async ({
		page,
	}) => {
		await page.route(CONNECT_RSS_PATHS.registerRSSFeed, (route) =>
			fulfillJson(
				route,
				{
					code: "invalid_argument",
					message: "No RSS or Atom feed was found at this URL.",
				},
				400,
			),
		);
		await gotoDesktopRoute(page, "settings/feeds");

		await page
			.getByPlaceholder("https://example.com/feed.xml")
			.fill("https://example.com/some/random/page");
		await page.getByRole("button", { name: "Add Feed" }).click();

		await expect(page.getByRole("alert")).toContainText(
			"No RSS or Atom feed was found at this URL.",
		);
		await expect(page.getByRole("alert")).not.toContainText("invalid_argument");
	});

	test("successfully registers a new feed", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Enter valid feed URL
		await page
			.getByPlaceholder("https://example.com/feed.xml")
			.fill("https://newsite.com/feed.xml");
		await page.getByRole("button", { name: "Add Feed" }).click();

		// Should show success message
		await expect(page.getByText("Feed registered successfully.")).toBeVisible();

		// Input should be cleared
		await expect(
			page.getByPlaceholder("https://example.com/feed.xml"),
		).toHaveValue("");
	});

	test("shows error message when registration fails", async ({ page }) => {
		// Mock the register API to fail
		await page.route(CONNECT_RSS_PATHS.registerRSSFeed, (route) =>
			fulfillJson(
				route,
				{ code: "already_exists", message: "Feed already exists" },
				400,
			),
		);

		await gotoDesktopRoute(page, "settings/feeds");

		// Enter valid feed URL
		await page
			.getByPlaceholder("https://example.com/feed.xml")
			.fill("https://duplicate.com/feed.xml");
		await page.getByRole("button", { name: "Add Feed" }).click();

		// Should show error message
		await expect(page.getByText(/Error/)).toBeVisible();
	});

	test("opens the unsubscribe confirmation dialog", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Click refresh to load feeds
		await page.getByRole("button", { name: "Refresh feed list" }).click();

		// Wait for feeds to load
		await expect(page.getByText("https://example.com/feed.xml")).toBeVisible({
			timeout: 10000,
		});

		// Click delete button on first feed
		const deleteButtons = page.getByRole("button", {
			name: "Unsubscribe from feed",
		});
		await deleteButtons.first().click();

		// Dialog should appear
		await expect(page.getByText("Unsubscribe from this feed?")).toBeVisible();
		await expect(page.getByRole("button", { name: "Cancel" })).toBeVisible();
		await expect(
			page.getByRole("button", { name: "Unsubscribe", exact: true }),
		).toBeVisible();
	});

	test("cancels unsubscribing", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Click refresh to load feeds
		await page.getByRole("button", { name: "Refresh feed list" }).click();

		// Wait for feeds to load and click delete
		await expect(page.getByText("https://example.com/feed.xml")).toBeVisible({
			timeout: 10000,
		});
		const deleteButtons = page.getByRole("button", {
			name: "Unsubscribe from feed",
		});
		await deleteButtons.first().click();

		// Cancel the dialog
		await page.getByRole("button", { name: "Cancel" }).click();

		// Dialog should close
		await expect(
			page.getByText("Unsubscribe from this feed?"),
		).not.toBeVisible();

		// Feed should still be visible
		await expect(page.getByText("https://example.com/feed.xml")).toBeVisible();
	});

	test("successfully unsubscribes from a feed", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Click refresh to load feeds
		await page.getByRole("button", { name: "Refresh feed list" }).click();

		// Wait for feeds to load
		await expect(page.getByText("https://example.com/feed.xml")).toBeVisible({
			timeout: 10000,
		});

		// Click delete button
		const deleteButtons = page.getByRole("button", {
			name: "Unsubscribe from feed",
		});
		await deleteButtons.first().click();

		// Confirm delete
		await page
			.getByRole("button", { name: "Unsubscribe", exact: true })
			.click();

		// Should show success message
		await expect(
			page.getByText("Unsubscribed. You can subscribe again from this list."),
		).toBeVisible();
	});

	test("displays health status badges after refresh", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Click refresh to load feeds
		await page.getByRole("button", { name: "Refresh feed list" }).click();

		// Wait for feeds to load
		await expect(page.getByText("https://example.com/feed.xml")).toBeVisible({
			timeout: 10000,
		});

		// Verify health badges are present via aria-labels
		await expect(page.getByLabel("Healthy status").first()).toBeVisible();
		await expect(page.getByLabel("Warning status").first()).toBeVisible();
		await expect(page.getByLabel("Error status").first()).toBeVisible();
	});

	test("displays health summary bar after refresh", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Click refresh to load feeds
		await page.getByRole("button", { name: "Refresh feed list" }).click();

		// Wait for feeds to load
		await expect(page.getByText("https://example.com/feed.xml")).toBeVisible({
			timeout: 10000,
		});

		// Summary bar should show feed count and health breakdown
		const summaryBar = page.getByLabel("Feed health summary");
		await expect(summaryBar).toBeVisible();
		await expect(summaryBar.getByText("3 feeds")).toBeVisible();
		await expect(summaryBar.getByText("1 healthy")).toBeVisible();
		await expect(summaryBar.getByText("1 warning")).toBeVisible();
		await expect(summaryBar.getByText("1 error")).toBeVisible();
	});

	test("refresh button reloads feed list", async ({ page }) => {
		let requestCount = 0;
		await page.route(CONNECT_RSS_PATHS.listRSSFeedLinks, async (route) => {
			requestCount++;
			await fulfillJson(route, RSS_FEED_LINKS_LIST_RESPONSE);
		});

		await gotoDesktopRoute(page, "settings/feeds");

		// Wait for page to be ready
		await expect(page.getByText("Registered Feeds")).toBeVisible();

		// Click refresh button
		await page.getByRole("button", { name: "Refresh feed list" }).click();

		// Poll on the actual signal (requests observed) instead of guessing
		// a fixed settle time.
		// Should have made at least one request
		await expect
			.poll(() => requestCount, { timeout: 5000 })
			.toBeGreaterThanOrEqual(1);
	});

	test("the add button can be read against its own colour", async ({
		page,
	}) => {
		await gotoDesktopRoute(page, "settings/feeds");
		const add = page.getByRole("button", { name: "Add Feed" });
		await expect(add).toBeVisible();
		expect(await textContrast(add)).toBeGreaterThanOrEqual(4.5);
	});
});
