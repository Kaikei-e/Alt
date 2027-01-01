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
	openReaderOverlay,
	replaceReaderOverlayItems,
} from "#lib/reader/reader-overlay.svelte.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import { CONNECTION_RECOVERY_KEY } from "#lib/stores/connection-recovery.svelte.js";
import { createRenderFeed } from "../../../../tests/fixtures/feeds";

vi.mock("#lib/api/client/feeds.js", { spy: true });
vi.mock("#lib/api/client/articles.js", { spy: true });
vi.mock("#lib/connect/reading.js", { spy: true });
vi.mock("#lib/connect/transport-client.js", { spy: true });
vi.mock("#lib/reader/reader-overlay.svelte.js", () => ({
	openReaderOverlay: vi.fn(),
	replaceReaderOverlayItems: vi.fn(),
	updateReaderOverlayArticleId: vi.fn(),
	navigateReaderOverlay: vi.fn(),
	getReaderOverlaySession: vi.fn(),
	resetReaderOverlaySessions: vi.fn(),
}));

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
	afterNavigate: vi.fn(),
	beforeNavigate: vi.fn(),
	snapshot: vi.fn(),
	pushState: vi.fn(),
	replaceState: vi.fn(),
}));

import Page from "./+page.svelte";
import "../../layout.css";

