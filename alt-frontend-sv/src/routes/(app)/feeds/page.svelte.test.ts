/**
 * `/feeds` across a rotation.
 *
 * The two viewports used to be two unrelated readers of the wire: a
 * `<FeedGrid>` in the desktop arm and a 562-line `FeedsClient` in the phone arm,
 * each with its own `feeds`, cursor, `hasMore` and read-set. Flipping the
 * `{#if}` destroyed whichever was live and built the other from nothing — page
 * one fetched again, every page infinite scroll had added thrown away, the
 * scroll position gone with the DOM, and every article the reader had marked
 * read back on screen.
 *
 * The markup cannot tell those apart, so these follow the live nodes: mark the
 * list, rotate, and require the mark to still be there.
 */
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import {
	getAllFeedsWithCursorClient,
	getFeedsWithCursorClient,
	listSubscriptionsClient,
	updateFeedReadStatusClient,
} from "#lib/api/client/feeds.js";
import { getReadTodayQueue } from "#lib/connect/reading.js";
import {
	closeReaderOverlay,
	openReaderOverlay,
	replaceReaderOverlayItems,
} from "#lib/reader/reader-overlay.svelte.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import { createRenderFeed } from "../../../../tests/fixtures/feeds";

vi.mock("#lib/api/client/feeds.js", { spy: true });
vi.mock("#lib/api/client/articles.js", { spy: true });
vi.mock("#lib/connect/reading.js", { spy: true });
vi.mock("#lib/connect/transport-client.js", { spy: true });
vi.mock("#lib/reader/reader-overlay.svelte.js", () => ({
	openReaderOverlay: vi.fn(),
	replaceReaderOverlayItems: vi.fn(),
	closeReaderOverlay: vi.fn(),
	updateReaderOverlayArticleId: vi.fn(),
	navigateReaderOverlay: vi.fn(),
	getReaderOverlaySession: vi.fn(),
	resetReaderOverlaySessions: vi.fn(),
}));

import Page from "./+page.svelte";

const PORTRAIT = { width: 393, height: 851 };
const LANDSCAPE = { width: 851, height: 393 };

const WIRE: RenderFeed[] = Array.from({ length: 5 }, (_, i) =>
	createRenderFeed(`wire-${i + 1}`, `https://example.com/wire-${i + 1}`),
);

/** The dispatch the mark-as-read cases act on. */
const FIRST = WIRE[0] as RenderFeed;

async function settle(ms = 250) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

function gridRoot(): HTMLElement | null {
	return document.querySelector<HTMLElement>(".wire-container");
}

function cardTitles(): string[] {
	const list = gridRoot()?.querySelector('[class*="grid-cols"]');
	if (!list) return [];
	return Array.from(list.children).map(
		(child) => child.querySelector("a")?.textContent?.trim() ?? "",
	);
}

const renderPage = () =>
	render(Page, { props: { data: { initialFeeds: [] } } });

