import { tick } from "svelte";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { ReaderOverlayRouteState } from "#lib/reader/types.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import { assertDefined } from "#lib/test-utils/assert.js";
import "../../../../../routes/layout.css";

let currentPageState = $state<{ reader?: ReaderOverlayRouteState }>({});
let currentPageURL = $state(
	new URL("http://localhost/feeds/swipe/visual-preview"),
);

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
	beforeNavigate: vi.fn(),
	pushState: (url: string | URL, state: { reader?: ReaderOverlayRouteState }) =>
		mockPushState(url, state),
	replaceState: (
		url: string | URL,
		state: { reader?: ReaderOverlayRouteState },
	) => mockReplaceState(url, state),
}));

vi.mock("$app/state", () => ({
	page: {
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

const {
	batchPrefetchImagesClientMock,
	getFeedContentOnTheFlyClientMock,
	getFeedsWithCursorClientMock,
	getReadFeedsWithCursorClientMock,
	listSubscriptionsClientMock,
	updateFeedReadStatusClientMock,
	articlePrefetcherMock,
} = vi.hoisted(() => ({
	batchPrefetchImagesClientMock: vi.fn(),
	getFeedContentOnTheFlyClientMock: vi.fn(),
	getFeedsWithCursorClientMock: vi.fn(),
	getReadFeedsWithCursorClientMock: vi.fn(),
	listSubscriptionsClientMock: vi.fn(),
	updateFeedReadStatusClientMock: vi.fn(),
	articlePrefetcherMock: {
		triggerPrefetch: vi.fn(),
		setOnOgImageFetched: vi.fn(),
		setOnArticleIdCached: vi.fn(),
		getCachedOgImage: vi.fn<() => string | null>(() => null),
		settledOgImage: vi.fn<() => Promise<string | null>>(async () => null),
		getCachedContent: vi.fn<() => string | null>(() => null),
		getCachedArticleId: vi.fn<() => string | null>(() => null),
		ensureContent: vi.fn(() => Promise.resolve("<p>Body</p>")),
		seedCache: vi.fn(),
		markAsDismissed: vi.fn(),
	},
}));

vi.mock("#lib/api/client/index.js", () => ({
	batchPrefetchImagesClient: batchPrefetchImagesClientMock,
	getFeedContentOnTheFlyClient: getFeedContentOnTheFlyClientMock,
	getFeedsWithCursorClient: getFeedsWithCursorClientMock,
	getReadFeedsWithCursorClient: getReadFeedsWithCursorClientMock,
	listSubscriptionsClient: listSubscriptionsClientMock,
	updateFeedReadStatusClient: updateFeedReadStatusClientMock,
}));

vi.mock("#lib/api/client/articles.js", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		getFeedContentOnTheFlyClient: getFeedContentOnTheFlyClientMock,
		getArticleSourceURLClient: vi
			.fn()
			.mockResolvedValue({ url: "", title: "" }),
	};
});

vi.mock("#lib/api/client/knowledge_home.js", () => ({
	trackHomeActionClient: vi.fn(() => Promise.resolve()),
}));

vi.mock("#lib/connect/reading.js", { spy: true });
vi.mock("#lib/connect/transport-client.js", { spy: true });

vi.mock("#lib/utils/articlePrefetcher.js", () => ({
	articlePrefetcher: articlePrefetcherMock,
}));

vi.mock("#lib/utils/ogImageResolver.js", () => ({
	ogImageResolver: () => ({ resolve: () => Promise.resolve(null) }),
}));

import { trackHomeActionClient } from "#lib/api/client/knowledge_home.js";
import {
	getReadTodayQueue,
	QueueArticleOutcome,
	queueArticle,
	recordReadingEvents,
	unqueueArticle,
} from "#lib/connect/reading.js";
import { createClientTransport } from "#lib/connect/transport-client.js";
import ArticleReaderOverlay from "#lib/reader/ArticleReaderOverlay.svelte";
import {
	getReaderOverlaySession,
	resetReaderOverlaySessions,
} from "#lib/reader/reader-overlay.svelte.js";
import { flushReadingEvents } from "#lib/reading/instrumentation.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import SwipeFeedScreen from "./SwipeFeedScreen.svelte";

function makeFeed(overrides: Partial<RenderFeed> = {}): RenderFeed {
	return {
		id: "feed-1",
		feedId: "source-1",
		articleId: "art-1",
		title: "Distributed Systems Dispatch",
		description: "Consensus and replication notes",
		link: "https://example.com/dispatch-1",
		normalizedUrl: "https://example.com/dispatch-1",
		published: "2026-04-01T12:00:00Z",
		created_at: "2026-04-01T12:00:00Z",
		author: "Alice",
		mergedTagsLabel: "distributed-systems",
		excerpt: "Consensus and replication notes",
		isRead: false,
		...overrides,
	} as RenderFeed;
}

async function settle(ms = 200) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

let lastPressAt = 0;

/** A second press within 500 ms of the first is dropped, so a test that means two presses waits. */
async function press(button: "pass" | "queue") {
	await settle(Math.max(0, lastPressAt + 520 - performance.now()));
	await page.getByTestId(`swipe-${button}-button`).click();
	lastPressAt = performance.now();
}

const frontTitle = () =>
	document
		.querySelector(
			'[data-testid="visual-preview-card"]:not([inert]) .card-title',
		)
		?.textContent?.trim();

/** Puts a finger on whatever is under the middle of the pile, drags it sideways and lifts it. */
async function flick(direction: "left" | "right") {
	const pile = assertDefined(document.querySelector(".card-container"));
	const box = pile.getBoundingClientRect();
	const clientX = box.x + box.width / 2;
	const clientY = box.y + box.height / 2;
	const touched = assertDefined(document.elementFromPoint(clientX, clientY));
	const send = (type: string, x: number) =>
		touched.dispatchEvent(
			new PointerEvent(type, {
				bubbles: true,
				pointerId: 7,
				clientX: x,
				clientY,
			}),
		);
	const end = clientX + (direction === "left" ? -120 : 120);
	send("pointerdown", clientX);
	send("pointermove", end);
	send("pointerup", end);
	await tick();
}

function makeFeeds(count: number): RenderFeed[] {
	return Array.from({ length: count }, (_, i) =>
		makeFeed({
			id: `feed-${i + 1}`,
			articleId: `art-${i + 1}`,
			title: `Card ${i + 1}`,
			link: `https://example.com/dispatch-${i + 1}`,
			normalizedUrl: `https://example.com/dispatch-${i + 1}`,
		}),
	);
}

describe("SwipeFeedScreen", () => {
	let backSpy: ReturnType<typeof vi.spyOn>;

	beforeEach(async () => {
		resetReaderOverlaySessions();
		readTodayQueue.reset();
		currentPageState = {};
		currentPageURL = new URL("http://localhost/feeds/swipe/visual-preview");
		mockPushState.mockClear();
		mockReplaceState.mockClear();
		backSpy = vi.spyOn(history, "back").mockImplementation(() => {
			currentPageState = {};
			currentPageURL = new URL("http://localhost/feeds/swipe/visual-preview");
		});

		vi.mocked(getReadTodayQueue).mockReset();
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 0,
		});
		vi.mocked(queueArticle).mockReset();
		vi.mocked(queueArticle).mockResolvedValue({
			outcome: QueueArticleOutcome.QUEUED,
			items: [],
			cap: 7,
		});
		vi.mocked(unqueueArticle).mockReset();
		vi.mocked(unqueueArticle).mockResolvedValue(undefined);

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

		batchPrefetchImagesClientMock.mockReset();
		batchPrefetchImagesClientMock.mockResolvedValue([]);

		getFeedContentOnTheFlyClientMock.mockReset();
		getFeedContentOnTheFlyClientMock.mockResolvedValue({
			content: "<p>Full article content</p>",
			article_id: "art-1",
			og_image_url: "",
			og_image_proxy_url: "",
		});

		getFeedsWithCursorClientMock.mockReset();
		getFeedsWithCursorClientMock.mockResolvedValue({
			data: [makeFeed()],
			next_cursor: null,
			has_more: false,
		});

		getReadFeedsWithCursorClientMock.mockReset();
		getReadFeedsWithCursorClientMock.mockResolvedValue({
			data: [],
			next_cursor: null,
			has_more: false,
		});

		listSubscriptionsClientMock.mockReset();
		listSubscriptionsClientMock.mockResolvedValue([]);

		updateFeedReadStatusClientMock.mockReset();
		updateFeedReadStatusClientMock.mockResolvedValue(undefined);

		vi.mocked(trackHomeActionClient).mockClear();
		vi.mocked(createClientTransport).mockReturnValue(
			{} as ReturnType<typeof createClientTransport>,
		);

		for (const fn of Object.values(articlePrefetcherMock)) {
			fn.mockClear();
		}
		articlePrefetcherMock.getCachedOgImage.mockReturnValue(null);
		articlePrefetcherMock.getCachedContent.mockReturnValue(null);
		articlePrefetcherMock.getCachedArticleId.mockReturnValue(null);
		articlePrefetcherMock.ensureContent.mockResolvedValue("<p>Body</p>");

		return () => {
			backSpy.mockRestore();
		};
	});

	it("clears initial loading state and renders Retry UI when initial feed load fails", async () => {
		getFeedsWithCursorClientMock.mockRejectedValueOnce(
			new Error("Upstream unavailable"),
		);

		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [],
			},
		});
		await settle(250);

		await expect
			.element(page.getByText("Could not load feeds."))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("What you sorted is kept."))
			.toBeInTheDocument();

		const retryBtn = page.getByRole("button", { name: "Retry" });
		await expect.element(retryBtn).toBeInTheDocument();

		await retryBtn.click();
		await settle(250);

		await expect
			.element(page.getByText("Distributed Systems Dispatch"))
			.toBeInTheDocument();
	});

	it("triggers visual-preview prefetchAhead=4 and batch image prefetch on articleId cache", async () => {
		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [makeFeed()],
				initialNextCursor: null,
				mode: "visual-preview",
			},
		});
		await settle(200);

		expect(articlePrefetcherMock.triggerPrefetch).toHaveBeenCalledWith(
			expect.any(Array),
			0,
			4,
		);
		expect(articlePrefetcherMock.setOnArticleIdCached).toHaveBeenCalledWith(
			expect.any(Function),
		);

		const onArticleIdCached = articlePrefetcherMock.setOnArticleIdCached.mock
			.calls[0]?.[0] as
			| ((feedUrl: string, articleId: string) => void)
			| undefined;
		onArticleIdCached?.("https://example.com/dispatch-1", "art-vp-1");
		await settle(100);

		expect(batchPrefetchImagesClientMock).toHaveBeenCalledWith(["art-vp-1"]);
	});

	it("opens the reader overlay on card tap without marking read and restores the same top card on close", async () => {
		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [
					makeFeed({ id: "feed-1", articleId: "art-1", title: "Top Card" }),
					makeFeed({
						id: "feed-2",
						articleId: "art-2",
						title: "Second Card",
						link: "https://example.com/dispatch-2",
						normalizedUrl: "https://example.com/dispatch-2",
					}),
				],
				initialNextCursor: null,
				mode: "visual-preview",
			},
		});
		await render(ArticleReaderOverlay);
		await settle(200);

		await page.getByText("Consensus and replication notes").click();

		await expect.element(page.getByTestId("reader-overlay")).toBeVisible();
		expect(currentPageURL.pathname).toBe("/articles/art-1");
		expect(updateFeedReadStatusClientMock).not.toHaveBeenCalled();
		expect(trackHomeActionClient).not.toHaveBeenCalled();

		await page.getByTestId("reader-overlay-close").click();

		await expect
			.element(page.getByTestId("reader-overlay"))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByRole("heading", { name: "Top Card" }))
			.toBeVisible();
	});

	it("renders Pass and Read today buttons under the card that mirror left/right swipes and support UNDO", async () => {
		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [
					makeFeed({ id: "feed-1", articleId: "art-1", title: "Card One" }),
					makeFeed({
						id: "feed-2",
						articleId: "art-2",
						title: "Card Two",
						link: "https://example.com/dispatch-2",
						normalizedUrl: "https://example.com/dispatch-2",
					}),
					makeFeed({
						id: "feed-3",
						articleId: "art-3",
						title: "Card Three",
						link: "https://example.com/dispatch-3",
						normalizedUrl: "https://example.com/dispatch-3",
					}),
				],
				initialNextCursor: null,
				mode: "visual-preview",
			},
		});
		await settle(200);

		const passBtn = page.getByRole("button", { name: "Pass" });
		const queueBtn = page.getByRole("button", { name: "Read today" });
		await expect.element(passBtn).toBeVisible();
		await expect.element(queueBtn).toBeVisible();
		await expect.element(queueBtn).not.toHaveAttribute("aria-disabled", "true");

		// Tap Read today on Card One (held in pending slot, not sent yet)
		await press("queue");
		await expect
			.element(page.getByRole("heading", { name: "Card Two" }))
			.toBeVisible();
		await expect
			.element(page.getByTestId("dispatch-counter"))
			.toHaveTextContent("1 swiped");
		expect(queueArticle).not.toHaveBeenCalled();
		expect(updateFeedReadStatusClientMock).not.toHaveBeenCalled();

		// Undo returns Card One
		await page.getByTestId("dispatch-undo").click();
		await expect
			.element(page.getByRole("heading", { name: "Card One" }))
			.toBeVisible();
		await expect
			.element(page.getByTestId("dispatch-counter"))
			.not.toBeInTheDocument();

		// Tap Read today on Card One, then Pass on Card Two -> flushes Card One as queue (no mark read)
		await press("queue");
		await press("pass");
		await expect
			.element(page.getByRole("heading", { name: "Card Three" }))
			.toBeVisible();
		await expect
			.element(page.getByTestId("dispatch-counter"))
			.toHaveTextContent("2 swiped");

		await vi.waitFor(() => expect(queueArticle).toHaveBeenCalledTimes(1));
		expect(queueArticle).toHaveBeenCalledWith(expect.anything(), {
			articleId: "art-1",
			surface: 2,
		});
		expect(updateFeedReadStatusClientMock).not.toHaveBeenCalled();

		// Pass Card Three (last card) -> flushes Card Two as pass and Card Three as pass
		await press("pass");
		await vi.waitFor(() =>
			expect(updateFeedReadStatusClientMock).toHaveBeenCalledTimes(2),
		);
	});

	it("offers Undo above the button just pressed and hands focus back to it", async () => {
		await render(SwipeFeedScreen, {
			props: { initialFeeds: makeFeeds(4), initialNextCursor: null },
		});
		await settle(200);
		const undo = page.getByTestId("dispatch-undo");
		await expect.element(undo).not.toBeInTheDocument();

		for (const kind of ["pass", "queue"] as const) {
			const button = page.getByTestId(`swipe-${kind}-button`);
			const before = button.element().getBoundingClientRect();
			await press(kind);
			await expect.element(undo).toBeVisible();

			const at = undo.element().getBoundingClientRect();
			const under = button.element().getBoundingClientRect();
			const middle = at.x + at.width / 2;
			expect(under.y).toBe(before.y);
			expect(middle).toBeGreaterThan(under.left);
			expect(middle).toBeLessThan(under.right);
			expect(under.top - at.bottom).toBeGreaterThanOrEqual(0);
			expect(under.top - at.bottom).toBeLessThanOrEqual(8);

			await undo.click();
			await expect.element(undo).not.toBeInTheDocument();
			await expect.element(button).toHaveFocus();
		}
	});

	it("can still take back a pass while a changed filter is reloading the pile", async () => {
		listSubscriptionsClientMock.mockResolvedValue([
			{ id: "link-1", url: "https://alpha.example/feed", title: "Alpha" },
		]);
		getFeedsWithCursorClientMock.mockReturnValue(new Promise(() => {}));
		await render(SwipeFeedScreen, {
			props: { initialFeeds: makeFeeds(6), initialNextCursor: null },
		});
		await settle(200);
		await press("pass");

		await page.getByTestId("swipe-filter-trigger").click();
		await page.getByTestId("exclude-source-item").click();
		await expect
			.element(page.getByRole("dialog", { name: "Filter" }))
			.not.toBeInTheDocument();
		await page.getByTestId("dispatch-undo").click();

		await expect
			.element(page.getByTestId("swipe-filter-trigger"))
			.toHaveFocus();
		expect(updateFeedReadStatusClientMock).not.toHaveBeenCalled();
	});

	const liveText = () =>
		document.querySelector('[aria-live="polite"].sr-only')?.textContent?.trim();

	function hideTab() {
		const spy = vi
			.spyOn(document, "visibilityState", "get")
			.mockReturnValue("hidden");
		document.dispatchEvent(new Event("visibilitychange"));
		spy.mockRestore();
	}

	it("does not say the pile is empty while a retry is on its way", async () => {
		getFeedsWithCursorClientMock.mockRejectedValueOnce(new Error("offline"));
		await render(SwipeFeedScreen, { props: { initialFeeds: [] } });
		getFeedsWithCursorClientMock.mockReturnValue(new Promise(() => {}));

		await page.getByRole("button", { name: "Retry" }).click();

		await expect.element(page.getByText("Loading feeds…")).toBeVisible();
		await expect
			.element(page.getByText("No more feeds."))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByTestId("swipe-filter-trigger"))
			.toHaveFocus();
	});

	it("does not say the pile is empty while the next page is on its way", async () => {
		getFeedsWithCursorClientMock.mockReturnValue(new Promise(() => {}));
		await render(SwipeFeedScreen, {
			props: { initialFeeds: makeFeeds(2), initialNextCursor: "c1" },
		});
		await settle(200);

		await press("pass");
		await press("pass");

		await expect.element(page.getByText("Loading feeds…")).toBeVisible();
		await expect
			.element(page.getByText("No more feeds."))
			.not.toBeInTheDocument();
	});

	it("keeps the controls clear of the home indicator when the phone is sideways", () => {
		const low = Array.from(document.styleSheets)
			.flatMap((sheet) => Array.from(sheet.cssRules))
			.filter((rule) => rule instanceof CSSMediaRule)
			.filter((rule) => rule.conditionText.includes("height < 500px"))
			.flatMap((rule) => Array.from(rule.cssRules))
			.filter((rule) => rule.cssText.startsWith(".swipe-foot"));

		expect(low.map((rule) => rule.cssText).join()).toContain(
			"safe-area-inset-bottom",
		);
	});

	it("does not add a pending article again once the reader has added it", async () => {
		await render(SwipeFeedScreen, {
			props: { initialFeeds: makeFeeds(3), initialNextCursor: null },
		});
		await settle(200);
		await press("queue");

		await readTodayQueue.queue({
			articleId: "art-1",
			surface: ReadingSurface.SWIPE,
		});
		hideTab();
		await settle(200);

		expect(queueArticle).toHaveBeenCalledTimes(1);
	});

	it("still marks a passed article read after the reader counted it", async () => {
		await render(SwipeFeedScreen, {
			props: { initialFeeds: makeFeeds(3), initialNextCursor: null },
		});
		await render(ArticleReaderOverlay);
		await settle(200);
		await press("pass");
		await page.getByText("Consensus and replication notes").click();
		await expect.element(page.getByTestId("reader-overlay")).toBeVisible();

		getReaderOverlaySession(
			currentPageState.reader?.sessionId,
		)?.onArticlesRead?.(["art-1"]);
		hideTab();

		// Marking read also clears the item on Home, which a reading event does not.
		await expect
			.poll(() => updateFeedReadStatusClientMock.mock.calls.length)
			.toBe(1);
	});

	it("says the article stays in Read today when Undo cannot bring its card back", async () => {
		await render(SwipeFeedScreen, {
			props: { initialFeeds: makeFeeds(3), initialNextCursor: null },
		});
		await settle(200);
		await press("queue");
		await readTodayQueue.queue({
			articleId: "art-1",
			surface: ReadingSurface.SWIPE,
		});

		await page.getByTestId("dispatch-undo").click();

		await expect.poll(liveText).toBe("It is already in Read today.");
		await expect.element(page.getByText("Card 2")).toBeVisible();
		await expect
			.element(page.getByText("Card 1", { exact: true }))
			.not.toBeInTheDocument();
	});

	it("says only that the action was cancelled when the card cannot come back", async () => {
		listSubscriptionsClientMock.mockResolvedValue([
			{ id: "link-1", url: "https://alpha.example/feed", title: "Alpha" },
		]);
		await render(SwipeFeedScreen, {
			props: { initialFeeds: makeFeeds(6), initialNextCursor: null },
		});
		await settle(200);
		await press("pass");
		getFeedsWithCursorClientMock.mockResolvedValue({
			data: [
				makeFeed({
					id: "other",
					title: "Other",
					link: "https://example.com/other",
					normalizedUrl: "https://example.com/other",
				}),
			],
			next_cursor: null,
			has_more: false,
		});
		await page.getByTestId("swipe-filter-trigger").click();
		await page.getByTestId("exclude-source-item").click();
		await expect.element(page.getByText("Other")).toBeInTheDocument();

		await page.getByTestId("dispatch-undo").click();

		await expect.poll(liveText).toBe("Marking it as read was cancelled.");
		expect(updateFeedReadStatusClientMock).not.toHaveBeenCalled();
	});

	it("says how much was read today only once the server has said so", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 18,
		});
		await render(SwipeFeedScreen, {
			props: { initialFeeds: makeFeeds(2), initialNextCursor: null },
		});

		await expect
			.element(page.getByTestId("swipe-read-today"))
			.toHaveTextContent("18 read today");
	});

	it("refuses Read today immediately when remainingSlots is 0 and displays cap notice", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: Array.from({ length: 7 }, (_, i) => ({
				articleId: `queued-${i}`,
				title: `Queued ${i}`,
				url: `https://example.com/queued-${i}`,
				sourceName: "Source",
				imageUrl: "",
				queuedAt: new Date(),
				expiresAt: new Date(Date.now() + 3600_000),
			})),
			cap: 7,
			readCountSince: 0,
		});

		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [
					makeFeed({
						id: "feed-1",
						articleId: "art-1",
						title: "Full Deck Card",
					}),
				],
				initialNextCursor: null,
				mode: "visual-preview",
			},
		});
		await settle(200);

		const queueBtn = page.getByTestId("swipe-queue-button");
		await expect.element(queueBtn).toHaveAttribute("aria-disabled", "true");
		expect(queueBtn.element().hasAttribute("disabled")).toBe(false);
		(queueBtn.element() as HTMLButtonElement).click();

		await expect
			.element(page.getByTestId("swipe-notice"))
			.toHaveTextContent("Read today is full (7). Read or remove one first.");
		await expect
			.element(page.getByRole("heading", { name: "Full Deck Card" }))
			.toBeVisible();
		expect(queueArticle).not.toHaveBeenCalled();
	});

	it("resolves articleId at flush time when missing and returns card to deck with notice on error or QUEUE_FULL", async () => {
		getFeedContentOnTheFlyClientMock.mockResolvedValueOnce({
			content: "<p>Resolved body</p>",
			article_id: "resolved-from-fetch",
			og_image_url: "",
			og_image_proxy_url: "",
		});
		vi.mocked(queueArticle).mockResolvedValueOnce({
			outcome: QueueArticleOutcome.QUEUE_FULL,
			items: [],
			cap: 7,
		});

		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [
					makeFeed({
						id: "feed-no-id",
						articleId: undefined,
						title: "Needs Resolution",
						link: "https://example.com/needs-id",
						normalizedUrl: "https://example.com/needs-id",
					}),
				],
				initialNextCursor: null,
				mode: "visual-preview",
			},
		});
		await settle(200);

		// Last card -> flushes immediately
		await page.getByRole("button", { name: "Read today" }).click();

		await vi.waitFor(() =>
			expect(getFeedContentOnTheFlyClientMock).toHaveBeenCalledWith(
				"https://example.com/needs-id",
			),
		);
		await vi.waitFor(() =>
			expect(queueArticle).toHaveBeenCalledWith(expect.anything(), {
				articleId: "resolved-from-fetch",
				surface: 2,
			}),
		);

		await expect
			.element(page.getByTestId("swipe-notice"))
			.toHaveTextContent("Read today is full (7). Read or remove one first.");
		await expect
			.element(page.getByRole("heading", { name: "Needs Resolution" }))
			.toBeVisible();
	});

	it("filters queued articles from the Swipe deck by articleId or normalized URL without marking read", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [
				{
					articleId: "art-queued",
					title: "Queued by ID",
					url: "https://other.example/queued",
					sourceName: "Source",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 3600_000),
				},
				{
					articleId: "art-different",
					title: "Queued by URL",
					url: "https://example.com/dispatch-2/",
					sourceName: "Source",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 3600_000),
				},
			],
			cap: 7,
			readCountSince: 0,
		});

		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [
					makeFeed({
						id: "feed-1",
						articleId: "art-queued",
						title: "Hidden By ID",
						link: "https://example.com/dispatch-1",
						normalizedUrl: "https://example.com/dispatch-1",
					}),
					makeFeed({
						id: "feed-2",
						articleId: "art-2",
						title: "Hidden By URL",
						link: "https://example.com/dispatch-2?utm_source=rss",
						normalizedUrl: "https://example.com/dispatch-2",
					}),
					makeFeed({
						id: "feed-3",
						articleId: "art-3",
						title: "Visible Card",
						link: "https://example.com/dispatch-3",
						normalizedUrl: "https://example.com/dispatch-3",
					}),
				],
				initialNextCursor: null,
				mode: "visual-preview",
			},
		});

		await expect
			.element(page.getByRole("heading", { name: "Visible Card" }))
			.toBeVisible();
		expect(updateFeedReadStatusClientMock).not.toHaveBeenCalled();
	});

	it("ignores Pass/Read today button presses while a swipe exit animation is in flight", async () => {
		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [
					makeFeed({ id: "feed-1", articleId: "art-1", title: "Card One" }),
					makeFeed({
						id: "feed-2",
						articleId: "art-2",
						title: "Card Two",
						link: "https://example.com/dispatch-2",
						normalizedUrl: "https://example.com/dispatch-2",
					}),
					makeFeed({
						id: "feed-3",
						articleId: "art-3",
						title: "Card Three",
						link: "https://example.com/dispatch-3",
						normalizedUrl: "https://example.com/dispatch-3",
					}),
				],
				initialNextCursor: null,
				mode: "visual-preview",
			},
		});
		await settle(200);

		const card = page.getByTestId("visual-preview-card").element();
		card.dispatchEvent(
			new CustomEvent("swipe", { detail: { direction: "left" } }),
		);

		// Immediately click Read today while Card One's swipe exit animation is still running
		const queueBtn = page
			.getByTestId("swipe-queue-button")
			.element() as HTMLButtonElement;
		queueBtn.click();

		await expect
			.element(page.getByRole("heading", { name: "Card Two" }))
			.toBeVisible();
		await settle(1200);
		await expect
			.element(page.getByRole("heading", { name: "Card Two" }))
			.toBeVisible();
		await expect
			.element(page.getByTestId("dispatch-counter"))
			.toHaveTextContent("1 swiped");
		expect(queueArticle).not.toHaveBeenCalled();

		// Passing Card Two flushes Card One: proves the swipe-left (pass) won, not the ignored Read today button
		await press("pass");
		await vi.waitFor(() =>
			expect(updateFeedReadStatusClientMock).toHaveBeenCalledWith(
				"https://example.com/dispatch-1",
			),
		);
		expect(queueArticle).not.toHaveBeenCalled();
	});

	describe("flicking the pile", () => {
		const passed = () =>
			updateFeedReadStatusClientMock.mock.calls.map(([url]) => url);
		const queued = () =>
			vi.mocked(queueArticle).mock.calls.map(([, input]) => input.articleId);
		const counter = () =>
			document
				.querySelector('[data-testid="dispatch-counter"]')
				?.textContent?.trim() ?? "none";

		async function renderPile(count: number) {
			await render(SwipeFeedScreen, {
				props: { initialFeeds: makeFeeds(count), initialNextCursor: null },
			});
			await settle(200);
		}

		it("shows the next card as soon as the finger lifts, not when the last one has flown off", async () => {
			await renderPile(3);

			await flick("left");

			expect(frontTitle()).toBe("Card 2");
			expect(counter()).toBe("1 swiped");
		});

		it("gives every flick of a fast run to the card under the finger and sends each article once", async () => {
			await renderPile(5);

			await flick("left");
			await flick("left");
			await flick("left");
			await flick("left");

			expect(frontTitle()).toBe("Card 5");
			expect(counter()).toBe("4 swiped");
			await settle(600);
			expect(frontTitle()).toBe("Card 5");
			expect(passed()).toEqual([
				"https://example.com/dispatch-1",
				"https://example.com/dispatch-2",
				"https://example.com/dispatch-3",
			]);
			expect(queueArticle).not.toHaveBeenCalled();
		});

		it("keeps a card for Read today when the next one is passed right after it", async () => {
			await renderPile(4);

			await flick("right");
			await flick("left");
			await flick("left");

			expect(frontTitle()).toBe("Card 4");
			await vi.waitFor(() =>
				expect(passed()).toEqual(["https://example.com/dispatch-2"]),
			);
			expect(queued()).toEqual(["art-1"]);
		});

		it("keeps the flying card's own text and lets nothing more act through it", async () => {
			await renderPile(3);
			const first = page.getByTestId("visual-preview-card").element();

			await flick("left");

			expect(first.isConnected).toBe(true);
			expect(first.querySelector(".card-title")?.textContent?.trim()).toBe(
				"Card 1",
			);
			first.dispatchEvent(
				new CustomEvent("swipe", { detail: { direction: "left" } }),
			);
			await settle(400);
			expect(first.isConnected).toBe(false);
			expect(frontTitle()).toBe("Card 2");
			expect(counter()).toBe("1 swiped");
		});

		it("brings back the card that was just flicked, whole, and lets it go the other way", async () => {
			await renderPile(3);

			await flick("left");
			await page.getByTestId("dispatch-undo").click();
			await settle(300);

			expect(frontTitle()).toBe("Card 1");
			expect(counter()).toBe("none");
			const card = page.getByTestId("visual-preview-card").element();
			const pile = assertDefined(document.querySelector(".card-container"));
			expect(getComputedStyle(card).opacity).toBe("1");
			expect(card.getBoundingClientRect().x).toBeCloseTo(
				pile.getBoundingClientRect().x + 20,
				0,
			);

			await flick("right");
			await flick("left");
			await flick("left");
			await settle(300);
			expect(queued()).toEqual(["art-1"]);
			expect(passed()).toEqual([
				"https://example.com/dispatch-2",
				"https://example.com/dispatch-3",
			]);
		});

		it("lets the card fall back when Read today is full", async () => {
			vi.mocked(getReadTodayQueue).mockResolvedValue({
				items: Array.from({ length: 7 }, (_, i) => ({
					articleId: `queued-${i}`,
					title: `Queued ${i}`,
					url: `https://example.com/queued-${i}`,
					sourceName: "Source",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 3600_000),
				})),
				cap: 7,
				readCountSince: 0,
			});
			await renderPile(2);

			await flick("right");

			await expect
				.element(page.getByTestId("swipe-notice"))
				.toHaveTextContent("Read today is full (7). Read or remove one first.");
			expect(frontTitle()).toBe("Card 1");
			expect(counter()).toBe("none");
		});
	});

	it("does not pass the next article on the second half of a double press", async () => {
		await render(SwipeFeedScreen, {
			props: { initialFeeds: makeFeeds(4), initialNextCursor: null },
		});
		await settle(200);
		const pass = page
			.getByTestId("swipe-pass-button")
			.element() as HTMLButtonElement;

		pass.click();
		await settle(120);
		pass.click();
		await settle(50);

		expect(frontTitle()).toBe("Card 2");
		expect(updateFeedReadStatusClientMock).not.toHaveBeenCalled();

		await settle(500);
		pass.click();
		await tick();
		expect(frontTitle()).toBe("Card 3");
	});

	it("resolves missing articleId immediately when a right swipe is accepted before commit time", async () => {
		getFeedContentOnTheFlyClientMock.mockResolvedValueOnce({
			content: "<p>Resolved early</p>",
			article_id: "01938e82-7c00-7a7b-9b10-000000000701",
			og_image_url: "",
			og_image_proxy_url: "",
		});

		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [
					makeFeed({
						id: "feed-no-id",
						articleId: undefined,
						title: "Resolve Early",
						link: "https://example.com/resolve-early",
						normalizedUrl: "https://example.com/resolve-early",
					}),
					makeFeed({
						id: "feed-2",
						articleId: "01938e82-7c00-7a7b-9b10-000000000702",
						title: "Second Card",
						link: "https://example.com/second",
						normalizedUrl: "https://example.com/second",
					}),
				],
				initialNextCursor: null,
				mode: "visual-preview",
			},
		});
		await settle(200);

		await press("queue");

		// Article ID resolution starts immediately upon acceptance, before the next card is dismissed
		await vi.waitFor(() =>
			expect(getFeedContentOnTheFlyClientMock).toHaveBeenCalledTimes(1),
		);
		expect(queueArticle).not.toHaveBeenCalled();

		await press("pass");
		await vi.waitFor(() => expect(queueArticle).toHaveBeenCalledTimes(1));
		expect(queueArticle).toHaveBeenCalledWith(expect.anything(), {
			articleId: "01938e82-7c00-7a7b-9b10-000000000701",
			surface: 2,
		});
		expect(getFeedContentOnTheFlyClientMock).toHaveBeenCalledTimes(1);
	});

	it("commits pending pass and queue on visibilitychange hidden with keepalive", async () => {
		const visibilitySpy = vi
			.spyOn(document, "visibilityState", "get")
			.mockReturnValue("hidden");
		try {
			await render(SwipeFeedScreen, {
				props: {
					initialFeeds: [
						makeFeed({
							id: "feed-1",
							articleId: "01938e82-7c00-7a7b-9b10-000000000711",
							title: "Card One",
						}),
						makeFeed({
							id: "feed-2",
							articleId: "01938e82-7c00-7a7b-9b10-000000000712",
							title: "Card Two",
							link: "https://example.com/dispatch-2",
							normalizedUrl: "https://example.com/dispatch-2",
						}),
						makeFeed({
							id: "feed-3",
							articleId: "01938e82-7c00-7a7b-9b10-000000000713",
							title: "Card Three",
							link: "https://example.com/dispatch-3",
							normalizedUrl: "https://example.com/dispatch-3",
						}),
					],
					initialNextCursor: null,
					mode: "visual-preview",
				},
			});
			await settle(200);

			// Pending pass flushed on visibilitychange -> hidden with keepalive
			await press("pass");
			expect(updateFeedReadStatusClientMock).not.toHaveBeenCalled();

			document.dispatchEvent(new Event("visibilitychange"));
			await vi.waitFor(() =>
				expect(updateFeedReadStatusClientMock).toHaveBeenCalledWith(
					"https://example.com/dispatch-1",
					{ keepalive: true },
				),
			);
			await expect
				.element(page.getByTestId("dispatch-undo"))
				.not.toBeInTheDocument();

			// Pending queue flushed on visibilitychange -> hidden
			await press("queue");
			expect(queueArticle).not.toHaveBeenCalled();

			document.dispatchEvent(new Event("visibilitychange"));
			await vi.waitFor(() => expect(queueArticle).toHaveBeenCalledTimes(1));
		} finally {
			visibilitySpy.mockRestore();
		}
	});

	it("treats UNSPECIFIED QueueArticleOutcome as failure and sets pendingNotice when unmounted", async () => {
		vi.mocked(queueArticle).mockResolvedValueOnce({
			outcome: QueueArticleOutcome.UNSPECIFIED,
			items: [],
			cap: 7,
		});

		const { unmount } = await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [
					makeFeed({
						id: "feed-1",
						articleId: "01938e82-7c00-7a7b-9b10-000000000721",
						title: "Unspecified Card",
					}),
					makeFeed({
						id: "feed-2",
						articleId: "01938e82-7c00-7a7b-9b10-000000000722",
						title: "Next Card",
						link: "https://example.com/dispatch-2",
						normalizedUrl: "https://example.com/dispatch-2",
					}),
					makeFeed({
						id: "feed-3",
						articleId: "01938e82-7c00-7a7b-9b10-000000000723",
						title: "Third Card",
						link: "https://example.com/dispatch-3",
						normalizedUrl: "https://example.com/dispatch-3",
					}),
				],
				initialNextCursor: null,
				mode: "visual-preview",
			},
		});
		await settle(200);

		// First test UNSPECIFIED while mounted -> restores card and shows notice
		await press("queue");
		await press("pass");

		await vi.waitFor(() =>
			expect(page.getByTestId("swipe-notice")).toBeVisible(),
		);
		await expect
			.element(page.getByRole("heading", { name: "Unspecified Card" }))
			.toBeVisible();

		// Now queue and unmount immediately before commit rejects -> sets readTodayQueue.pendingNotice
		vi.mocked(queueArticle).mockRejectedValueOnce(new Error("network down"));
		await press("queue");
		await unmount();

		await vi.waitFor(() =>
			expect(readTodayQueue.pendingNotice).toContain("Unspecified Card"),
		);
	});

	it("stops retrying loadMore automatically after a background load fails with fewer than 5 cards left", async () => {
		const warnSpy = vi.spyOn(console, "warn").mockImplementation(() => {});
		let firstFailureAt: number | null = null;
		let totalCalls = 0;
		let callsInOneSecondAfterFirstFailure = 0;
		let stopped = false;
		let resolveWindow!: () => void;
		const windowDone = new Promise<void>((resolve) => {
			resolveWindow = resolve;
		});

		getFeedsWithCursorClientMock.mockImplementation(() => {
			const now = performance.now();
			if (stopped) {
				return new Promise(() => {});
			}
			if (firstFailureAt !== null && now - firstFailureAt >= 1000) {
				stopped = true;
				resolveWindow();
				return new Promise(() => {});
			}
			totalCalls++;
			if (firstFailureAt === null) {
				firstFailureAt = now;
			} else {
				callsInOneSecondAfterFirstFailure++;
			}
			return Promise.reject(new Error("Background page load failed"));
		});

		try {
			const { unmount } = await render(SwipeFeedScreen, {
				props: {
					initialFeeds: [makeFeed()],
					initialNextCursor: "cursor-1",
					mode: "visual-preview",
				},
			});

			const timer = setTimeout(() => {
				if (!stopped) {
					stopped = true;
					resolveWindow();
				}
			}, 1050);

			await windowDone;
			clearTimeout(timer);

			const elapsedMs =
				firstFailureAt !== null
					? Math.round(performance.now() - firstFailureAt)
					: 0;
			const warnCount = warnSpy.mock.calls.filter((args) =>
				String(args[0] ?? "").includes("Failed to load feeds:"),
			).length;

			await unmount();

			expect(
				callsInOneSecondAfterFirstFailure,
				`Expected 0 immediate retries within ~1s after the first background load failure, got ${callsInOneSecondAfterFirstFailure} retries (${totalCalls} total calls in ${elapsedMs}ms, ${warnCount} warn logs)`,
			).toBe(0);
		} finally {
			stopped = true;
			warnSpy.mockRestore();
		}
	});

	it("calls getFeedsWithCursorClient only once when a background load succeeds and supplies enough cards", async () => {
		const extraFeeds = Array.from({ length: 5 }, (_, i) =>
			makeFeed({
				id: `feed-extra-${i}`,
				articleId: `art-extra-${i}`,
				title: `Extra Card ${i}`,
				link: `https://example.com/extra-${i}`,
				normalizedUrl: `https://example.com/extra-${i}`,
			}),
		);
		getFeedsWithCursorClientMock.mockResolvedValue({
			data: extraFeeds,
			next_cursor: "cursor-2",
			has_more: true,
		});

		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [makeFeed()],
				initialNextCursor: "cursor-1",
				mode: "visual-preview",
			},
		});

		await settle(500);
		expect(getFeedsWithCursorClientMock).toHaveBeenCalledTimes(1);
		expect(getFeedsWithCursorClientMock).toHaveBeenCalledWith(
			"cursor-1",
			20,
			undefined,
		);
	});

	it("shows Retry instead of No more feeds after passing the last loaded card following a background load failure", async () => {
		const warnSpy = vi.spyOn(console, "warn").mockImplementation(() => {});
		getFeedsWithCursorClientMock.mockRejectedValueOnce(
			new Error("Background page load failed"),
		);

		try {
			await render(SwipeFeedScreen, {
				props: {
					initialFeeds: [makeFeed({ title: "Only Loaded Card" })],
					initialNextCursor: "cursor-1",
					mode: "visual-preview",
				},
			});

			await vi.waitFor(() =>
				expect(getFeedsWithCursorClientMock).toHaveBeenCalledTimes(1),
			);
			await settle(150);

			await press("pass");

			await expect
				.element(page.getByText("Could not load feeds."))
				.toBeVisible();
			const retryBtn = page.getByRole("button", { name: "Retry" });
			await expect.element(retryBtn).toBeVisible();

			getFeedsWithCursorClientMock.mockResolvedValueOnce({
				data: [
					makeFeed({
						id: "feed-recovered",
						articleId: "art-recovered",
						title: "Recovered Card",
						link: "https://example.com/recovered",
						normalizedUrl: "https://example.com/recovered",
					}),
				],
				next_cursor: null,
				has_more: false,
			});

			await retryBtn.click();
			await expect
				.element(page.getByRole("heading", { name: "Recovered Card" }))
				.toBeVisible();
		} finally {
			warnSpy.mockRestore();
		}
	});

	it("sends a filtered request and ignores the stale unfiltered response when excluding a source during an in-flight load", async () => {
		listSubscriptionsClientMock.mockResolvedValue([
			{
				id: "source-blocked",
				url: "https://blocked.example/feed.xml",
				title: "Blocked Example",
				isSubscribed: true,
				createdAt: "2026-01-01T00:00:00Z",
			},
		]);

		let resolveInitialLoad!: (value: {
			data: RenderFeed[];
			next_cursor: string | null;
			has_more: boolean;
		}) => void;
		getFeedsWithCursorClientMock.mockImplementationOnce(
			() =>
				new Promise((resolve) => {
					resolveInitialLoad = resolve;
				}),
		);
		getFeedsWithCursorClientMock.mockResolvedValue({
			data: [
				makeFeed({
					id: "filtered-1",
					articleId: "art-filtered-1",
					title: "Filtered Allowed Card",
					link: "https://allowed.example/post-1",
					normalizedUrl: "https://allowed.example/post-1",
				}),
			],
			next_cursor: null,
			has_more: false,
		});

		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [],
				initialNextCursor: null,
				mode: "visual-preview",
			},
		});

		await vi.waitFor(() =>
			expect(getFeedsWithCursorClientMock).toHaveBeenCalledTimes(1),
		);
		expect(getFeedsWithCursorClientMock).toHaveBeenCalledWith(
			undefined,
			20,
			undefined,
		);

		// Open Filter & Sort sheet and exclude blocked.example while the initial request is still in flight
		await page.getByTestId("swipe-filter-trigger").click();
		const sourceOption = page.getByTestId("exclude-source-item");
		await expect.element(sourceOption).toBeVisible();
		await sourceOption.click();
		await settle(100);

		const filteredCallsBeforeResolve =
			getFeedsWithCursorClientMock.mock.calls.filter(
				(call) => Array.isArray(call[2]) && call[2].includes("source-blocked"),
			).length;

		// Now resolve the old in-flight unfiltered response
		resolveInitialLoad({
			data: [
				makeFeed({
					id: "stale-1",
					articleId: "art-stale-1",
					title: "Stale Unfiltered Card",
					link: "https://blocked.example/post-1",
					normalizedUrl: "https://blocked.example/post-1",
				}),
			],
			next_cursor: null,
			has_more: false,
		});
		await settle(250);

		const filteredCallsAfterResolve =
			getFeedsWithCursorClientMock.mock.calls.filter(
				(call) => Array.isArray(call[2]) && call[2].includes("source-blocked"),
			).length;
		const staleCardVisible =
			document.body.textContent?.includes("Stale Unfiltered Card") ?? false;

		expect(
			{
				filteredCallsBeforeResolve,
				filteredCallsAfterResolve,
				staleCardVisible,
			},
			`Expected excluding a source during an in-flight load to issue a filtered request and ignore the stale response. Calls: ${JSON.stringify(getFeedsWithCursorClientMock.mock.calls)}`,
		).toEqual({
			filteredCallsBeforeResolve: 1,
			filteredCallsAfterResolve: 1,
			staleCardVisible: false,
		});
	});

	it("sends a filtered request and renders the filtered deck when excluding a source while idle", async () => {
		listSubscriptionsClientMock.mockResolvedValue([
			{
				id: "source-blocked",
				url: "https://blocked.example/feed.xml",
				title: "Blocked Example",
				isSubscribed: true,
				createdAt: "2026-01-01T00:00:00Z",
			},
		]);
		getFeedsWithCursorClientMock.mockResolvedValue({
			data: [
				makeFeed({
					id: "filtered-1",
					articleId: "art-filtered-1",
					title: "Filtered Allowed Card",
					link: "https://allowed.example/post-1",
					normalizedUrl: "https://allowed.example/post-1",
				}),
			],
			next_cursor: null,
			has_more: false,
		});

		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [makeFeed({ title: "Initial Card" })],
				initialNextCursor: null,
				mode: "visual-preview",
			},
		});
		await settle(150);

		await page.getByTestId("swipe-filter-trigger").click();
		const sourceOption = page.getByTestId("exclude-source-item");
		await expect.element(sourceOption).toBeVisible();
		await sourceOption.click();

		await vi.waitFor(() =>
			expect(getFeedsWithCursorClientMock).toHaveBeenCalledWith(undefined, 20, [
				"source-blocked",
			]),
		);
		await expect
			.element(page.getByRole("heading", { name: "Filtered Allowed Card" }))
			.toBeVisible();
	});

	it("shows a notice and reverts the read count when marking an article read fails on the server", async () => {
		const warnSpy = vi.spyOn(console, "warn").mockImplementation(() => {});
		updateFeedReadStatusClientMock.mockRejectedValueOnce(
			new Error("HTTP 500 mark read failed"),
		);

		try {
			await render(SwipeFeedScreen, {
				props: {
					initialFeeds: [
						makeFeed({
							id: "feed-1",
							articleId: "art-1",
							title: "Card One",
							link: "https://example.com/dispatch-1",
							normalizedUrl: "https://example.com/dispatch-1",
						}),
						makeFeed({
							id: "feed-2",
							articleId: "art-2",
							title: "Card Two",
							link: "https://example.com/dispatch-2",
							normalizedUrl: "https://example.com/dispatch-2",
						}),
						makeFeed({
							id: "feed-3",
							articleId: "art-3",
							title: "Card Three",
							link: "https://example.com/dispatch-3",
							normalizedUrl: "https://example.com/dispatch-3",
						}),
					],
					initialNextCursor: null,
					mode: "visual-preview",
				},
			});
			await settle(150);

			// Pass Card One (buffered as pending; readCount -> 1)
			await press("pass");
			await expect
				.element(page.getByTestId("dispatch-counter"))
				.toHaveTextContent("1 swiped");
			expect(updateFeedReadStatusClientMock).not.toHaveBeenCalled();

			// Pass Card Two (flushes Card One -> server rejects; readCount -> 2 before failure)
			await press("pass");
			await vi.waitFor(() =>
				expect(updateFeedReadStatusClientMock).toHaveBeenCalledWith(
					"https://example.com/dispatch-1",
				),
			);
			await settle(200);

			const noticeEl = document.querySelector('[data-testid="swipe-notice"]');
			const readCountText =
				page.getByTestId("dispatch-counter").element().textContent?.trim() ??
				"";

			expect(
				{
					hasNotice: noticeEl !== null,
					noticeText: noticeEl?.textContent?.trim() ?? null,
					readCountText,
				},
				`Expected a failure notice and readCount reverted from "2 swiped" to "1 swiped" after mark-as-read failed. console.warn calls: ${JSON.stringify(warnSpy.mock.calls.map((c) => c.map(String)))}`,
			).toEqual({
				hasNotice: true,
				noticeText: expect.any(String),
				readCountText: "1 swiped",
			});
		} finally {
			warnSpy.mockRestore();
		}
	});

	it("keeps the incremented read count and shows no notice when marking an article read succeeds", async () => {
		updateFeedReadStatusClientMock.mockResolvedValue(undefined);

		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [
					makeFeed({
						id: "feed-1",
						articleId: "art-1",
						title: "Card One",
						link: "https://example.com/dispatch-1",
						normalizedUrl: "https://example.com/dispatch-1",
					}),
					makeFeed({
						id: "feed-2",
						articleId: "art-2",
						title: "Card Two",
						link: "https://example.com/dispatch-2",
						normalizedUrl: "https://example.com/dispatch-2",
					}),
					makeFeed({
						id: "feed-3",
						articleId: "art-3",
						title: "Card Three",
						link: "https://example.com/dispatch-3",
						normalizedUrl: "https://example.com/dispatch-3",
					}),
				],
				initialNextCursor: null,
				mode: "visual-preview",
			},
		});
		await settle(150);

		await press("pass");
		await press("pass");
		await vi.waitFor(() =>
			expect(updateFeedReadStatusClientMock).toHaveBeenCalledWith(
				"https://example.com/dispatch-1",
			),
		);
		await settle(150);

		await expect
			.element(page.getByTestId("dispatch-counter"))
			.toHaveTextContent("2 swiped");
		await expect
			.element(page.getByTestId("swipe-notice"))
			.not.toBeInTheDocument();
	});

	it("lets the reader move on with a notice after marking the same card read fails a second time", async () => {
		const warnSpy = vi.spyOn(console, "warn").mockImplementation(() => {});
		updateFeedReadStatusClientMock.mockRejectedValue(
			new Error("HTTP 500 mark read failed"),
		);

		try {
			await render(SwipeFeedScreen, {
				props: {
					initialFeeds: [
						makeFeed({
							id: "feed-1",
							articleId: "art-1",
							title: "Stuck Card",
							link: "https://example.com/stuck-1",
							normalizedUrl: "https://example.com/stuck-1",
						}),
					],
					initialNextCursor: null,
					mode: "visual-preview",
				},
			});
			await settle(150);

			// First failure returns the card with the existing notice
			await press("pass");
			await vi.waitFor(() =>
				expect(updateFeedReadStatusClientMock).toHaveBeenCalledTimes(1),
			);
			await settle(150);

			const firstNotice =
				document
					.querySelector('[data-testid="swipe-notice"]')
					?.textContent?.trim() ?? null;
			const returnedHeading =
				document
					.querySelector("h2, h3, [role='heading']")
					?.textContent?.trim() ?? null;
			expect(firstNotice).toBe('Could not mark "Stuck Card" as read.');
			expect(returnedHeading).toBe("Stuck Card");

			// Second failure lets the reader move on and keeps the card passed for this session
			await press("pass");
			await vi.waitFor(() =>
				expect(updateFeedReadStatusClientMock).toHaveBeenCalledTimes(2),
			);
			await settle(150);

			const secondNotice =
				document
					.querySelector('[data-testid="swipe-notice"]')
					?.textContent?.trim() ?? "";
			const hasCardAgain =
				document.querySelector('[data-testid="visual-preview-card"]') !== null;
			const hasNoMoreFeeds =
				document.body.textContent?.includes("No more feeds") ?? false;

			expect({
				hasCardAgain,
				hasNoMoreFeeds,
				mentionsPassed: /passed/i.test(secondNotice),
				mentionsSession: /session/i.test(secondNotice),
				mentionsUnread: /unread/i.test(secondNotice),
				secondNotice,
			}).toEqual({
				hasCardAgain: false,
				hasNoMoreFeeds: true,
				mentionsPassed: true,
				mentionsSession: true,
				mentionsUnread: true,
				secondNotice: expect.any(String),
			});
		} finally {
			warnSpy.mockRestore();
		}
	});

	it("moves past the card without a notice when retrying a failed mark-as-read succeeds", async () => {
		const warnSpy = vi.spyOn(console, "warn").mockImplementation(() => {});
		updateFeedReadStatusClientMock
			.mockRejectedValueOnce(new Error("HTTP 500 temporary failure"))
			.mockResolvedValueOnce(undefined);

		try {
			await render(SwipeFeedScreen, {
				props: {
					initialFeeds: [
						makeFeed({
							id: "feed-1",
							articleId: "art-1",
							title: "Retry Card",
							link: "https://example.com/retry-1",
							normalizedUrl: "https://example.com/retry-1",
						}),
					],
					initialNextCursor: null,
					mode: "visual-preview",
				},
			});
			await settle(150);

			await press("pass");
			await vi.waitFor(() =>
				expect(updateFeedReadStatusClientMock).toHaveBeenCalledTimes(1),
			);
			await settle(150);

			expect(
				document
					.querySelector('[data-testid="swipe-notice"]')
					?.textContent?.trim(),
			).toBe('Could not mark "Retry Card" as read.');

			await press("pass");
			await vi.waitFor(() =>
				expect(updateFeedReadStatusClientMock).toHaveBeenCalledTimes(2),
			);
			await settle(150);

			expect(document.body.textContent?.includes("No more feeds")).toBe(true);
			expect(document.querySelector('[data-testid="swipe-notice"]')).toBeNull();
			expect(
				page.getByTestId("dispatch-counter").element().textContent?.trim(),
			).toBe("1 swiped");
		} finally {
			warnSpy.mockRestore();
		}
	});

	it("does not append a duplicate card from the next page after a failed pass restores it to the deck", async () => {
		const warnSpy = vi.spyOn(console, "warn").mockImplementation(() => {});
		let resolveNextPage!: (value: {
			data: RenderFeed[];
			next_cursor: string | null;
			has_more: boolean;
		}) => void;
		getFeedsWithCursorClientMock.mockImplementationOnce(
			() =>
				new Promise((resolve) => {
					resolveNextPage = resolve;
				}),
		);
		updateFeedReadStatusClientMock
			.mockRejectedValueOnce(new Error("HTTP 500 mark read failed"))
			.mockResolvedValueOnce(undefined);

		try {
			await render(SwipeFeedScreen, {
				props: {
					initialFeeds: [
						makeFeed({
							id: "feed-1",
							articleId: "art-1",
							title: "Original Card",
							link: "https://example.com/dispatch-1",
							normalizedUrl: "https://example.com/dispatch-1",
						}),
					],
					initialNextCursor: "cursor-1",
					mode: "visual-preview",
				},
			});

			await vi.waitFor(() =>
				expect(getFeedsWithCursorClientMock).toHaveBeenCalledTimes(1),
			);

			// Pass fails once -> Original Card returns to the deck and leaves dismissedLinks / readFeeds
			await press("pass");
			await vi.waitFor(() =>
				expect(updateFeedReadStatusClientMock).toHaveBeenCalledTimes(1),
			);
			await settle(150);

			// Next page overlaps and returns Original Card again along with a new card
			resolveNextPage({
				data: [
					makeFeed({
						id: "feed-1-copy",
						articleId: "art-1",
						title: "Original Card",
						link: "https://example.com/dispatch-1",
						normalizedUrl: "https://example.com/dispatch-1",
					}),
					makeFeed({
						id: "feed-2",
						articleId: "art-2",
						title: "Fresh Card",
						link: "https://example.com/dispatch-2",
						normalizedUrl: "https://example.com/dispatch-2",
					}),
				],
				next_cursor: null,
				has_more: false,
			});
			await settle(200);

			// Passing Original Card must reveal Fresh Card, not Original Card a second time
			await press("pass");
			await settle(150);

			const nextTitle =
				document
					.querySelector(
						'[data-testid="visual-preview-card"] h2, [data-testid="visual-preview-card"] h3, [role="heading"]',
					)
					?.textContent?.trim() ?? null;
			expect(nextTitle).toBe("Fresh Card");
		} finally {
			warnSpy.mockRestore();
		}
	});

	it("appends a new card from the next page when its link is not already in the deck", async () => {
		getFeedsWithCursorClientMock.mockResolvedValueOnce({
			data: [
				makeFeed({
					id: "feed-2",
					articleId: "art-2",
					title: "Next Distinct Card",
					link: "https://example.com/dispatch-2",
					normalizedUrl: "https://example.com/dispatch-2",
				}),
			],
			next_cursor: null,
			has_more: false,
		});

		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [
					makeFeed({
						id: "feed-1",
						articleId: "art-1",
						title: "First Card",
						link: "https://example.com/dispatch-1",
						normalizedUrl: "https://example.com/dispatch-1",
					}),
				],
				initialNextCursor: "cursor-1",
				mode: "visual-preview",
			},
		});

		await vi.waitFor(() =>
			expect(getFeedsWithCursorClientMock).toHaveBeenCalledTimes(1),
		);
		await settle(150);

		await press("pass");
		await settle(150);

		await expect
			.element(page.getByRole("heading", { name: "Next Distinct Card" }))
			.toBeVisible();
	});

	it("keeps loading past filtered-out pages while a cursor exists and shows Retry when the limit is reached", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [
				{
					articleId: "art-queued-only",
					title: "Already Queued",
					url: "https://example.com/already-queued",
					sourceName: "Source",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 3600_000),
				},
			],
			cap: 7,
			readCountSince: 0,
		});

		let pageNum = 0;
		getFeedsWithCursorClientMock.mockImplementation(async () => {
			await settle(20);
			pageNum++;
			if (pageNum > 10) {
				return {
					data: [],
					next_cursor: null,
					has_more: false,
				};
			}
			return {
				data: [
					makeFeed({
						id: `queued-page-${pageNum}`,
						articleId: "art-queued-only",
						title: `Already Queued ${pageNum}`,
						link: `https://example.com/already-queued?p=${pageNum}`,
						normalizedUrl: "https://example.com/already-queued",
					}),
				],
				next_cursor: `cursor-${pageNum}`,
				has_more: true,
			};
		});

		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [],
				initialNextCursor: null,
				mode: "visual-preview",
			},
		});
		await settle(400);

		const callCount = getFeedsWithCursorClientMock.mock.calls.length;
		const hasNoMoreFeeds =
			document.body.textContent?.includes("No more feeds") ?? false;
		const hasRetryButton =
			page.getByRole("button", { name: "Retry" }).query() !== null;

		expect({
			advancedPastFirstPage: callCount > 1,
			stoppedWithinLimit: callCount <= 10,
			hasNoMoreFeeds,
			hasRetryButton,
			callCount,
		}).toEqual({
			advancedPastFirstPage: true,
			stoppedWithinLimit: true,
			hasNoMoreFeeds: false,
			hasRetryButton: true,
			callCount: expect.any(Number),
		});
	});

	it("loads the next page when every item of the first page is filtered out and shows a card from page two", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [
				{
					articleId: "art-queued-only",
					title: "Already Queued",
					url: "https://example.com/already-queued",
					sourceName: "Source",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 3600_000),
				},
			],
			cap: 7,
			readCountSince: 0,
		});

		getFeedsWithCursorClientMock
			.mockImplementationOnce(async () => {
				await settle(20);
				return {
					data: [
						makeFeed({
							id: "queued-page-1",
							articleId: "art-queued-only",
							title: "Already Queued",
							link: "https://example.com/already-queued",
							normalizedUrl: "https://example.com/already-queued",
						}),
					],
					next_cursor: "cursor-2",
					has_more: true,
				};
			})
			.mockResolvedValueOnce({
				data: [
					makeFeed({
						id: "feed-page-2",
						articleId: "art-page-2",
						title: "Page Two Card",
						link: "https://example.com/page-2",
						normalizedUrl: "https://example.com/page-2",
					}),
				],
				next_cursor: null,
				has_more: false,
			});

		await render(SwipeFeedScreen, {
			props: {
				initialFeeds: [],
				initialNextCursor: null,
				mode: "visual-preview",
			},
		});
		await settle(300);

		const callCount = getFeedsWithCursorClientMock.mock.calls.length;
		const secondCallCursor = getFeedsWithCursorClientMock.mock.calls[1]?.[0];
		const hasPageTwoCard =
			document.body.textContent?.includes("Page Two Card") ?? false;
		const hasNoMoreFeeds =
			document.body.textContent?.includes("No more feeds") ?? false;

		expect({
			callCount,
			secondCallCursor,
			hasPageTwoCard,
			hasNoMoreFeeds,
		}).toEqual({
			callCount: 2,
			secondCallCursor: "cursor-2",
			hasPageTwoCard: true,
			hasNoMoreFeeds: false,
		});
	});
});
