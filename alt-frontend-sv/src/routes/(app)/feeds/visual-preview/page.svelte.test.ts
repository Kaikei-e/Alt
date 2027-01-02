/**
 * `/feeds/visual-preview` across a rotation and reader overlay integration.
 */
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { ReaderOverlayRouteState } from "#lib/reader/types.js";

let currentPageState = $state<{ reader?: ReaderOverlayRouteState }>({});
let currentPageURL = $state(new URL("http://localhost/feeds/visual-preview"));

const mockPushState = vi.fn(
	(url: string | URL, state: { reader?: ReaderOverlayRouteState }) => {
		currentPageState = state;
		if (url) {
			currentPageURL = new URL(String(url), "http://localhost");
		}
	},
);
const mockReplaceState = vi.fn(
	(url: string | URL, state: { reader?: ReaderOverlayRouteState }) => {
		currentPageState = state;
		if (url) {
			currentPageURL = new URL(String(url), "http://localhost");
		}
	},
);

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
	afterNavigate: vi.fn(),
	beforeNavigate: vi.fn(),
	snapshot: vi.fn(),
	pushState: (url: string | URL, state: { reader?: ReaderOverlayRouteState }) =>
		mockPushState(url, state),
	replaceState: (
		url: string | URL,
		state: { reader?: ReaderOverlayRouteState },
	) => mockReplaceState(url, state),
}));

vi.mock("$app/state", () => ({
	page: {
		data: {},
		get state() {
			return currentPageState;
		},
		get url() {
			return currentPageURL;
		},
		get params() {
			return {};
		},
	},
}));

vi.mock("#lib/api/client/feeds.js", { spy: true });
vi.mock("#lib/api/client/articles.js", { spy: true });
vi.mock("#lib/api/client/knowledge_home.js", { spy: true });
vi.mock("#lib/connect/reading.js", { spy: true });
vi.mock("#lib/connect/transport-client.js", { spy: true });

// The tiles resolve OG images through a shared resolver that would otherwise
// fire a Connect-RPC at whatever is listening on the dev server.
vi.mock("#lib/utils/ogImageResolver.js", () => ({
	ogImageResolver: () => ({ resolve: () => Promise.resolve(null) }),
}));

import {
	batchPrefetchImagesClient,
	getFeedContentOnTheFlyClient,
} from "#lib/api/client/articles.js";
import {
	getAllFeedsWithCursorClient,
	getFeedsWithCursorClient,
	listSubscriptionsClient,
	updateFeedReadStatusClient,
} from "#lib/api/client/feeds.js";
import { trackHomeActionClient } from "#lib/api/client/knowledge_home.js";
import {
	getReadTodayQueue,
	recordReadingEvents,
} from "#lib/connect/reading.js";
import { createClientTransport } from "#lib/connect/transport-client.js";
import { MARK_AS_READ_FAILED_MESSAGE } from "#lib/feeds/mark-as-read-feedback.js";
import ArticleReaderOverlay from "#lib/reader/ArticleReaderOverlay.svelte";
import { resetReaderOverlaySessions } from "#lib/reader/reader-overlay.svelte.js";
import {
	flushReadingEvents,
	ReadingSurface,
} from "#lib/reading/instrumentation.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import { articlePrefetcher } from "#lib/utils/articlePrefetcher.js";
import { createRenderFeed } from "../../../../../tests/fixtures/feeds";
import Page from "./+page.svelte";
import "../../../layout.css";

const PORTRAIT = { width: 820, height: 1180 };
const LANDSCAPE = { width: 1180, height: 820 };

const GALLERY_ARTICLE_UUID = "01938e82-7c00-7a7b-9b10-000000000111";

const FEEDS: RenderFeed[] = Array.from({ length: 6 }, (_, i) =>
	createRenderFeed(`feed-${i + 1}`, `https://example.com/feed-${i + 1}`),
);

/** The tile the mark-as-read cases act on. */
const FIRST = FEEDS[0] as RenderFeed;

async function settle(ms = 250) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

function gridRoot(): HTMLElement | null {
	return document.querySelector<HTMLElement>(".wire-container");
}