describe("Feeds page continuity across a rotation", () => {
	beforeEach(() => {
		readTodayQueue.reset();
		vi.mocked(getReadTodayQueue).mockReset();
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 0,
		});
		// Which RPC the page uses depends on the width it was *opened* at — the
		// desk starts on the whole wire, the phone on the unread one — so both
		// are stubbed and the assertions below count the one in play.
		for (const fn of [getFeedsWithCursorClient, getAllFeedsWithCursorClient]) {
			vi.mocked(fn).mockReset();
			vi.mocked(fn).mockResolvedValue({
				data: WIRE,
				next_cursor: undefined,
				has_more: false,
			} as unknown as Awaited<ReturnType<typeof getFeedsWithCursorClient>>);
		}

		vi.mocked(listSubscriptionsClient).mockReset();
		vi.mocked(listSubscriptionsClient).mockResolvedValue([]);

		vi.mocked(updateFeedReadStatusClient).mockReset();
		vi.mocked(updateFeedReadStatusClient).mockResolvedValue(
			undefined as unknown as Awaited<
				ReturnType<typeof updateFeedReadStatusClient>
			>,
		);

		vi.mocked(openReaderOverlay).mockReset();
		vi.mocked(replaceReaderOverlayItems).mockReset();
		vi.mocked(closeReaderOverlay).mockReset();
	});

	it("keeps an article the reader marked read off the wire after a rotation", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await renderPage();
		await settle(400);

		expect(cardTitles()).toHaveLength(WIRE.length);

		await page
			.getByRole("button", {
				name: `Mark as Read: ${FIRST.title}`,
				exact: true,
			})
			.click();
		await settle(400);

		expect(cardTitles()).not.toContain(FIRST.title);
		const afterRead = cardTitles().length;

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(400);
		expect(cardTitles()).not.toContain(FIRST.title);
		expect(cardTitles()).toHaveLength(afterRead);

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle(400);
		expect(cardTitles()).not.toContain(FIRST.title);
		expect(cardTitles()).toHaveLength(afterRead);
	});

	it("marks one article read when the card's button is pressed twice", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await renderPage();
		await settle(400);

		const box = page
			.getByRole("button", {
				name: `Mark as Read: ${FIRST.title}`,
				exact: true,
			})
			.element()
			.getBoundingClientRect();
		for (const pause of [120, 0]) {
			document
				.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2)
				?.dispatchEvent(
					new MouseEvent("click", { bubbles: true, cancelable: true }),
				);
			await settle(pause);
		}

		expect(vi.mocked(updateFeedReadStatusClient).mock.calls).toEqual([
			[FIRST.normalizedUrl],
		]);
	});

	it("dates a card on the phone, though the list never names an author", async () => {
		const { author: _author, ...anonymous } = FIRST;
		vi.mocked(getFeedsWithCursorClient).mockResolvedValue({
			data: [{ ...anonymous, created_at: "2026-11-18T03:00:00Z" }],
			next_cursor: undefined,
			has_more: false,
		} as unknown as Awaited<ReturnType<typeof getFeedsWithCursorClient>>);
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await renderPage();

		await expect
			.element(page.getByTestId("feed-card-container"))
			.toHaveTextContent(/Nov 1[78], 2026/);
	});

	it("announces a mark-as-read to a screen reader", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await renderPage();
		await settle(400);

		await page
			.getByRole("button", {
				name: `Mark as Read: ${FIRST.title}`,
				exact: true,
			})
			.click();
		await settle(200);

		// The card vanishes on a tap with nothing else on screen changing; the
		// phone list carried a live region saying so, and folding the two lists
		// together must not quietly drop it.
		const live = document.querySelector('[aria-live="assertive"]');
		expect(live?.textContent?.trim()).toBe("Feed marked as read");
	});

	it("keeps the same list element across a 851 -> 393 -> 851 round trip", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await renderPage();
		await settle(400);

		const before = gridRoot();
		expect(before).not.toBeNull();
		(before as HTMLElement).dataset.identityProbe = "landscape";

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle(400);
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(400);

		expect(gridRoot()).toBe(before);
		expect(gridRoot()?.dataset.identityProbe).toBe("landscape");
	});

	it("does not re-fetch the wire, or lose dispatches, when the phone is rotated", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await renderPage();
		await settle(400);

		const fetchesBefore = vi.mocked(getFeedsWithCursorClient).mock.calls.length;
		expect(cardTitles()).toHaveLength(WIRE.length);

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(400);
		expect(cardTitles()).toHaveLength(WIRE.length);
		expect(vi.mocked(getFeedsWithCursorClient).mock.calls.length).toBe(
			fetchesBefore,
		);

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle(400);
		expect(cardTitles()).toHaveLength(WIRE.length);
		expect(vi.mocked(getFeedsWithCursorClient).mock.calls.length).toBe(
			fetchesBefore,
		);

		// And it must still be reading the same wire. Deriving `unreadOnly` from
		// the viewport would swap the RPC mid-session, and the grid answers a
		// changed data source by dropping the list and fetching page one — the
		// same damage by a different route.
		expect(vi.mocked(getAllFeedsWithCursorClient)).not.toHaveBeenCalled();
	});

	it("offers a way out of an empty wire at both widths", async () => {
		for (const fn of [getFeedsWithCursorClient, getAllFeedsWithCursorClient]) {
			vi.mocked(fn).mockResolvedValue({
				data: [],
				next_cursor: undefined,
				has_more: false,
			} as unknown as Awaited<ReturnType<typeof getFeedsWithCursorClient>>);
		}

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await renderPage();
		await settle(400);

		// The phone arm shipped a labelled empty region with a link to add a
		// first feed; the desktop grid had the sentence "No dispatches on the
		// wire" and no way forward.
		await expect
			.element(page.getByRole("region", { name: /empty feed state/i }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: /add your first feed/i }))
			.toBeInTheDocument();
	});

	it("opens the unified reader overlay on mobile Show Details without rendering FeedDetails", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await renderPage();
		await settle(400);

		await page
			.getByRole("button", { name: `Show details: ${FIRST.title}` })
			.click();

		expect(openReaderOverlay).toHaveBeenCalledTimes(1);
		const ctx = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		expect(ctx?.surface).toBe(ReadingSurface.OTHER);
		expect(ctx?.currentIndex).toBe(0);
		expect(ctx?.items).toHaveLength(WIRE.length);
		expect(document.querySelector('[role="dialog"]')).toBeNull();
	});

	it("opens the unified reader overlay on desktop card click and advances overlay items on Mark as Read", async () => {
		await page.viewport(1280, 800);
		await renderPage();
		await settle(400);

		await page.getByRole("button", { name: `Open ${FIRST.title}` }).click();

		expect(openReaderOverlay).toHaveBeenCalledTimes(1);
		const ctx = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		expect(ctx?.surface).toBe(ReadingSurface.OTHER);
		expect(ctx?.currentIndex).toBe(0);
		expect(ctx?.items?.[0]?.url).toBe(FIRST.normalizedUrl);

		const firstItem = ctx?.items?.[0];
		expect(firstItem).toBeDefined();
		if (firstItem) {
			await ctx?.onMarkAsRead?.(firstItem);
		}

		expect(updateFeedReadStatusClient).toHaveBeenCalledWith(
			FIRST.normalizedUrl,
		);
		expect(replaceReaderOverlayItems).toHaveBeenCalledWith(
			expect.arrayContaining([
				expect.objectContaining({ url: WIRE[1]?.normalizedUrl }),
			]),
			0,
		);
		expect(document.querySelector('[role="dialog"]')).toBeNull();
	});

	it("hides queued articles from the /feeds unread list by normalized URL without marking read", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValueOnce({
			items: [
				{
					articleId: "other-id",
					title: FIRST.title,
					url: `${FIRST.normalizedUrl}/?utm_source=feed`,
					sourceName: "Source",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 3600_000),
				},
			],
			cap: 7,
			readCountSince: 0,
		});

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await renderPage();
		await settle(400);

		expect(cardTitles()).not.toContain(FIRST.title);
		expect(cardTitles()).toHaveLength(WIRE.length - 1);
		expect(updateFeedReadStatusClient).not.toHaveBeenCalled();
	});
});
