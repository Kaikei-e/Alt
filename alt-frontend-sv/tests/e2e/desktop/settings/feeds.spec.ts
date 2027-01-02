import {
	CONNECT_RSS_PATHS,
	RSS_FEED_DELETE_RESPONSE,
	RSS_FEED_LINKS_EMPTY_RESPONSE,
	RSS_FEED_LINKS_LIST_RESPONSE,
	RSS_FEED_REGISTER_RESPONSE,
	RSS_SUBSCRIPTIONS_RESPONSE,
} from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import { textContrast } from "../../helpers/a11y";
import { gotoDesktopRoute } from "../../helpers/navigation";
import { fulfillJson } from "../../utils/mockHelpers";

test.describe("desktop settings feeds - manage feed links", () => {
	test.beforeEach(async ({ page }) => {
		// Mock the RSS service endpoints
		await page.route("**/alt.feeds.v2.FeedService/ListSubscriptions", (route) =>
			fulfillJson(route, RSS_SUBSCRIPTIONS_RESPONSE),
		);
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

	test("is named as the menu names it", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		await expect(
			page.getByRole("heading", { level: 1, name: "Feeds" }),
		).toBeVisible();
		await expect(page).toHaveTitle("Feeds - Alt");
	});

	test("displays registered feed links after refresh", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Click refresh to trigger client-side fetch (SSR can't be mocked by page.route)
		await page.getByRole("button", { name: "Refresh feed list" }).click();

		// Wait for feeds to load by checking for the first feed URL
		await expect(page.getByTitle("https://example.com/feed.xml")).toBeVisible({
			timeout: 10000,
		});

		// Verify all feed URLs are displayed
		await expect(page.getByTitle("https://blog.example.org/rss")).toBeVisible();
		await expect(
			page.getByTitle("https://news.site.com/atom.xml"),
		).toBeVisible();
	});

	test("displays empty state when no feeds registered", async ({ page }) => {
		// Override with empty response
		await page.route(CONNECT_RSS_PATHS.listRSSFeedLinks, (route) =>
			fulfillJson(route, RSS_FEED_LINKS_EMPTY_RESPONSE),
		);
		await page.route(
			"**/alt.feeds.v2.FeedService/GetFeedInflowStats",
			(route) => fulfillJson(route, { stats: [], windowDays: 30 }),
		);

		await gotoDesktopRoute(page, "settings/feeds");

		// Click refresh to trigger client-side fetch
		await page.getByRole("button", { name: "Refresh feed list" }).click();

		await expect(page.getByText("No feeds yet.")).toBeVisible();
	});

	test("shows add feed form with input and button", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		await expect(
			page.getByRole("textbox", { name: "Add a feed" }),
		).toBeVisible();
		await expect(page.getByRole("button", { name: "Add feed" })).toBeVisible();
	});

	test("validates empty URL on form submission", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Click Add Feed without entering URL
		await page.getByRole("button", { name: "Add feed" }).click();

		// Should show validation error
		await expect(
			page.getByText("Enter the address of the feed."),
		).toBeVisible();
	});

	test("validates invalid URL format", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Enter invalid URL
		await page
			.getByRole("textbox", { name: "Add a feed" })
			.fill("not-a-valid-url");
		await page.getByRole("button", { name: "Add feed" }).click();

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
			.getByRole("textbox", { name: "Add a feed" })
			.fill("https://example.com/some/random/page");
		await page.getByRole("button", { name: "Add feed" }).click();

		const field = page.getByRole("textbox", { name: "Add a feed" });
		await expect(field).toHaveAccessibleDescription(
			/No RSS or Atom feed was found at this URL\./,
		);
		await expect(page.getByText(/invalid_argument/)).toHaveCount(0);
	});

	test("successfully registers a new feed", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Enter valid feed URL
		await page
			.getByRole("textbox", { name: "Add a feed" })
			.fill("https://newsite.com/feed.xml");
		await page.getByRole("button", { name: "Add feed" }).click();

		// Should show success message
		await expect(page.getByText("Feed added.")).toBeVisible();

		// Input should be cleared
		await expect(page.getByRole("textbox", { name: "Add a feed" })).toHaveValue(
			"",
		);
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
			.getByRole("textbox", { name: "Add a feed" })
			.fill("https://duplicate.com/feed.xml");
		await page.getByRole("button", { name: "Add feed" }).click();

		// Should show error message
		await expect(page.getByText(/Could not add the feed\./)).toBeVisible();
	});

	test("opens the unsubscribe confirmation dialog", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Click refresh to load feeds
		await page.getByRole("button", { name: "Refresh feed list" }).click();

		// Wait for feeds to load
		await expect(page.getByTitle("https://example.com/feed.xml")).toBeVisible({
			timeout: 10000,
		});

		// Click delete button on first feed
		const deleteButtons = page.getByRole("button", {
			name: "Unsubscribe from feed",
		});
		await deleteButtons.first().click();

		// It asks in the row, with the way out focused
		await expect(page.getByText("Unsubscribe from this feed?")).toBeVisible();
		await expect(page.getByRole("button", { name: "Keep it" })).toBeFocused();
		await expect(page.getByRole("button", { name: "Keep it" })).toBeVisible();
		await expect(
			page.getByRole("button", { name: "Unsubscribe", exact: true }),
		).toBeVisible();
	});

	test("cancels unsubscribing", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Click refresh to load feeds
		await page.getByRole("button", { name: "Refresh feed list" }).click();

		// Wait for feeds to load and click delete
		await expect(page.getByTitle("https://example.com/feed.xml")).toBeVisible({
			timeout: 10000,
		});
		const deleteButtons = page.getByRole("button", {
			name: "Unsubscribe from feed",
		});
		await deleteButtons.first().click();

		// Cancel the dialog
		await page.getByRole("button", { name: "Keep it" }).click();

		// Dialog should close
		await expect(
			page.getByText("Unsubscribe from this feed?"),
		).not.toBeVisible();

		// Feed should still be visible
		await expect(page.getByTitle("https://example.com/feed.xml")).toBeVisible();
	});

	test("successfully unsubscribes from a feed", async ({ page }) => {
		await gotoDesktopRoute(page, "settings/feeds");

		// Click refresh to load feeds
		await page.getByRole("button", { name: "Refresh feed list" }).click();

		// Wait for feeds to load
		await expect(page.getByTitle("https://example.com/feed.xml")).toBeVisible({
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

	test("says each feed's state in words, the ones that need a look first", async ({
		page,
	}) => {
		await gotoDesktopRoute(page, "settings/feeds");
		await page.getByRole("button", { name: "Refresh feed list" }).click();

		const rows = page.getByTestId("inflow-row");
		await expect(rows.filter({ hasText: "example.com" })).toContainText("OK");
		await expect(rows.nth(0)).toContainText("Failing");
		await expect(rows.nth(1)).toContainText("Failed");
		await expect(rows.nth(1)).toContainText("5 failures in a row");
		await expect(page.getByText("3 feeds · 2 need a look")).toBeVisible();
	});

	test("refresh button reloads feed list", async ({ page }) => {
		let requestCount = 0;
		await page.route(CONNECT_RSS_PATHS.listRSSFeedLinks, async (route) => {
			requestCount++;
			await fulfillJson(route, RSS_FEED_LINKS_LIST_RESPONSE);
		});

		await gotoDesktopRoute(page, "settings/feeds");

		// Wait for page to be ready
		await expect(
			page.getByRole("heading", { level: 1, name: "Feeds" }),
		).toBeVisible();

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
		const add = page.getByRole("button", { name: "Add feed" });
		await expect(add).toBeVisible();
		expect(await textContrast(add)).toBeGreaterThanOrEqual(4.5);
	});

	test("keeps names readable beside the sidebar at 1024px", async ({
		page,
	}) => {
		await page.setViewportSize({ width: 1024, height: 768 });
		await gotoDesktopRoute(page, "settings/feeds");
		await page.getByRole("button", { name: "Refresh feed list" }).click();
		const name = page.getByTitle("https://blog.example.org/rss");

		await expect(name).toBeVisible();
		expect((await name.boundingBox())?.width).toBeGreaterThanOrEqual(160);
		const width = await page.evaluate(
			() => document.documentElement.scrollWidth,
		);
		expect(width).toBeLessThanOrEqual(1024);
	});

	test("puts the file actions beside adding a feed, or under it", async ({
		page,
	}) => {
		await gotoDesktopRoute(page, "settings/feeds");
		await expect(page.getByTestId("inflow-list")).toBeVisible();
		// Measured in one go, and again until the new width has been drawn.
		const places = () =>
			page.evaluate(() => {
				const button = (name: string) =>
					[...document.querySelectorAll("button")]
						.find((b) => b.textContent?.includes(name))
						?.getBoundingClientRect();
				const list = document
					.querySelector('[data-testid="inflow-list"]')
					?.getBoundingClientRect();
				const [add, file] = [button("Add feed"), button("Import OPML")];
				if (!add || !file || !list) return "not drawn";
				if (file.top >= list.top) return "under the list";
				return file.left > add.left && file.top < add.bottom
					? "beside"
					: "under";
			});
		await expect.poll(places).toBe("beside");

		await page.setViewportSize({ width: 390, height: 844 });
		await expect.poll(places).toBe("under");
	});

	test("keeps the row and the screen where they are when a stopped feed is left", async ({
		page,
	}) => {
		const links = Array.from({ length: 60 }, (_, i) => ({
			id: `feed-${i}`,
			url: `https://site-${String(i).padStart(2, "0")}.example/feed.xml`,
			healthStatus: i === 0 ? "inactive" : "unknown",
			consecutiveFailures: 0,
			lastFailureReason: "",
			isActive: i !== 0,
		}));
		let left = false;
		await page.route(CONNECT_RSS_PATHS.listRSSFeedLinks, (route) =>
			fulfillJson(route, { links }),
		);
		await page.route("**/alt.feeds.v2.FeedService/ListSubscriptions", (route) =>
			fulfillJson(route, {
				sources: links.map(({ id, url }, i) => ({
					id,
					url,
					isSubscribed: i !== 0 || !left,
				})),
			}),
		);
		// Figures for the feeds that are followed, as the server gives them.
		await page.route(
			"**/alt.feeds.v2.FeedService/GetFeedInflowStats",
			(route) =>
				fulfillJson(route, {
					windowDays: 30,
					stats: links
						.slice(left ? 1 : 0)
						.map(({ id, url }) => ({ feedLinkId: id, url, inflowCount: "1" })),
				}),
		);
		await page.route(CONNECT_RSS_PATHS.deleteRSSFeedLink, (route) => {
			left = true;
			return fulfillJson(route, RSS_FEED_DELETE_RESPONSE);
		});
		await page.setViewportSize({ width: 1024, height: 768 });
		await gotoDesktopRoute(page, "settings/feeds");
		await page.getByRole("button", { name: "Refresh feed list" }).click();
		const rows = page.getByTestId("inflow-row");
		await expect(rows).toHaveCount(60);
		const stopped = rows.filter({ hasText: "site-00" });
		// "Not checked" is the widest state, and stays clear of the name.
		const state = await rows.nth(1).getByText("Not checked").boundingBox();
		const name = await page
			.getByTitle("https://site-01.example/feed.xml")
			.boundingBox();
		expect((state?.x ?? 0) + (state?.width ?? 0)).toBeLessThanOrEqual(
			name?.x ?? 0,
		);

		await stopped
			.getByRole("button", { name: "Unsubscribe from feed" })
			.click();
		const confirm = page.getByRole("button", {
			name: "Unsubscribe",
			exact: true,
		});
		await confirm.scrollIntoViewIfNeeded();
		const y = await page.evaluate(() => scrollY);
		await confirm.click();

		await expect(
			stopped.getByRole("button", { name: "Subscribe to feed" }),
		).toBeFocused();
		await expect(rows.first()).toContainText("site-00");
		expect(await page.evaluate(() => scrollY)).toBe(y);
	});
});
