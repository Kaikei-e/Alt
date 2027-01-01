import type { Page } from "@playwright/test";
import {
	CONNECT_ARTICLE_CONTENT_RESPONSE,
	CONNECT_MARK_AS_READ_RESPONSE,
	CONNECT_READ_FEEDS_EMPTY_RESPONSE,
	CONNECT_RPC_PATHS,
} from "../fixtures/mockData";
import { expect, test } from "../fixtures/pomFixtures";
import { gotoMobileRoute } from "../helpers/navigation";
import { frontCard } from "../pages/mobile/MobileSwipePage";
import { fulfillConnectStream, fulfillJson } from "../utils/mockHelpers";

function deckUuid(index: number): string {
	return `01938e82-7c00-7a7b-9b10-${String(100 + index).padStart(12, "0")}`;
}

function buildDeck(count: number) {
	return {
		data: Array.from({ length: count }, (_, i) => ({
			id: `deck-feed-${i + 1}`,
			feedId: `feed-src-${i + 1}`,
			articleId: deckUuid(i + 1),
			title: `Deck Article ${i + 1}`,
			description: `Summary for deck article ${i + 1}.`,
			link: `https://example.com/deck-${i + 1}`,
			published: "1 hour ago",
			createdAt: new Date(Date.now() - i * 60_000).toISOString(),
			author: `Source ${i + 1}`,
		})),
		nextCursor: "",
		hasMore: false,
	};
}

async function swipeCard(
	page: import("@playwright/test").Page,
	direction: "left" | "right",
) {
	const card = frontCard(page);
	// Undo springs a card back from where it was let go; hover waits until it is at rest.
	await card.hover();
	const box = await card.boundingBox();
	if (!box) throw new Error("Card bounding box missing");
	const cx = box.x + box.width / 2;
	const cy = box.y + box.height / 2;
	const targetX = direction === "right" ? box.x + box.width + 200 : box.x - 200;

	await page.mouse.move(cx, cy);
	await page.mouse.down();
	await page.mouse.move(targetX, cy, { steps: 10 });
	await page.mouse.up();
}

