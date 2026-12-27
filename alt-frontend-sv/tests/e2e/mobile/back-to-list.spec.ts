import type { Page } from "@playwright/test";
import {
	CONNECT_RPC_PATHS,
	CONNECT_TAG_TRAIL_PATHS,
} from "../fixtures/mockData";
import { expect, test } from "../fixtures/pomFixtures";
import { gotoMobileRoute } from "../helpers/navigation";
import { fulfillJson } from "../utils/mockHelpers";

/**
 * A long list, left for another screen and returned to with the browser's back.
 *
 * SvelteKit puts the scroll position back while the page is still one screen
 * tall, so every list here used to come back at the top with page one only.
 */
const PAGE = 20;
const TOTAL = 60;

const uuid = (n: number) =>
	`01938e82-7c00-7a7b-9b10-${String(n).padStart(12, "0")}`;

const feedItem = (n: number) => ({
	id: `row-${n}`,
	articleId: uuid(n),
	title: `Dispatch ${n}`,
	description: `Body of dispatch ${n}.`,
	link: `https://example.com/dispatch-${n}`,
	published: "2 hours ago",
	createdAt: new Date(Date.UTC(2026, 10, 20, 0, -n)).toISOString(),
});

const takeaway = (n: number) => ({
	annotation: {
		annotationId: `01938e82-7c00-7a7b-9b20-${String(n).padStart(12, "0")}`,
		articleId: uuid(n),
		stance: "ANNOTATION_STANCE_INSIGHT",
		excerpt: "",
		note: `Note ${n}`,
		createdAt: new Date(Date.UTC(2026, 10, 20, 0, -n)).toISOString(),
	},
	articleTitle: `Dispatch ${n}`,
	articleUrl: `https://example.com/dispatch-${n}`,
	themeIds: [],
	resolutionNote: "",
});

const tagArticle = (n: number) => ({
	id: uuid(n),
	title: `Dispatch ${n}`,
	link: `https://example.com/dispatch-${n}`,
	publishedAt: new Date(Date.UTC(2026, 10, 20, 0, -n)).toISOString(),
	feedTitle: "Example Feed",
});

type Body = { cursor?: string | number; pageToken?: string };

/** Serves `TOTAL` rows a page at a time. */
async function servePages(
	page: Page,
	path: string,
	answer: (rows: number[], next: number | null) => unknown,
) {
	await page.route(path, (route) => {
		const body = (route.request().postDataJSON() ?? {}) as Body;
		const from = Number(body.cursor ?? body.pageToken ?? 0) || 0;
		const rows = Array.from(
			{ length: Math.min(PAGE, TOTAL - from) },
			(_, i) => from + i + 1,
		);
		const next = from + PAGE < TOTAL ? from + PAGE : null;
		return fulfillJson(route, answer(rows, next));
	});
}

const feedPages = (rows: number[], next: number | null) => ({
	data: rows.map(feedItem),
	nextCursor: next === null ? "" : String(next),
	hasMore: next !== null,
});

const rowTitle = (page: Page, n: number) =>
	page.getByText(`Dispatch ${n}`, { exact: true });

/** Reads down to the third page and stops near the row before the last. */
async function readDown(page: Page): Promise<number> {
	await expect(rowTitle(page, 1).first()).toBeVisible();
	const last = rowTitle(page, TOTAL).first();
	await expect(async () => {
		const more = page.getByRole("button", { name: /load more/i });
		if (await more.isVisible()) await more.click();
		await page.evaluate(() =>
			window.scrollTo(0, document.documentElement.scrollHeight),
		);
		await expect(last).toBeAttached({ timeout: 300 });
	}).toPass();
	await rowTitle(page, 45).first().scrollIntoViewIfNeeded();
	const y = await page.evaluate(() => Math.round(window.scrollY));
	expect(y).toBeGreaterThan(1000);
	return y;
}

async function leaveAndComeBack(page: Page) {
	await page.getByRole("link", { name: "Today", exact: true }).last().click();
	await expect(page).toHaveURL(/\/today$/);
	await expect(
		page.getByRole("heading", { name: "Today", level: 1 }),
	).toBeVisible();
	await page.goBack();
}

async function expectSamePlace(page: Page, y: number) {
	await expect(rowTitle(page, 45).first()).toBeInViewport();
	await expect(rowTitle(page, TOTAL).first()).toBeAttached();
	const now = await page.evaluate(() => Math.round(window.scrollY));
	expect(Math.abs(now - y)).toBeLessThanOrEqual(5);
}