const PORTRAIT = { width: 820, height: 1180 };
const LANDSCAPE = { width: 1180, height: 820 };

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
	return Array.from(
		gridRoot()?.querySelectorAll(
			'[data-testid="feed-card-container"] .t-row',
		) ?? [],
	).map((title) => title.textContent?.trim() ?? "");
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
	});

	it("keeps an article the reader marked read off the wire after a rotation", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await renderPage();
		await settle(400);

		expect(cardTitles()).toHaveLength(WIRE.length);

		await page
			.getByRole("button", {
				name: `Mark as read: ${FIRST.title}`,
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
				name: `Mark as read: ${FIRST.title}`,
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

		window.dispatchEvent(new Event("pagehide"));
		expect(vi.mocked(updateFeedReadStatusClient).mock.calls).toEqual([
			[FIRST.normalizedUrl, { keepalive: true }],
		]);
	});

	it("announces a mark-as-read to a screen reader", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await renderPage();
		await settle(400);

		await page
			.getByRole("button", {
				name: `Mark as read: ${FIRST.title}`,
				exact: true,
			})
			.click();

		// The row vanishes on a tap, so the change has to be said as well.
		await expect
			.element(page.getByRole("status").filter({ hasText: "Marked as read" }))
			.toBeInTheDocument();
	});

	it("keeps the same list element across a 1180 -> 820 -> 1180 round trip", async () => {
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

	it("does not re-fetch the wire, or lose dispatches, when the tablet is rotated", async () => {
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

	it("offers a way to add a feed when the library is empty", async () => {
		for (const fn of [getFeedsWithCursorClient, getAllFeedsWithCursorClient]) {
			vi.mocked(fn).mockResolvedValue({
				data: [],
				next_cursor: undefined,
				has_more: false,
			} as unknown as Awaited<ReturnType<typeof getFeedsWithCursorClient>>);
		}

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await renderPage();

		await expect
			.element(page.getByRole("region", { name: /empty feed state/i }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Add a feed" }))
			.toHaveAttribute("href", "/settings/feeds");
	});

	it("opens the unified reader overlay when a phone row is pressed", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await renderPage();
		await settle(400);

		await page.getByRole("button", { name: `Open ${FIRST.title}` }).click();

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
			FIRST.normalizedUrl,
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

describe("Library", () => {
	const page1 = (data: RenderFeed[]) =>
		({
			data,
			next_cursor: undefined,
			has_more: false,
		}) as unknown as Awaited<ReturnType<typeof getFeedsWithCursorClient>>;

	const mark = (feed: RenderFeed) =>
		page.getByRole("button", {
			name: `Mark as read: ${feed.title}`,
			exact: true,
		});

	const open = async (viewport = PORTRAIT) => {
		await page.viewport(viewport.width, viewport.height);
		const screen = await renderPage();
		await expect
			.element(page.getByTestId("feed-card-container").first())
			.toBeInTheDocument();
		return screen;
	};

	beforeEach(() => {
		readTodayQueue.reset();
		vi.mocked(getReadTodayQueue).mockReset();
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 0,
		});
		for (const fn of [getFeedsWithCursorClient, getAllFeedsWithCursorClient]) {
			vi.mocked(fn).mockReset();
			vi.mocked(fn).mockResolvedValue(page1(WIRE));
		}
		vi.mocked(listSubscriptionsClient).mockReset();
		vi.mocked(listSubscriptionsClient).mockResolvedValue(
			[
				"https://feeds.wire.example/rss",
				"https://www.wire.example/atom",
				"https://notes.example/rss",
			].map((url, i) => ({
				id: `source-${i}`,
				url,
				title: "",
				isSubscribed: true,
				createdAt: "2026-01-01T00:00:00Z",
			})),
		);
		vi.mocked(updateFeedReadStatusClient).mockReset();
		vi.mocked(updateFeedReadStatusClient).mockResolvedValue(undefined);
		vi.mocked(openReaderOverlay).mockReset();
	});

	it("is called Library on the screen and on the tab", async () => {
		await open();

		await expect
			.element(page.getByRole("heading", { level: 1, name: "Library" }))
			.toBeInTheDocument();
		expect(document.title).toBe("Library - Alt");
	});

	it("files the rows under the day they arrived, and names where from", async () => {
		const today = new Date().toISOString();
		vi.mocked(getFeedsWithCursorClient).mockResolvedValue(
			page1([
				{ ...FIRST, created_at: today },
				{ ...(WIRE[1] as RenderFeed), created_at: "2020-01-06T12:00:00Z" },
				{ ...(WIRE[2] as RenderFeed), created_at: "2020-01-06T11:00:00Z" },
			]),
		);
		await open();

		expect(
			Array.from(gridRoot()?.querySelectorAll("h2") ?? []).map((h) =>
				h.textContent?.trim(),
			),
		).toEqual(["Today", "Jan 6, 2020"]);
		const row = page.getByRole("article", { name: `Feed: ${FIRST.title}` });
		await expect.element(row).toMatchTextContent(FIRST.excerpt);
		await expect.element(row).toMatchTextContent("example.com");
	});

	it("takes a mark-as-read back without telling the server", async () => {
		await open();

		await mark(FIRST).click();
		await expect.element(page.getByText("Marked as read")).toBeInTheDocument();
		expect(cardTitles()).not.toContain(FIRST.title);

		await page.getByRole("button", { name: "Undo" }).click();

		await expect.poll(cardTitles).toEqual(WIRE.map((feed) => feed.title));
		window.dispatchEvent(new Event("pagehide"));
		expect(updateFeedReadStatusClient).not.toHaveBeenCalled();
	});

	it("tells the server once the next one is marked", async () => {
		await open();

		await mark(FIRST).click();
		// Presses are dropped while the row below slides into place.
		await settle(600);
		await mark(WIRE[1] as RenderFeed).click();

		expect(vi.mocked(updateFeedReadStatusClient).mock.calls).toEqual([
			[FIRST.normalizedUrl],
		]);
	});

	it("tells the server when the offer to undo runs out", async () => {
		await open();

		await mark(FIRST).click();
		expect(updateFeedReadStatusClient).not.toHaveBeenCalled();

		await expect
			.poll(() => vi.mocked(updateFeedReadStatusClient).mock.calls, {
				timeout: 8000,
			})
			.toEqual([[FIRST.normalizedUrl]]);
	});

	it("tells the server when the reader leaves the screen", async () => {
		const screen = await open();

		await mark(FIRST).click();
		await screen.unmount();

		expect(vi.mocked(updateFeedReadStatusClient).mock.calls).toEqual([
			[FIRST.normalizedUrl],
		]);
	});

	it("puts the row back and says so there when the server refuses, then retries", async () => {
		vi.mocked(updateFeedReadStatusClient).mockRejectedValueOnce(
			new Error("connection lost"),
		);
		await open();

		await mark(FIRST).click();
		window.dispatchEvent(new Event("pagehide"));

		const row = page.getByRole("article", { name: `Feed: ${FIRST.title}` });
		await expect
			.element(row.getByRole("alert"))
			.toMatchTextContent("Could not mark as read. The item is still unread.");
		expect(cardTitles()).toHaveLength(WIRE.length);
		// The offer to undo must not go on saying it was done.
		expect(page.getByRole("button", { name: "Undo" }).query()).toBeNull();

		await settle(600);
		await row.getByRole("button", { name: "Retry" }).click();

		await expect.poll(cardTitles).not.toContain(FIRST.title);
		expect(updateFeedReadStatusClient).toHaveBeenCalledTimes(2);
		expect(page.getByRole("alert").query()).toBeNull();
	});

	it("hands the focus to the row that takes the marked one's place", async () => {
		await open();

		await mark(FIRST).click();

		await expect
			.element(page.getByRole("button", { name: `Open ${WIRE[1]?.title}` }))
			.toHaveFocus();
	});

	it("switches between unread and all on the desk", async () => {
		await page.viewport(1280, 800);
		vi.mocked(getAllFeedsWithCursorClient).mockResolvedValue(
			page1([{ ...FIRST, isRead: true }]),
		);
		await renderPage();
		await expect
			.element(page.getByRole("button", { name: "All", exact: true }))
			.toHaveAttribute("aria-pressed", "true");
		// A row already read offers nothing more to mark.
		await expect
			.element(page.getByTestId("feed-card-container"))
			.toBeInTheDocument();
		expect(mark(FIRST).query()).toBeNull();

		await page.getByRole("button", { name: "Unread", exact: true }).click();

		await expect.poll(cardTitles).toEqual(WIRE.map((feed) => feed.title));
	});

	it("filters on a phone from one Filter panel", async () => {
		await open();

		await page.getByRole("button", { name: "Filter" }).click();
		const panel = page.getByRole("dialog", { name: "Filter" });
		await expect.element(panel).toBeInTheDocument();
		await expect
			.element(panel.getByRole("button", { name: /wire\.example/ }))
			.toMatchTextContent("2 feeds");

		await panel.getByRole("button", { name: /wire\.example/ }).click();
		await expect
			.element(panel.getByRole("button", { name: /wire\.example/ }))
			.toHaveAttribute("aria-pressed", "true");
		await expect
			.poll(() => vi.mocked(getFeedsWithCursorClient).mock.lastCall?.[2])
			.toEqual(["source-0", "source-1"]);

		await panel.getByRole("button", { name: "All", exact: true }).click();
		await expect
			.poll(() => vi.mocked(getAllFeedsWithCursorClient).mock.lastCall?.[2])
			.toEqual(["source-0", "source-1"]);

		await panel.getByRole("button", { name: "Close" }).click();
		await expect.element(panel).not.toBeInTheDocument();
		await page
			.getByRole("button", { name: "Stop hiding wire.example" })
			.click();
		await expect
			.poll(() => vi.mocked(getAllFeedsWithCursorClient).mock.lastCall?.[2])
			.toBeUndefined();
	});
});

describe("Library marks that cross another event", () => {
	const ARTICLE: RenderFeed = { ...FIRST, articleId: "article-1" };
	let recover: () => void = () => {};
	const recovery = {
		subscribe(callback: (info: { reason: string }) => void) {
			recover = () => callback({ reason: "test" });
			return () => {};
		},
	};
	const serve = (data: RenderFeed[]) => {
		for (const fn of [getFeedsWithCursorClient, getAllFeedsWithCursorClient]) {
			vi.mocked(fn).mockReset();
			vi.mocked(fn).mockResolvedValue({
				data,
				next_cursor: undefined,
				has_more: false,
			} as unknown as Awaited<ReturnType<typeof getFeedsWithCursorClient>>);
		}
	};
	const desk = async () => {
		await page.viewport(1280, 800);
		await render(Page, {
			props: { data: { initialFeeds: [] } },
			context: new Map([[CONNECTION_RECOVERY_KEY, recovery]]),
		});
		await settle(400);
	};
	const mark = () =>
		page.getByRole("button", {
			name: `Mark as read: ${FIRST.title}`,
			exact: true,
		});

	beforeEach(() => {
		readTodayQueue.reset();
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 0,
		});
		vi.mocked(listSubscriptionsClient).mockResolvedValue([]);
		vi.mocked(updateFeedReadStatusClient).mockReset();
		vi.mocked(updateFeedReadStatusClient).mockResolvedValue(
			undefined as unknown as Awaited<
				ReturnType<typeof updateFeedReadStatusClient>
			>,
		);
		vi.mocked(openReaderOverlay).mockReset();
		vi.mocked(replaceReaderOverlayItems).mockReset();
		serve([ARTICLE, ...WIRE.slice(1)]);
	});

	it("does not bring a marked row back as unread, and shows it once the server says read", async () => {
		await desk();
		await mark().click();
		window.dispatchEvent(new Event("pagehide"));

		recover();
		await settle(400);
		expect(cardTitles()).not.toContain(FIRST.title);
		expect(cardTitles()).toHaveLength(WIRE.length - 1);

		serve([{ ...ARTICLE, isRead: true }, ...WIRE.slice(1)]);
		recover();
		await expect.poll(cardTitles).toContain(FIRST.title);
		expect(mark().query()).toBeNull();
	});

	it.each(["the reader's button", "reading it in the reader"])(
		"stops saying a row is unread after %s marked it",
		async (how) => {
			vi.mocked(updateFeedReadStatusClient).mockRejectedValueOnce(
				new Error("offline"),
			);
			await desk();
			await mark().click();
			window.dispatchEvent(new Event("pagehide"));
			await expect.element(page.getByRole("alert")).toBeInTheDocument();
			await settle(600);

			await page.getByRole("button", { name: `Open ${FIRST.title}` }).click();
			const ctx = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
			if (how === "the reader's button") {
				const item = ctx?.items?.[0];
				if (item) await ctx?.onMarkAsRead?.(item);
			} else {
				ctx?.onArticlesRead?.(["article-1"]);
			}

			await expect.poll(() => page.getByRole("alert").query()).toBeNull();
		},
	);

	it("stops saying a row is unread once the reader has found its ID and read it", async () => {
		serve(WIRE);
		vi.mocked(updateFeedReadStatusClient).mockRejectedValueOnce(
			new Error("offline"),
		);
		await desk();
		await mark().click();
		window.dispatchEvent(new Event("pagehide"));
		await expect.element(page.getByRole("alert")).toBeInTheDocument();
		await settle(600);

		await page.getByRole("button", { name: `Open ${FIRST.title}` }).click();
		const ctx = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		ctx?.onArticleIdResolved?.(FIRST.normalizedUrl, "article-1");
		ctx?.onArticlesRead?.(["article-1"]);

		await expect.poll(() => page.getByRole("alert").query()).toBeNull();
	});

	it("takes Undo away once a hidden tab has sent the mark", async () => {
		await desk();
		await mark().click();
		await expect
			.element(page.getByRole("button", { name: "Undo" }))
			.toBeInTheDocument();

		const state = vi
			.spyOn(document, "visibilityState", "get")
			.mockReturnValue("hidden");
		document.dispatchEvent(new Event("visibilitychange"));
		state.mockRestore();

		expect(updateFeedReadStatusClient).toHaveBeenCalledWith(
			FIRST.normalizedUrl,
			{ keepalive: true },
		);
		await expect
			.poll(() => page.getByRole("button", { name: "Undo" }).query())
			.toBeNull();
	});

	it("lets the keyboard go before the Filter panel closes", async () => {
		await page.viewport(393, 852);
		await renderPage();
		await settle(400);
		await page.getByRole("button", { name: "Filter" }).click();
		const panel = page.getByRole("dialog", { name: "Filter" });
		const field = panel
			.getByRole("textbox", { name: "Hide a source" })
			.element() as HTMLInputElement;
		field.focus();

		(
			panel
				.getByRole("button", { name: "Show articles" })
				.element() as HTMLElement
		).click();
		await settle(100);

		expect(document.activeElement).not.toBe(field);
		expect(field.readOnly).toBe(true);
		expect(panel.query()).not.toBeNull();
		await expect.element(panel).not.toBeInTheDocument();
	});

	it("centres the screen's name on the desk's filters", async () => {
		await desk();
		const middle = (el: Element) => {
			const box = el.getBoundingClientRect();
			return box.top + box.height / 2;
		};
		const name = page.getByRole("heading", { level: 1 }).element();

		for (const control of [
			page.getByRole("group", { name: "Show" }).element(),
			page.getByRole("combobox", { name: "Hide a source" }).element(),
		]) {
			expect(Math.abs(middle(control) - middle(name))).toBeLessThanOrEqual(2);
		}
	});
});