function cardLabels(): string[] {
	const grid = gridRoot()?.querySelector('[data-testid="gallery-grid"]');
	if (!grid) return [];
	return Array.from(grid.children).map(
		(child) =>
			child.querySelector("[aria-label]")?.getAttribute("aria-label") ?? "",
	);
}

const openLabel = (feed: RenderFeed) => `Open ${feed.title}`;

function feedFetches(): number {
	return vi.mocked(getAllFeedsWithCursorClient).mock.calls.length;
}

describe("Visual Preview page continuity across a rotation", () => {
	let backSpy: ReturnType<typeof vi.spyOn>;

	beforeEach(async () => {
		resetReaderOverlaySessions();
		readTodayQueue.reset();
		vi.mocked(getReadTodayQueue).mockReset();
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 0,
		});
		currentPageState = {};
		currentPageURL = new URL("http://localhost/feeds/visual-preview");
		mockPushState.mockClear();
		mockReplaceState.mockClear();

		backSpy = vi.spyOn(history, "back").mockImplementation(() => {
			currentPageState = {};
			currentPageURL = new URL("http://localhost/feeds/visual-preview");
		});

		vi.mocked(recordReadingEvents).mockResolvedValue({
			accepted: 0,
			duplicates: 0,
			readArticleIds: [],
		});
		await flushReadingEvents();
		vi.mocked(recordReadingEvents).mockReset();
		vi.mocked(recordReadingEvents).mockResolvedValue({
			accepted: 1,
			duplicates: 0,
			readArticleIds: [],
		});
		vi.mocked(getAllFeedsWithCursorClient).mockReset();
		vi.mocked(getAllFeedsWithCursorClient).mockResolvedValue({
			data: FEEDS,
			next_cursor: undefined,
			has_more: false,
		} as unknown as Awaited<ReturnType<typeof getAllFeedsWithCursorClient>>);

		vi.mocked(getFeedsWithCursorClient).mockReset();
		vi.mocked(getFeedsWithCursorClient).mockResolvedValue({
			data: FEEDS,
			next_cursor: undefined,
			has_more: false,
		} as unknown as Awaited<ReturnType<typeof getFeedsWithCursorClient>>);

		vi.mocked(listSubscriptionsClient).mockReset();
		vi.mocked(listSubscriptionsClient).mockResolvedValue([]);

		vi.mocked(batchPrefetchImagesClient).mockReset();
		vi.mocked(batchPrefetchImagesClient).mockResolvedValue([]);

		vi.mocked(getFeedContentOnTheFlyClient).mockReset();
		vi.mocked(getFeedContentOnTheFlyClient).mockResolvedValue({
			content: "<p>Gallery article body</p>",
			article_id: GALLERY_ARTICLE_UUID,
			og_image_url: "",
			og_image_proxy_url: "",
		});

		vi.mocked(updateFeedReadStatusClient).mockReset();
		vi.mocked(updateFeedReadStatusClient).mockResolvedValue(
			undefined as unknown as Awaited<
				ReturnType<typeof updateFeedReadStatusClient>
			>,
		);

		vi.mocked(trackHomeActionClient).mockReset();
		vi.mocked(trackHomeActionClient).mockResolvedValue(undefined);
		vi.mocked(createClientTransport).mockReturnValue(
			{} as ReturnType<typeof createClientTransport>,
		);

		return () => {
			backSpy.mockRestore();
		};
	});

	it("opens the reader overlay via shallow routing without marking read on open", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await render(ArticleReaderOverlay);
		await settle(400);

		await page.getByRole("button", { name: openLabel(FIRST) }).click();

		await expect.element(page.getByTestId("reader-overlay")).toBeVisible();
		expect(mockPushState).toHaveBeenCalledTimes(1);
		await vi.waitFor(() =>
			expect(currentPageURL.pathname).toBe(`/articles/${GALLERY_ARTICLE_UUID}`),
		);
		expect(trackHomeActionClient).not.toHaveBeenCalled();
		expect(updateFeedReadStatusClient).not.toHaveBeenCalled();
	});

	it("keeps an article the reader marked read out of the grid after a rotation", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await render(ArticleReaderOverlay);
		await settle(400);

		expect(cardLabels()).toHaveLength(FEEDS.length);

		// Open the first tile and mark it read inside the overlay.
		await page.getByRole("button", { name: openLabel(FIRST) }).click();
		await page.getByRole("button", { name: "Mark as Read" }).click();
		await settle(400);

		expect(cardLabels()).not.toContain(openLabel(FIRST));
		const afterRead = cardLabels().length;

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(400);

		expect(cardLabels()).not.toContain(openLabel(FIRST));
		expect(cardLabels()).toHaveLength(afterRead);

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle(400);

		expect(cardLabels()).not.toContain(openLabel(FIRST));
		expect(cardLabels()).toHaveLength(afterRead);
	});

	it("keeps the same grid element across a 1180 -> 820 -> 1180 round trip", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await settle(400);

		const before = gridRoot();
		expect(before).not.toBeNull();
		(before as HTMLElement).dataset.identityProbe = "landscape";

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle(400);
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(400);

		const after = gridRoot();
		expect(after).toBe(before);
		expect(after?.dataset.identityProbe).toBe("landscape");
	});

	it("does not re-fetch the wire, or lose cards, when the tablet is rotated", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		const fetchesBefore = feedFetches();
		const cardsBefore = cardLabels().length;
		expect(cardsBefore).toBe(FEEDS.length);

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(400);

		expect(cardLabels()).toHaveLength(cardsBefore);
		expect(feedFetches()).toBe(fetchesBefore);

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle(400);

		expect(cardLabels()).toHaveLength(cardsBefore);
		expect(feedFetches()).toBe(fetchesBefore);
	});

	it("surfaces an error toast and keeps the card when overlay mark-as-read fails", async () => {
		vi.mocked(updateFeedReadStatusClient).mockRejectedValueOnce(
			new Error("Network error"),
		);

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await render(ArticleReaderOverlay);
		await settle(400);

		expect(cardLabels()).toContain(openLabel(FIRST));

		await page.getByRole("button", { name: openLabel(FIRST) }).click();
		await page.getByRole("button", { name: "Mark as Read" }).click();
		await settle(250);

		const toastMessage = document.querySelector("[role='alert'] .a-toast span");
		expect(toastMessage?.textContent?.trim()).toBe(MARK_AS_READ_FAILED_MESSAGE);
		expect(cardLabels()).toContain(openLabel(FIRST));
	});

	it("enqueues one gallery surface_viewed event on mount", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(100);

		expect(recordReadingEvents).not.toHaveBeenCalled();

		await flushReadingEvents();

		expect(recordReadingEvents).toHaveBeenCalledTimes(1);
		const events = vi.mocked(recordReadingEvents).mock.calls[0]?.[1] ?? [];
		const surfaceViews = events.filter(
			(e) => e.event?.case === "surfaceViewed",
		);
		expect(surfaceViews).toHaveLength(1);
		expect(surfaceViews[0]?.event?.value).toEqual(
			expect.objectContaining({ surface: ReadingSurface.GALLERY }),
		);
	});

	it("hides queued articles from the Gallery only in the unread view without marking them read and restores them when unqueued", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValueOnce({
			items: [
				{
					articleId: FIRST.articleId ?? "art-1",
					title: FIRST.title,
					url: FIRST.normalizedUrl,
					sourceName: "Source",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 3600_000),
				},
			],
			cap: 7,
			readCountSince: 0,
		});

		await page.viewport(1024, 800);
		await render(Page);
		await settle(400);

		// Default (all feeds, unreadOnly=false) keeps queued articles visible
		expect(cardLabels()).toContain(openLabel(FIRST));
		expect(cardLabels()).toHaveLength(FEEDS.length);

		// Switching to Unread Only hides queued articles without marking them read
		await page.getByRole("button", { name: "Unread", exact: true }).click();
		await settle(400);

		expect(cardLabels()).not.toContain(openLabel(FIRST));
		expect(cardLabels()).toHaveLength(FEEDS.length - 1);
		expect(updateFeedReadStatusClient).not.toHaveBeenCalled();

		// When the item is removed/expired and the queue refreshes, it shows up again
		vi.mocked(getReadTodayQueue).mockResolvedValueOnce({
			items: [],
			cap: 7,
			readCountSince: 0,
		});
		await readTodayQueue.refresh();
		await settle(100);

		expect(cardLabels()).toContain(openLabel(FIRST));
		expect(cardLabels()).toHaveLength(FEEDS.length);
	});

	it("marks a gallery tile as read when closing the reader overlay flushes readArticleIds", async () => {
		vi.mocked(recordReadingEvents).mockResolvedValueOnce({
			accepted: 1,
			duplicates: 0,
			readArticleIds: [GALLERY_ARTICLE_UUID],
		});

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await render(ArticleReaderOverlay);
		await settle(400);

		const tile = page.getByRole("button", { name: openLabel(FIRST) });
		await expect.element(tile).toHaveAttribute("data-read", "false");

		await tile.click();
		await expect.element(page.getByTestId("reader-overlay")).toBeVisible();
		await expect
			.element(page.getByText("Gallery article body"))
			.toBeInTheDocument();

		await page.getByTestId("reader-overlay-close").click();

		await vi.waitFor(() =>
			expect(tile.element().getAttribute("data-read")).toBe("true"),
		);
	});

	const left = (el: Element | null | undefined) =>
		el?.getBoundingClientRect().left;

	it("is called Gallery at both widths, with the tiles under the name's edge", async () => {
		for (const size of [PORTRAIT, LANDSCAPE]) {
			await page.viewport(size.width, size.height);
			const view = await render(Page);
			await settle(400);

			const heading = page.getByRole("heading", { level: 1, name: "Gallery" });
			await expect.element(heading).toBeInTheDocument();
			expect(document.title).toBe("Gallery - Alt");
			const tile = page.getByTestId("gallery-grid").element().firstElementChild;
			expect(left(tile)).toBe(left(heading.element()));
			const rule = heading.element().closest("header")?.getBoundingClientRect();
			expect(tile?.getBoundingClientRect().top).toBeGreaterThan(
				rule?.bottom ?? 0,
			);
			// The desk's margin comes from the app layout, which is not rendered here.
			if (size === PORTRAIT) expect(left(tile)).toBeGreaterThan(0);
			await view.unmount();
		}
	});

	it("filters from one Filter panel on a phone", async () => {
		await page.viewport(393, 852);
		await render(Page);
		await settle(400);

		await page.getByRole("button", { name: "Filter" }).click();

		await expect
			.element(page.getByRole("dialog", { name: "Filter" }))
			.toBeInTheDocument();
	});

	it("says which source a phone is hiding", async () => {
		vi.mocked(listSubscriptionsClient).mockResolvedValue([
			{
				id: "sub-1",
				url: "https://feeds.wire-digest.example/rss",
				title: "Wire Digest",
				isSubscribed: true,
				createdAt: "2026-01-01T00:00:00Z",
			},
		]);
		await page.viewport(393, 852);
		await render(Page);
		await settle(400);

		await page.getByRole("button", { name: "Filter" }).click();
		await page.getByRole("button", { name: /wire-digest\.example/ }).click();
		await page.getByRole("button", { name: "Show articles" }).click();

		await expect
			.element(page.getByTestId("exclude-chip-active"))
			.toMatchTextContent("Hiding wire-digest.example");
	});

	it("lines a failed page up with the heading", async () => {
		await page.viewport(393, 852);
		vi.mocked(getAllFeedsWithCursorClient).mockRejectedValue(new Error("boom"));
		await render(Page);

		const failure = page.getByRole("alert");
		await expect.element(failure).toBeInTheDocument();
		expect(left(failure.element())).toBe(
			left(page.getByRole("heading", { level: 1 }).element()),
		);
	});

	it("removes a prefetched card with no initial articleId under Unread Only when Next + close flushes readArticleIds", async () => {
		const UUID_1 = "01938e82-7c00-7a7b-9b10-000000000201";
		const UUID_2 = "01938e82-7c00-7a7b-9b10-000000000202";
		const unreadFeeds: RenderFeed[] = [
			{
				...createRenderFeed("u-1", "https://example.com/u-1"),
				title: "Unread Card One",
				articleId: UUID_1,
				isRead: false,
			},
			{
				...createRenderFeed("u-2", "https://example.com/u-2"),
				title: "Unread Prefetched Two",
				articleId: undefined,
				isRead: false,
			},
			{
				...createRenderFeed("u-3", "https://example.com/u-3"),
				title: "Unread Card Three",
				articleId: undefined,
				isRead: false,
			},
		];

		vi.mocked(getAllFeedsWithCursorClient).mockResolvedValue({
			data: [
				{
					...createRenderFeed("r-1", "https://example.com/r-1"),
					title: "Already Read Card",
					articleId: "01938e82-7c00-7a7b-9b10-000000000299",
					isRead: true,
				},
				...unreadFeeds,
			],
			next_cursor: undefined,
			has_more: false,
		} as unknown as Awaited<ReturnType<typeof getAllFeedsWithCursorClient>>);

		vi.mocked(getFeedsWithCursorClient).mockResolvedValue({
			data: unreadFeeds,
			next_cursor: undefined,
			has_more: false,
		} as unknown as Awaited<ReturnType<typeof getFeedsWithCursorClient>>);

		vi.mocked(getFeedContentOnTheFlyClient).mockImplementation(async (url) => {
			if (url === "https://example.com/u-2") {
				return {
					content: "<p>Prefetched second body</p>",
					article_id: UUID_2,
					og_image_url: "",
					og_image_proxy_url: "",
				};
			}
			return {
				content: "<p>First body</p>",
				article_id: UUID_1,
				og_image_url: "",
				og_image_proxy_url: "",
			};
		});

		vi.mocked(recordReadingEvents).mockImplementation(async (_t, events) => {
			const readIds = events
				.filter((e) => e.event?.case === "sessionEnded")
				.map((e) =>
					e.event?.case === "sessionEnded" ? e.event.value.articleId : "",
				)
				.filter((id): id is string => Boolean(id));
			return {
				accepted: events.length,
				duplicates: 0,
				readArticleIds: readIds,
			};
		});

		await page.viewport(1280, 800);
		await render(Page);
		await render(ArticleReaderOverlay);
		await settle(300);

		await page.getByRole("button", { name: "Unread", exact: true }).click();
		await settle(300);

		expect(cardLabels()).toEqual([
			"Open Unread Card One",
			"Open Unread Prefetched Two",
			"Open Unread Card Three",
		]);

		// Simulate articlePrefetcher populating Card 2's cache before Next navigation
		articlePrefetcher.seedCache(
			"https://example.com/u-2",
			"<p>Prefetched second body</p>",
			UUID_2,
			null,
		);

		await page.getByRole("button", { name: "Open Unread Card One" }).click();
		await expect.element(page.getByText("First body")).toBeInTheDocument();

		await page.getByTestId("reader-next-button").click();
		await expect
			.element(page.getByText("Prefetched second body"))
			.toBeInTheDocument();

		await page.getByTestId("reader-overlay-close").click();

		await vi.waitFor(() => {
			expect(cardLabels()).toEqual(["Open Unread Card Three"]);
		});
	});

	it("discards a slow initial GetAllFeeds response that arrives after switching to Unread Only", async () => {
		const allFeedsDeferred =
			Promise.withResolvers<
				Awaited<ReturnType<typeof getAllFeedsWithCursorClient>>
			>();
		vi.mocked(getAllFeedsWithCursorClient).mockImplementationOnce(
			() => allFeedsDeferred.promise,
		);

		const unreadOnlyFeeds = [
			{
				...createRenderFeed("u-race-1", "https://example.com/u-race-1"),
				title: "Fresh Unread",
				isRead: false,
			},
		];
		vi.mocked(getFeedsWithCursorClient).mockResolvedValue({
			data: unreadOnlyFeeds,
			next_cursor: undefined,
			has_more: false,
		} as unknown as Awaited<ReturnType<typeof getFeedsWithCursorClient>>);

		await page.viewport(1280, 800);
		await render(Page);
		await settle(100);

		await page.getByRole("button", { name: "Unread", exact: true }).click();
		await vi.waitFor(() => {
			expect(cardLabels()).toEqual(["Open Fresh Unread"]);
		});

		allFeedsDeferred.resolve({
			data: [
				{
					...createRenderFeed("r-race-1", "https://example.com/r-race-1"),
					title: "Stale Read Card",
					isRead: true,
				},
			],
			next_cursor: null,
			has_more: false,
		});
		await settle(250);

		expect(cardLabels()).toEqual(["Open Fresh Unread"]);
	});

	describe("marking an article read from the reader", () => {
		const feed = (n: number) => FEEDS[n - 1] as RenderFeed;
		const markButton = page.getByTestId("reader-mark-read-button");
		const nextButton = page.getByTestId("reader-next-button");
		const previousButton = page.getByTestId("reader-prev-button");
		const pause = (ms: number) =>
			new Promise((resolve) => setTimeout(resolve, ms));

		async function openArticle(n: number) {
			await page.viewport(PORTRAIT.width, PORTRAIT.height);
			await render(Page);
			await render(ArticleReaderOverlay);
			await settle(400);
			await page
				.getByRole("button", { name: openLabel(feed(n)), exact: true })
				.click();
			await expectOpen(n);
		}

		async function expectOpen(n: number) {
			await expect
				.element(page.getByRole("dialog"))
				.toHaveAttribute("aria-label", feed(n).title);
		}

		function holdNextRead() {
			let release: () => void = () => {};
			vi.mocked(updateFeedReadStatusClient).mockImplementationOnce(
				() =>
					new Promise((resolve) => {
						release = () => resolve(undefined as never);
					}),
			);
			return () => release();
		}

		const readUrls = () =>
			vi.mocked(updateFeedReadStatusClient).mock.calls.map(([url]) => url);

		it("stays on the article the reader moved to while the read was being saved", async () => {
			const finishRead = holdNextRead();
			await openArticle(1);

			await markButton.click();
			await nextButton.click();
			await nextButton.click();
			await expectOpen(3);
			finishRead();
			await settle();

			await expectOpen(3);
			await previousButton.click();
			await expectOpen(2);
			await expect.element(previousButton).toBeDisabled();
		});

		it("stays open when the last article's read is saved after moving back", async () => {
			const finishRead = holdNextRead();
			await openArticle(6);

			await markButton.click();
			await previousButton.click();
			await expectOpen(5);
			finishRead();
			await settle();

			await expectOpen(5);
			await expect.element(nextButton).toBeDisabled();
		});

		it("offers no next article once the list has none left", async () => {
			await openArticle(5);

			await markButton.click();

			await expectOpen(6);
			await expect.element(nextButton).toBeDisabled();
		});

		it("does not read the next article on a double press", async () => {
			await openArticle(1);

			await markButton.click();
			await expectOpen(2);
			// Straight away: on a busy machine a located click comes after the guard has passed.
			(markButton.element() as HTMLElement).click();
			await settle();

			expect(readUrls()).toEqual([feed(1).normalizedUrl]);
			await expectOpen(2);
		});

		it("reads each article when presses follow at an ordinary pace", async () => {
			await openArticle(1);

			for (const n of [1, 2, 3]) {
				await expectOpen(n);
				await markButton.click();
				await pause(600);
			}

			expect(readUrls()).toEqual([1, 2, 3].map((n) => feed(n).normalizedUrl));
			await expectOpen(4);
		});

		it("takes a press at once after the reader moves on by hand", async () => {
			await openArticle(1);

			await markButton.click();
			await expectOpen(2);
			await nextButton.click();
			await markButton.click();

			await expectOpen(4);
			expect(readUrls()).toEqual([1, 3].map((n) => feed(n).normalizedUrl));
		});
	});
});