test.describe("going back to a long list", () => {
	for (const screen of [
		{ route: "feeds", path: CONNECT_RPC_PATHS.getUnreadFeeds },
		{ route: "feeds/visual-preview", path: CONNECT_RPC_PATHS.getAllFeeds },
		{
			route: "feeds/favorites",
			path: "**/api/v2/alt.feeds.v2.FeedService/GetFavoriteFeeds",
		},
		{ route: "feeds/viewed", path: CONNECT_RPC_PATHS.getReadFeeds },
	]) {
		test(`/${screen.route} is where the reader left it`, async ({ page }) => {
			await servePages(page, screen.path, feedPages);
			await gotoMobileRoute(page, screen.route);
			const y = await readDown(page);
			await leaveAndComeBack(page);
			await expectSamePlace(page, y);
		});
	}

	test("/knowledge/takeaways is where the reader left it", async ({ page }) => {
		await servePages(page, CONNECT_RPC_PATHS.listTakeaways, (rows, next) => ({
			items: rows.map(takeaway),
			nextPageToken: next === null ? "" : String(next),
		}));
		await gotoMobileRoute(page, "knowledge/takeaways");
		const y = await readDown(page);
		await leaveAndComeBack(page);
		await expectSamePlace(page, y);
	});

	test("/articles/by-tag is where the reader left it", async ({ page }) => {
		await servePages(
			page,
			CONNECT_TAG_TRAIL_PATHS.fetchArticlesByTag,
			(rows, next) => ({
				articles: rows.map(tagArticle),
				nextCursor: next === null ? "" : String(next),
				hasMore: next !== null,
			}),
		);
		await gotoMobileRoute(page, "articles/by-tag?tag=example");
		const y = await readDown(page);
		await leaveAndComeBack(page);
		await expectSamePlace(page, y);
	});

	test("/feeds/search keeps the words and the results", async ({ page }) => {
		await servePages(page, CONNECT_RPC_PATHS.searchFeeds, (rows, next) => ({
			data: rows.map(feedItem),
			nextCursor: next,
			hasMore: next !== null,
		}));
		await gotoMobileRoute(page, "feeds/search");
		await page.getByTestId("search-input").fill("dispatch");
		await page.getByRole("button", { name: /^search$/i }).click();
		const y = await readDown(page);
		await leaveAndComeBack(page);
		await expectSamePlace(page, y);
		await expect(page.getByTestId("search-input")).toHaveValue("dispatch");
	});

	test("the desk's gallery is still filtered the way the reader left it", async ({
		page,
	}) => {
		await page.setViewportSize({ width: 1280, height: 800 });
		await servePages(page, CONNECT_RPC_PATHS.getAllFeeds, feedPages);
		await servePages(page, CONNECT_RPC_PATHS.getUnreadFeeds, feedPages);
		await gotoMobileRoute(page, "feeds/visual-preview");
		await page.getByLabel("Unread Only").check();
		const y = await readDown(page);
		await leaveAndComeBack(page);
		await expectSamePlace(page, y);
		await expect(page.getByLabel("Unread Only")).toBeChecked();
	});

	test("starts from page one when the list was left over 30 minutes ago", async ({
		page,
	}) => {
		await servePages(page, CONNECT_RPC_PATHS.getAllFeeds, feedPages);
		await gotoMobileRoute(page, "feeds/visual-preview");
		await readDown(page);
		await page.getByRole("link", { name: "Today", exact: true }).last().click();
		await expect(page).toHaveURL(/\/today$/);
		await page.clock.setFixedTime(new Date(Date.now() + 31 * 60_000));
		await page.goBack();

		await expect(rowTitle(page, 1).first()).toBeInViewport();
		await expect(rowTitle(page, TOTAL)).toHaveCount(0);
	});

	test("an article read after coming back stays gone when its overlay closes", async ({
		page,
	}) => {
		await servePages(page, CONNECT_RPC_PATHS.getUnreadFeeds, feedPages);
		await page.route(CONNECT_RPC_PATHS.markAsRead, (route) =>
			fulfillJson(route, { message: "ok" }),
		);
		await gotoMobileRoute(page, "feeds");
		await readDown(page);
		await leaveAndComeBack(page);

		await page
			.getByRole("button", { name: "Mark as Read: Dispatch 45", exact: true })
			.click();
		await expect(rowTitle(page, 45)).toHaveCount(0);
		// Presses are dropped for a moment after a row leaves.
		const overlay = page.getByTestId("reader-overlay");
		await expect(async () => {
			if (!(await overlay.isVisible())) {
				await page
					.getByRole("button", {
						name: "Show details: Dispatch 46",
						exact: true,
					})
					.click({ timeout: 1000 });
			}
			await expect(overlay).toBeVisible({ timeout: 1000 });
		}).toPass();
		const y = await page.evaluate(() => Math.round(window.scrollY));
		await page.goBack();
		await expect(overlay).toHaveCount(0);
		await expect(rowTitle(page, 45)).toHaveCount(0);
		await expect
			.poll(() => page.evaluate(() => Math.round(window.scrollY)))
			.toBe(y);
	});
});
