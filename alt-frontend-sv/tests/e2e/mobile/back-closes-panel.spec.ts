import type { Locator, Page } from "@playwright/test";
import {
	CONNECT_RPC_PATHS,
	CONNECT_RSS_PATHS,
	JOB_DASHBOARD_PATHS,
	JOB_PROGRESS_RESPONSE,
	RSS_FEED_DELETE_RESPONSE,
	RSS_FEED_LINKS_LIST_RESPONSE,
} from "../fixtures/mockData";
import { expect, test } from "../fixtures/pomFixtures";
import { gotoMobileRoute } from "../helpers/navigation";
import { frontCard } from "../pages/mobile/MobileSwipePage";
import { fulfillJson } from "../utils/mockHelpers";

const ACOLYTE = "**/api/v2/alt.acolyte.v1.AcolyteService";
const REPORT_ID = "rpt-back-001";
const TYPED_URL = "https://example.com/half-typed.xml";

interface Panel {
	name: string;
	route: string;
	prepare?: (page: Page) => Promise<unknown>;
	open: (page: Page) => Promise<void>;
	panel: (page: Page) => Locator;
	/** Closes it with its own control. */
	close: (page: Page) => Promise<void>;
}

const dialogClose = (page: Page) =>
	page
		.getByRole("dialog")
		.getByRole("button", { name: /^close/i })
		.last();

async function prepareFeedSettings(page: Page) {
	await page.route(CONNECT_RSS_PATHS.listRSSFeedLinks, (route) =>
		fulfillJson(route, RSS_FEED_LINKS_LIST_RESPONSE),
	);
	await page.route(CONNECT_RSS_PATHS.deleteRSSFeedLink, (route) =>
		fulfillJson(route, RSS_FEED_DELETE_RESPONSE),
	);
	await page.route("**/api/v1/rss-feed-link/import/opml", (route) =>
		fulfillJson(route, { total: 3, imported: 2, skipped: 1, failed: 0 }),
	);
}

async function showFeedLinks(page: Page) {
	const remove = page
		.getByRole("button", { name: "Unsubscribe from feed" })
		.first();
	if (await remove.isVisible()) return remove;
	await page.getByRole("button", { name: "Refresh", exact: true }).click();
	return remove;
}

const PANELS: Panel[] = [
	{
		name: "the Swipe filter",
		route: "feeds/swipe/visual-preview",
		open: (page) => page.getByTestId("swipe-filter-trigger").click(),
		panel: (page) => page.getByRole("dialog", { name: "Filter" }),
		close: (page) => page.getByRole("button", { name: "Close" }).click(),
	},
	{
		name: "the Feeds source filter",
		route: "feeds",
		open: (page) => page.getByTestId("exclude-chip-inactive").click(),
		panel: (page) => page.getByRole("dialog", { name: "Exclude a Source" }),
		close: (page) => page.keyboard.press("Escape"),
	},
	{
		name: "the job details",
		route: "recap/job-status",
		prepare: (page) =>
			page.route(JOB_DASHBOARD_PATHS.jobProgress, (route) =>
				fulfillJson(route, JOB_PROGRESS_RESPONSE),
			),
		open: (page) => page.getByTestId("mobile-job-card").first().click(),
		panel: (page) => page.getByTestId("mobile-job-detail-sheet"),
		close: (page) => dialogClose(page).click(),
	},
	{
		name: "the report history",
		route: `acolyte/reports/${REPORT_ID}`,
		prepare: async (page) => {
			await page.route(`${ACOLYTE}/GetReport`, (route) =>
				fulfillJson(route, {
					report: {
						reportId: REPORT_ID,
						title: "Example outlook",
						reportType: "weekly_briefing",
						currentVersion: 1,
						createdAt: "2026-05-05T06:05:39Z",
						scope: { topic: "Example" },
					},
					sections: [],
				}),
			);
			await page.route(`${ACOLYTE}/ListReportVersions`, (route) =>
				fulfillJson(route, { versions: [], nextCursor: "", hasMore: false }),
			);
		},
		open: (page) => page.getByRole("button", { name: "Show History" }).click(),
		panel: (page) => page.getByTestId("history-sheet"),
		close: (page) => dialogClose(page).click(),
	},
	{
		name: "the add-feed form",
		route: "settings/feeds",
		prepare: prepareFeedSettings,
		open: (page) =>
			page.getByRole("button", { name: "Add a new feed" }).click(),
		panel: (page) => page.getByPlaceholder("https://example.com/feed.xml"),
		close: (page) => page.getByRole("button", { name: "Cancel" }).click(),
	},
	{
		name: "the delete confirmation",
		route: "settings/feeds",
		prepare: prepareFeedSettings,
		open: async (page) => (await showFeedLinks(page)).click(),
		panel: (page) =>
			page.getByRole("heading", { name: "Unsubscribe from this feed?" }),
		close: (page) => page.getByRole("button", { name: "Cancel" }).click(),
	},
	{
		name: "the OPML import result",
		route: "settings/feeds",
		prepare: prepareFeedSettings,
		open: (page) =>
			page.getByLabel("Select OPML file").setInputFiles({
				name: "feeds.opml",
				mimeType: "text/xml",
				buffer: Buffer.from("<opml/>"),
			}),
		panel: (page) => page.getByRole("dialog", { name: "OPML Import Results" }),
		close: (page) => dialogClose(page).click(),
	},
];