test.describe("Read today mobile flow", () => {
	test.describe.configure({ mode: "serial" });

	test("/ lands on /today and bottom nav shows five tabs with Today active", async ({
		page,
	}) => {
		await page.route(CONNECT_RPC_PATHS.getReadTodayQueue, (route) =>
			fulfillJson(route, { items: [], cap: 7, readCountSince: 0 }),
		);

		await page.goto("./");

		await expect.poll(() => new URL(page.url()).pathname).toBe("/today");
		await expect(
			page.getByRole("heading", { level: 1, name: "Today" }),
		).toBeVisible();

		const nav = page.getByRole("navigation", { name: "Main navigation" });
		await expect(nav).toBeVisible();

		const links = nav.getByRole("link");
		await expect(links).toHaveCount(5);
		const expectedTabs = [
			{ label: "Today", href: "/today" },
			{ label: "Swipe", href: "/feeds/swipe/visual-preview" },
			{ label: "Gallery", href: "/feeds/visual-preview" },
			{ label: "Themes", href: "/knowledge" },
			{ label: "Menu", href: "/menu" },
		];
		for (const [i, tab] of expectedTabs.entries()) {
			const link = links.nth(i);
			await expect(link).toContainText(tab.label);
			await expect(link).toHaveAttribute("href", tab.href);
		}
		await expect(links.nth(0)).toHaveAttribute("aria-current", "page");
		await expect(links.nth(1)).not.toHaveAttribute("aria-current");
	});

	test("right swipe queues via mock backend, item appears on /today, and Remove removes it", async ({
		page,
	}) => {
		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, { data: [], nextCursor: "", hasMore: false }),
		);
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.fetchArticleContent, (route) =>
			fulfillJson(route, CONNECT_ARTICLE_CONTENT_RESPONSE),
		);

		let markAsReadCalls = 0;
		await page.route(CONNECT_RPC_PATHS.markAsRead, (route) => {
			markAsReadCalls++;
			return fulfillJson(route, CONNECT_MARK_AS_READ_RESPONSE);
		});

		await gotoMobileRoute(page, "feeds/swipe/visual-preview");
		const card = frontCard(page);
		await expect(
			card.getByRole("heading", { name: "AI Trends" }),
		).toBeVisible();

		// Right swipe card 1 ("AI Trends"), then left swipe card 2 ("Svelte 5 Tips")
		// to flush card 1's queue action to the mock backend.
		await swipeCard(page, "right");
		await expect(
			card.getByRole("heading", { name: "Svelte 5 Tips" }),
		).toBeVisible();
		const queueDone = page.waitForResponse((res) =>
			res.url().includes("ReadingService/QueueArticle"),
		);
		await swipeCard(page, "left");
		await expect(page.getByText("No more feeds")).toBeVisible();
		await queueDone;
		expect(markAsReadCalls).toBe(1);

		// Only from here: the swipe above needs real frames.
		await page.clock.install();
		await gotoMobileRoute(page, "today");
		await expect(page.getByTestId("today-queue-count")).toContainText(
			"1 of 7 articles",
		);
		await expect(page.getByText("AI Trends")).toBeVisible();

		await expect(page.getByText(/^Your /)).toBeVisible();
		// Remove is held back on purpose for half a second after the lead's reason arrives.
		await page.clock.fastForward(600);
		await page.getByRole("button", { name: /Remove AI Trends/i }).click();
		await expect(page.getByText("Nothing queued.")).toBeVisible();
		await expect(page.getByTestId("today-queue-count")).toHaveCount(0);
	});

	test("left swipe passes, right swipe queues, and UNDO works for both", async ({
		page,
	}) => {
		const queuedIds: string[] = [];
		const passedLinks: string[] = [];

		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, buildDeck(3)),
		);
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.getReadTodayQueue, (route) =>
			fulfillJson(route, { items: [], cap: 7, readCountSince: 0 }),
		);
		await page.route(CONNECT_RPC_PATHS.markAsRead, (route) => {
			const body = route.request().postDataJSON() as { articleUrl?: string };
			if (body?.articleUrl) passedLinks.push(body.articleUrl);
			return fulfillJson(route, CONNECT_MARK_AS_READ_RESPONSE);
		});
		await page.route(CONNECT_RPC_PATHS.queueArticle, (route) => {
			const body = route.request().postDataJSON() as { articleId?: string };
			if (body?.articleId) queuedIds.push(body.articleId);
			return fulfillJson(route, {
				outcome: "QUEUE_ARTICLE_OUTCOME_QUEUED",
				items: [],
				cap: 7,
			});
		});

		await gotoMobileRoute(page, "feeds/swipe/visual-preview");
		const card = frontCard(page);
		await expect(
			card.getByRole("heading", { name: "AI Trends" }),
		).toBeVisible();

		// Left swipe then UNDO cancels pass
		await swipeCard(page, "left");
		await expect(
			card.getByRole("heading", { name: "Svelte 5 Tips" }),
		).toBeVisible();
		await expect(page.getByTestId("dispatch-counter")).toHaveText("1 swiped");
		await page.getByTestId("dispatch-undo").click();
		await expect(
			card.getByRole("heading", { name: "AI Trends" }),
		).toBeVisible();
		await expect(page.getByTestId("dispatch-counter")).toHaveCount(0);
		expect(passedLinks).toHaveLength(0);

		// Right swipe then UNDO cancels queue
		await swipeCard(page, "right");
		await expect(
			card.getByRole("heading", { name: "Svelte 5 Tips" }),
		).toBeVisible();
		await page.getByTestId("dispatch-undo").click();
		await expect(
			card.getByRole("heading", { name: "AI Trends" }),
		).toBeVisible();
		expect(queuedIds).toHaveLength(0);

		// Left swipe card 1 -> passes when card 2 is swiped left
		await swipeCard(page, "left");
		await expect(
			card.getByRole("heading", { name: "Svelte 5 Tips" }),
		).toBeVisible();
		await swipeCard(page, "left");
		await expect.poll(() => passedLinks.length).toBe(1);
		expect(queuedIds).toHaveLength(0);
	});

	test("8th right swipe is refused with full notice", async ({ page }) => {
		const queuedItems: Array<{
			articleId: string;
			title: string;
			url: string;
			sourceName: string;
			imageUrl: string;
			queuedAt: string;
			expiresAt: string;
		}> = [];

		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, buildDeck(8)),
		);
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.getReadTodayQueue, (route) =>
			fulfillJson(route, { items: queuedItems, cap: 7, readCountSince: 0 }),
		);
		await page.route(CONNECT_RPC_PATHS.queueArticle, (route) => {
			const body = route.request().postDataJSON() as { articleId?: string };
			if (queuedItems.length >= 7) {
				return fulfillJson(route, {
					outcome: "QUEUE_ARTICLE_OUTCOME_QUEUE_FULL",
					items: queuedItems,
					cap: 7,
				});
			}
			queuedItems.push({
				articleId: body.articleId ?? "art",
				title: `Title ${body.articleId}`,
				url: `https://example.com/${body.articleId}`,
				sourceName: "Source",
				imageUrl: "",
				queuedAt: new Date().toISOString(),
				expiresAt: new Date(Date.now() + 48 * 3600_000).toISOString(),
			});
			return fulfillJson(route, {
				outcome: "QUEUE_ARTICLE_OUTCOME_QUEUED",
				items: queuedItems,
				cap: 7,
			});
		});

		await gotoMobileRoute(page, "feeds/swipe/visual-preview");
		const card = frontCard(page);

		for (let i = 0; i < 7; i++) {
			await expect(card).toBeVisible();
			await swipeCard(page, "right");
			await expect(page.getByTestId("dispatch-counter")).toHaveText(
				`${i + 1} swiped`,
			);
		}

		// 8th right swipe must be refused immediately because 6 committed + 1 pending = 7
		const eighthTitle = await card.locator("h2").textContent();
		await swipeCard(page, "right");

		await expect(page.getByTestId("swipe-notice")).toHaveText(
			"Read today is full (7). Read or remove one first.",
		);
		await expect(card.locator("h2")).toHaveText(eighthTitle ?? "");
	});

	test("Pass and Read today buttons mirror the swipes", async ({ page }) => {
		const queuedIds: string[] = [];
		const passedLinks: string[] = [];

		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, { data: [], nextCursor: "", hasMore: false }),
		);
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.getReadTodayQueue, (route) =>
			fulfillJson(route, { items: [], cap: 7, readCountSince: 0 }),
		);
		await page.route(CONNECT_RPC_PATHS.markAsRead, (route) => {
			const body = route.request().postDataJSON() as { articleUrl?: string };
			if (body?.articleUrl) passedLinks.push(body.articleUrl);
			return fulfillJson(route, CONNECT_MARK_AS_READ_RESPONSE);
		});
		await page.route(CONNECT_RPC_PATHS.queueArticle, (route) => {
			const body = route.request().postDataJSON() as { articleId?: string };
			if (body?.articleId) queuedIds.push(body.articleId);
			return fulfillJson(route, {
				outcome: "QUEUE_ARTICLE_OUTCOME_QUEUED",
				items: [],
				cap: 7,
			});
		});

		await gotoMobileRoute(page, "feeds/swipe/visual-preview");
		const card = frontCard(page);
		await expect(
			card.getByRole("heading", { name: "AI Trends" }),
		).toBeVisible();

		await page.getByTestId("swipe-queue-button").click();
		await expect(
			card.getByRole("heading", { name: "Svelte 5 Tips" }),
		).toBeVisible();
		await expect(page.getByTestId("dispatch-counter")).toHaveText("1 swiped");

		// The buttons drop the second half of a double press for half a second.
		await expect(async () => {
			await page.getByTestId("swipe-pass-button").click();
			await expect(page.getByText("No more feeds")).toBeVisible({
				timeout: 200,
			});
		}).toPass();

		await expect
			.poll(() => queuedIds)
			.toEqual(["01938e82-7c00-7a7b-9b10-000000000001"]);
		await expect
			.poll(() => passedLinks)
			.toEqual(["https://example.com/svelte-5"]);
	});

	test("reader overlay reaches every control at 360px, directly or behind More, without overflow", async ({
		page,
	}) => {
		await page.setViewportSize({ width: 360, height: 800 });
		await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
			fulfillJson(route, buildDeck(2)),
		);
		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, buildDeck(2)),
		);
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.getReadTodayQueue, (route) =>
			fulfillJson(route, { items: [], cap: 7, readCountSince: 0 }),
		);
		await page.route(CONNECT_RPC_PATHS.fetchArticleContent, (route) =>
			fulfillJson(route, CONNECT_ARTICLE_CONTENT_RESPONSE),
		);

		await gotoMobileRoute(page, "feeds/visual-preview");
		await page.getByTestId("gallery-tile").first().click();

		const overlay = page.getByTestId("reader-overlay");
		await expect(overlay).toBeVisible();

		const bar = overlay.locator("header.overlay-bar");
		await expect(bar).toBeVisible();

		const overflow = await bar.evaluate((el) => ({
			scrollWidth: el.scrollWidth,
			clientWidth: el.clientWidth,
		}));
		expect(overflow.scrollWidth).toBeLessThanOrEqual(overflow.clientWidth);

		await overlay.getByRole("button", { name: "More", exact: true }).click();
		const controls = [
			overlay.getByTestId("reader-overlay-close"),
			overlay.getByTestId("reader-prev-button"),
			overlay.getByTestId("reader-next-button"),
			overlay.getByTestId("reader-mark-read-button"),
			overlay.getByTestId("read-today-toggle-button"),
			overlay.getByTestId("fetch-button"),
			overlay.getByTestId("translate-button"),
			overlay.getByTestId("summarize-button"),
			overlay.getByRole("link", { name: "Open original" }),
		];

		for (const control of controls) {
			await expect(control).toBeVisible();
			const box = await control.boundingBox();
			expect(box).not.toBeNull();
			if (box) {
				expect(box.width).toBeGreaterThanOrEqual(44);
				expect(box.height).toBeGreaterThanOrEqual(44);
				expect(box.x + box.width).toBeLessThanOrEqual(360.5);
			}
		}
	});

	/** Opens the first of two gallery articles and scrolls until More joins the bar. */
	async function scrolledOverlayBar(page: Page, width: number) {
		await page.setViewportSize({ width, height: 640 });
		for (const path of [
			CONNECT_RPC_PATHS.getAllFeeds,
			CONNECT_RPC_PATHS.getUnreadFeeds,
		]) {
			await page.route(path, (route) => fulfillJson(route, buildDeck(2)));
		}
		await page.route(CONNECT_RPC_PATHS.getReadTodayQueue, (route) =>
			fulfillJson(route, { items: [], cap: 7, readCountSince: 0 }),
		);
		await page.route(CONNECT_RPC_PATHS.fetchArticleContent, (route) =>
			fulfillJson(route, {
				url: "https://example.com/deck-1",
				content: "<p>A long paragraph of the article body.</p>".repeat(80),
				articleId: deckUuid(1),
			}),
		);

		await gotoMobileRoute(page, "feeds/visual-preview");
		await page.getByTestId("gallery-tile").first().click();
		const overlay = page.getByTestId("reader-overlay");
		await expect(overlay.getByText("A long paragraph").first()).toBeVisible();
		await overlay.getByTestId("reader-overlay-body").evaluate((el) => {
			el.scrollTop = 2000;
		});

		const more = overlay.getByRole("button", { name: "More actions" });
		await expect(more).toBeInViewport();
		const tops = [];
		for (const control of [
			overlay.getByTestId("reader-overlay-close"),
			overlay.getByTestId("reader-prev-button"),
			overlay.getByTestId("reader-next-button"),
			more,
		]) {
			const box = await control.boundingBox();
			tops.push((box?.y ?? 0) + (box?.height ?? 0) / 2);
			expect((box?.x ?? 0) + (box?.width ?? 0)).toBeLessThanOrEqual(width);
		}
		expect(Math.max(...tops) - Math.min(...tops)).toBeLessThan(8);

		return { overlay, more };
	}

	test("reader overlay shows where the article sits beside More at 390px", async ({
		page,
	}) => {
		const { overlay } = await scrolledOverlayBar(page, 390);

		await expect(overlay.getByText("1 of 2")).toBeVisible();
	});

	test("reader overlay keeps previous, next and More on one line at 360px once scrolled", async ({
		page,
	}) => {
		const { overlay, more } = await scrolledOverlayBar(page, 360);

		await more.click();
		await overlay
			.getByRole("group", { name: "All article actions" })
			.getByRole("button", { name: "Translate" })
			.click();
		await expect(
			overlay.getByTestId("article-translation-banner"),
		).toBeAttached();
	});

	test("pressing Translate on the mobile reader overlay streams inline translation and toggles original", async ({
		page,
	}) => {
		await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
			fulfillJson(route, buildDeck(2)),
		);
		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, buildDeck(2)),
		);
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.getReadTodayQueue, (route) =>
			fulfillJson(route, { items: [], cap: 7, readCountSince: 0 }),
		);
		await page.route(CONNECT_RPC_PATHS.fetchArticleContent, (route) =>
			fulfillJson(route, {
				url: "https://example.com/deck-1",
				content: "<p>Original English mobile article body.</p>",
				articleId: deckUuid(1),
			}),
		);
		await page.route(CONNECT_RPC_PATHS.streamTranslate, (route) =>
			fulfillConnectStream(route, [
				{
					chunk: "モバイル翻訳の第一段落です。\n\nモバイル翻訳の第二段落です。",
					isFinal: true,
					articleId: deckUuid(1),
					targetLanguage: "ja",
				},
			]),
		);

		await gotoMobileRoute(page, "feeds/visual-preview");
		await page.getByTestId("gallery-tile").first().click();

		const overlay = page.getByTestId("reader-overlay");
		await expect(overlay).toBeVisible();
		await expect(
			overlay.getByText("Original English mobile article body."),
		).toBeVisible();

		const translateBtn = overlay.getByTestId("translate-button");
		await expect(translateBtn).toBeVisible();
		await expect(translateBtn).toBeEnabled();
		await translateBtn.click();

		await expect(
			overlay.getByTestId("article-translation-banner"),
		).toBeVisible();
		const translationBody = overlay.getByTestId("article-translation-body");
		await expect(translationBody).toContainText("モバイル翻訳の第一段落です。");
		await expect(translationBody).toContainText("モバイル翻訳の第二段落です。");
		await expect(translateBtn).toHaveAttribute("aria-pressed", "true");

		// Pressing it again returns to the original text
		await translateBtn.click();
		await expect(
			overlay.getByText("Original English mobile article body."),
		).toBeVisible();
		await expect(translateBtn).toHaveAttribute("aria-pressed", "false");
	});

	test("queued article opened from /today disappears and count drops once mock reports it read", async ({
		page,
	}) => {
		const longBody = Array.from(
			{ length: 24 },
			(_, idx) =>
				`<p>Paragraph ${idx + 1}: Analytical prose for read-today completion flow verification in mobile reader overlay.</p>`,
		).join("");

		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, { data: [], nextCursor: "", hasMore: false }),
		);
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.markAsRead, (route) =>
			fulfillJson(route, CONNECT_MARK_AS_READ_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.fetchArticleContent, (route) =>
			fulfillJson(route, {
				url: "https://example.com/ai-trends",
				content: longBody,
				articleId: "01938e82-7c00-7a7b-9b10-000000000001",
			}),
		);

		// Queue card 1 ("AI Trends") via swipe -> flush on card 2 pass
		await gotoMobileRoute(page, "feeds/swipe/visual-preview");
		const card = frontCard(page);
		await expect(
			card.getByRole("heading", { name: "AI Trends" }),
		).toBeVisible();
		await swipeCard(page, "right");
		await expect(
			card.getByRole("heading", { name: "Svelte 5 Tips" }),
		).toBeVisible();
		const queueDone = page.waitForResponse((res) =>
			res.url().includes("ReadingService/QueueArticle"),
		);
		await swipeCard(page, "left");
		await expect(page.getByText("No more feeds")).toBeVisible();
		await queueDone;

		await gotoMobileRoute(page, "today");
		await expect(page.getByTestId("today-queue-count")).toContainText(
			"1 of 7 articles",
		);
		await expect(page.getByText("AI Trends")).toBeVisible();

		// Open from /today, scroll to bottom, dwell >= 1s, and close overlay
		await page.getByRole("button", { name: "Read AI Trends" }).click();
		const overlay = page.getByTestId("reader-overlay");
		await expect(overlay).toBeVisible();
		await expect(overlay.getByText(/Paragraph 1:/)).toBeVisible();

		const overlayBody = overlay.getByTestId("reader-overlay-body");
		await overlayBody.evaluate((el) => {
			el.scrollTop = el.scrollHeight;
			el.dispatchEvent(new Event("scroll"));
		});
		// biome-ignore lint/suspicious/noPlaywrightWaitForTimeout: app dwell threshold requires >= 1000ms elapsed performance.now() before overlay close
		await page.waitForTimeout(1150);

		await overlay.getByTestId("reader-overlay-close").click();
		await expect(overlay).toBeHidden();

		await expect(page.getByText("Nothing queued.")).toBeVisible();
		await expect(page.getByTestId("today-queue-count")).toHaveCount(0);
	});

	test("right swipe whose QueueArticle is rejected restores the card and shows the notice", async ({
		page,
	}) => {
		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, { data: [], nextCursor: "", hasMore: false }),
		);
		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.getReadTodayQueue, (route) =>
			fulfillJson(route, { items: [], cap: 7, readCountSince: 0 }),
		);
		await page.route(CONNECT_RPC_PATHS.queueArticle, (route) =>
			route.fulfill({
				status: 400,
				contentType: "application/json",
				body: JSON.stringify({
					code: "invalid_argument",
					message: "article_id must be a valid UUID",
				}),
			}),
		);

		await gotoMobileRoute(page, "feeds/swipe/visual-preview");
		const card = frontCard(page);
		await expect(
			card.getByRole("heading", { name: "AI Trends" }),
		).toBeVisible();

		// Right swipe Card 1 -> held in pending slot; left swipe Card 2 -> flushes Card 1 and triggers rejection
		await swipeCard(page, "right");
		await expect(
			card.getByRole("heading", { name: "Svelte 5 Tips" }),
		).toBeVisible();
		await swipeCard(page, "left");

		await expect(page.getByTestId("swipe-notice")).toContainText(
			'Could not add "AI Trends" to Read today.',
		);
		await expect(
			card.getByRole("heading", { name: "AI Trends" }),
		).toBeVisible();
	});
});