/** Arrives from Today, so that a back too many is seen on the screen. */
async function arrive(page: Page, { route, prepare }: Panel) {
	await prepare?.(page);
	await gotoMobileRoute(page, "today");
	await expect(
		page.getByRole("heading", { name: "Today", level: 1 }),
	).toBeVisible();
	await gotoMobileRoute(page, route);
	await expect(page.locator("body.hydrated")).toBeAttached();
}

const panelNamed = (name: string) => {
	const found = PANELS.find((p) => p.name === name);
	if (!found) throw new Error(`No panel named ${name}`);
	return found;
};

const historyLength = (page: Page) => page.evaluate(() => history.length);

test.describe("back with a panel open", () => {
	for (const target of PANELS) {
		test(`closes ${target.name}, and the next back leaves the page`, async ({
			page,
		}) => {
			await arrive(page, target);
			const url = page.url();
			await target.open(page);
			await expect(target.panel(page)).toBeVisible();

			await page.goBack();
			await expect(target.panel(page)).toBeHidden();
			expect(page.url()).toBe(url);

			await page.goBack();
			await expect(page).toHaveURL(/\/today$/);
		});

		test(`leaves nothing behind after ${target.name} opens and closes 5 times`, async ({
			page,
		}) => {
			await arrive(page, target);
			const url = page.url();
			const before = await historyLength(page);
			for (let i = 0; i < 5; i++) {
				await target.open(page);
				await expect(target.panel(page)).toBeVisible();
				await target.close(page);
				await expect(target.panel(page)).toBeHidden();
			}
			expect(await historyLength(page)).toBeLessThanOrEqual(before + 1);
			expect(page.url()).toBe(url);

			await page.goBack();
			await expect(page).toHaveURL(/\/today$/);
		});
	}

	test("works the same when a script goes back", async ({ page }) => {
		const filter = panelNamed("the Swipe filter");
		await arrive(page, filter);
		for (let i = 0; i < 5; i++) {
			await filter.open(page);
			await expect(filter.panel(page)).toBeVisible();
			await page.evaluate(() => history.back());
			await expect(filter.panel(page)).toBeHidden();
		}
		await page.evaluate(() => history.back());
		await expect(page).toHaveURL(/\/today$/);
	});

	test("keeps what was typed", async ({ page }) => {
		const form = panelNamed("the add-feed form");
		await arrive(page, form);
		await form.open(page);
		await form.panel(page).fill(TYPED_URL);
		await page.goBack();
		await expect(form.panel(page)).toBeHidden();
		await form.open(page);
		await expect(form.panel(page)).toHaveValue(TYPED_URL);
	});

	test("keeps the place on the page", async ({ page }) => {
		await page.setViewportSize({ width: 390, height: 420 });
		const details = panelNamed("the job details");
		await arrive(page, details);
		const scrollY = () => page.evaluate(() => Math.round(window.scrollY));
		await page
			.getByTestId("mobile-job-card")
			.first()
			.evaluate((card) => card.scrollIntoView({ block: "center" }));
		const y = await scrollY();
		expect(y).toBeGreaterThan(0);
		await details.open(page);
		await expect(details.panel(page)).toBeVisible();
		await page.goBack();
		await expect(details.panel(page)).toBeHidden();
		expect(await scrollY()).toBe(y);
	});

	test("closes two panels one at a time, last opened first", async ({
		page,
	}) => {
		const form = panelNamed("the add-feed form");
		const confirm = panelNamed("the delete confirmation");
		await arrive(page, form);
		await form.open(page);
		await form.panel(page).fill(TYPED_URL);
		await confirm.open(page);
		await expect(confirm.panel(page)).toBeVisible();

		await page.goBack();
		await expect(confirm.panel(page)).toBeHidden();
		await expect(form.panel(page)).toHaveValue(TYPED_URL);
		await page.goBack();
		await expect(form.panel(page)).toBeHidden();
		await page.goBack();
		await expect(page).toHaveURL(/\/today$/);
	});

	test("keeps the delete confirmation when the phone is turned", async ({
		page,
	}) => {
		const confirm = panelNamed("the delete confirmation");
		await arrive(page, confirm);
		await confirm.open(page);
		await expect(confirm.panel(page)).toBeVisible();
		const turned = page.getByRole("dialog", {
			name: "Unsubscribe from this feed?",
		});
		for (let i = 0; i < 2; i++) {
			await page.setViewportSize({ width: 1180, height: 820 });
			await expect(turned).toBeVisible();
			await page.setViewportSize({ width: 393, height: 727 });
			await expect(turned).toBeHidden();
			await expect(confirm.panel(page)).toBeVisible();
		}
		await page.setViewportSize({ width: 1180, height: 820 });
		await expect(turned).toBeVisible();

		await page.goBack();
		await expect(turned).toBeHidden();
		await expect(page).toHaveURL(/\/settings\/feeds$/);
		await page.goBack();
		await expect(page).toHaveURL(/\/today$/);
	});

	test("needs one back after the lower of two panels closed first", async ({
		page,
	}) => {
		const form = panelNamed("the add-feed form");
		const confirm = panelNamed("the delete confirmation");
		await arrive(page, form);
		let finish = () => {};
		const registering = new Promise<void>((resolve) => {
			finish = resolve;
		});
		await page.route(CONNECT_RSS_PATHS.registerRSSFeed, async (route) => {
			await registering;
			await fulfillJson(route, { message: "ok" });
		});
		await form.open(page);
		await form.panel(page).fill(TYPED_URL);
		await page.getByRole("button", { name: "Add feed" }).click();
		await confirm.open(page);
		await expect(confirm.panel(page)).toBeVisible();
		finish();
		await expect(form.panel(page)).toBeHidden();
		await expect(confirm.panel(page)).toBeVisible();

		await page.goBack();
		await expect(confirm.panel(page)).toBeHidden();
		await page.goBack();
		await expect(page).toHaveURL(/\/today$/);
	});

	test("closes the article first when one is open over a panel", async ({
		page,
	}) => {
		const filter = panelNamed("the Swipe filter");
		await arrive(page, filter);
		await expect(frontCard(page)).toBeVisible();
		await filter.open(page);
		await expect(filter.panel(page)).toBeVisible();
		// The sheet covers the card, so no finger can do this.
		await frontCard(page)
			.getByTestId("unified-scroll-area")
			.evaluate((card: HTMLElement) => card.click());
		const article = page.getByTestId("reader-overlay");
		await expect(article).toBeVisible();
		await expect(filter.panel(page)).toBeAttached();

		await page.goBack();
		await expect(article).toHaveCount(0);
		await expect(filter.panel(page)).toBeVisible();
		await page.goBack();
		await expect(filter.panel(page)).toBeHidden();
		await page.goBack();
		await expect(page).toHaveURL(/\/today$/);
	});

	test("needs one back after leaving through a link with a panel open", async ({
		page,
	}) => {
		const form = panelNamed("the add-feed form");
		await arrive(page, form);
		await form.open(page);
		await expect(form.panel(page)).toBeVisible();
		await page.getByRole("button", { name: "Back to feeds list" }).click();
		await expect(page).toHaveURL(/\/feeds$/);
		await expect(page.getByTestId("exclude-chip-inactive")).toBeVisible();

		await page.goBack();
		await expect(page).toHaveURL(/\/settings\/feeds$/);
		await expect(
			page.getByRole("button", { name: "Add a new feed" }),
		).toBeVisible();
		await page.goBack();
		await expect(page).toHaveURL(/\/today$/);
	});

	test("needs one back after a reload with a panel open", async ({ page }) => {
		const filter = panelNamed("the Swipe filter");
		await arrive(page, filter);
		const url = page.url();
		await filter.open(page);
		await expect(filter.panel(page)).toBeVisible();
		await page.reload();
		await expect(frontCard(page)).toBeVisible();
		await expect(filter.panel(page)).toBeHidden();
		// The entry the panel left behind goes once the page runs; a back before that would only undo it.
		await expect
			.poll(() => page.evaluate(() => JSON.stringify(history.state)))
			.not.toContain("panels");
		expect(page.url()).toBe(url);

		await page.goBack();
		await expect(page).toHaveURL(/\/today$/);
	});

	test("does not reopen the panel, or trap the reader, on forward", async ({
		page,
	}) => {
		const filter = panelNamed("the Swipe filter");
		await arrive(page, filter);
		await filter.open(page);
		await expect(filter.panel(page)).toBeVisible();
		await page.goBack();
		await expect(filter.panel(page)).toBeHidden();
		await page.evaluate(() => history.forward());
		await expect
			.poll(() => page.evaluate(() => JSON.stringify(history.state)))
			.not.toContain("panels");
		await expect(filter.panel(page)).toBeHidden();
		await page.goBack();
		await expect(page).toHaveURL(/\/today$/);
	});

	test("a list is still where the reader left it after its filter was opened", async ({
		page,
	}) => {
		const filter = panelNamed("the Feeds source filter");
		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, {
				data: Array.from({ length: 40 }, (_, i) => ({
					id: `row-${i}`,
					articleId: `01938e82-7c00-7a7b-9b30-${String(i).padStart(12, "0")}`,
					title: `Dispatch ${i}`,
					description: `Body of dispatch ${i}.`,
					link: `https://example.com/dispatch-${i}`,
					published: "2 hours ago",
					createdAt: new Date(Date.UTC(2026, 10, 20, 0, -i)).toISOString(),
				})),
				nextCursor: "",
				hasMore: false,
			}),
		);
		await arrive(page, filter);
		await filter.open(page);
		await expect(filter.panel(page)).toBeVisible();
		await page.goBack();
		await expect(filter.panel(page)).toBeHidden();

		const row = page.getByText("Dispatch 30", { exact: true }).first();
		await row.scrollIntoViewIfNeeded();
		const y = await page.evaluate(() => Math.round(window.scrollY));
		await page.getByRole("link", { name: "Today", exact: true }).last().click();
		await expect(page).toHaveURL(/\/today$/);
		await page.goBack();
		await expect(page).toHaveURL(/\/feeds$/);
		await expect(row).toBeInViewport();
		await expect
			.poll(async () =>
				Math.abs((await page.evaluate(() => window.scrollY)) - y),
			)
			.toBeLessThanOrEqual(5);
		await page.goBack();
		await expect(page).toHaveURL(/\/today$/);
	});
});
