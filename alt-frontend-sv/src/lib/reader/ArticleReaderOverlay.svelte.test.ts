import { beforeEach, describe, expect, it, vi } from "vitest";
import { page as testPage, userEvent } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { ReaderOverlayRouteState } from "./types.js";

const mockPushState = vi.fn();
const mockReplaceState = vi.fn();

let currentPageState = $state<{ reader?: ReaderOverlayRouteState }>({});
let currentPageURL = $state(new URL("http://localhost/feeds/visual-preview"));

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
	beforeNavigate: vi.fn(),
	pushState: (...args: unknown[]) => mockPushState(...args),
	replaceState: (...args: unknown[]) => mockReplaceState(...args),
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
	},
}));

vi.mock("#lib/connect/reading.js", { spy: true });
vi.mock("#lib/connect/transport-client.js", { spy: true });

const mockStreamSummarize = vi.fn();
const mockStreamTranslate = vi.fn();
vi.mock("#lib/connect/index.js", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		streamSummarizeWithAbortAdapter: (...args: unknown[]) =>
			mockStreamSummarize(...args),
		streamTranslateWithAbortAdapter: (...args: unknown[]) =>
			mockStreamTranslate(...args),
	};
});

const mockGetFeedContent = vi.fn();
const mockGetArticleSourceURL = vi
	.fn()
	.mockResolvedValue({ url: "", title: "" });
vi.mock("#lib/api/client/articles.js", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		getFeedContentOnTheFlyClient: (...args: unknown[]) =>
			mockGetFeedContent(...args),
		getArticleSourceURLClient: (...args: unknown[]) =>
			mockGetArticleSourceURL(...args),
	};
});

import {
	getReadTodayQueue,
	QueueArticleOutcome,
	queueArticle,
	recordReadingEvents,
	unqueueArticle,
} from "#lib/connect/reading.js";
import { createClientTransport } from "#lib/connect/transport-client.js";
import {
	flushReadingEvents,
	ReadingSurface,
} from "#lib/reading/instrumentation.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import { articlePrefetcher } from "#lib/utils/articlePrefetcher.js";
import "../../routes/layout.css";
import {
	AnnotationStance,
	listArticleAnnotations,
} from "#lib/connect/reading.js";
import ArticleReaderOverlay from "./ArticleReaderOverlay.svelte";
import {
	navigateReaderOverlay,
	openReaderOverlay,
	replaceReaderOverlayItems,
	resetReaderOverlaySessions,
} from "./reader-overlay.svelte.js";

// On a narrow screen Read today and Fetch live behind More.
async function openMore() {
	const more = testPage.getByRole("button", { name: "More", exact: true });
	await expect.element(more).toBeInTheDocument();
	if (more.element().getAttribute("aria-expanded") === "false") {
		await more.click();
	}
}

describe("ArticleReaderOverlay + shallow routing", () => {
	beforeEach(async () => {
		vi.clearAllMocks();
		resetReaderOverlaySessions();
		readTodayQueue.reset();
		currentPageState = {};
		currentPageURL = new URL("http://localhost/feeds/visual-preview");

		mockPushState.mockImplementation(
			(url: string | URL, state: { reader?: ReaderOverlayRouteState }) => {
				currentPageState = state;
				if (url) {
					currentPageURL = new URL(String(url), "http://localhost");
				}
			},
		);
		mockReplaceState.mockImplementation(
			(url: string | URL, state: { reader?: ReaderOverlayRouteState }) => {
				currentPageState = state;
				if (url) {
					currentPageURL = new URL(String(url), "http://localhost");
				}
			},
		);

		vi.mocked(recordReadingEvents).mockResolvedValue({
			accepted: 0,
			duplicates: 0,
			readArticleIds: [],
		});
		await flushReadingEvents();
		vi.mocked(recordReadingEvents).mockClear();
		vi.mocked(recordReadingEvents).mockResolvedValue({
			accepted: 1,
			duplicates: 0,
			readArticleIds: [],
		});
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 0,
		});
		vi.mocked(queueArticle).mockResolvedValue({
			outcome: QueueArticleOutcome.QUEUED,
			items: [],
			cap: 7,
		});
		vi.mocked(unqueueArticle).mockResolvedValue(undefined);
		vi.mocked(createClientTransport).mockReturnValue(
			{} as ReturnType<typeof createClientTransport>,
		);
	});

	it("opens immediately when articleId is absent and replaceStates to /articles/<id> once resolved", async () => {
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Overlay body resolved id.</p>",
			article_id: "resolved-art-99",
		});

		await render(ArticleReaderOverlay);

		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: [
				{
					url: "https://example.com/no-id-yet",
					title: "No ID Yet",
				},
			],
			currentIndex: 0,
		});

		expect(mockPushState).toHaveBeenCalledTimes(1);
		expect(mockPushState).toHaveBeenCalledWith(
			"",
			expect.objectContaining({
				reader: expect.objectContaining({
					surface: ReadingSurface.GALLERY,
					currentIndex: 0,
				}),
			}),
		);

		await expect
			.element(testPage.getByText("Overlay body resolved id."))
			.toBeInTheDocument();

		await vi.waitFor(() => expect(mockReplaceState).toHaveBeenCalledTimes(1));
		expect(mockReplaceState).toHaveBeenCalledWith(
			"/articles/resolved-art-99",
			expect.objectContaining({
				reader: expect.objectContaining({
					article: expect.objectContaining({
						articleId: "resolved-art-99",
					}),
				}),
			}),
		);
	});

	it("ends reading session and flushes queued events when the overlay closes", async () => {
		const overlayArtId = "01938e82-7c00-7a7b-9b10-000000000173";
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Overlay reading session body.</p>",
			article_id: overlayArtId,
		});

		await render(ArticleReaderOverlay);

		openReaderOverlay({
			surface: ReadingSurface.SWIPE,
			items: [
				{
					articleId: overlayArtId,
					url: "https://example.com/overlay-1",
					title: "Overlay 1",
				},
			],
			currentIndex: 0,
		});

		await expect
			.element(testPage.getByText("Overlay reading session body."))
			.toBeInTheDocument();

		expect(recordReadingEvents).not.toHaveBeenCalled();

		// Simulate browser Back / overlay close clearing page.state.reader
		currentPageState = {};

		await vi.waitFor(() =>
			expect(recordReadingEvents).toHaveBeenCalledTimes(1),
		);
		const events = vi.mocked(recordReadingEvents).mock.calls[0]?.[1] ?? [];
		expect(events.map((e) => e.event?.case)).toContain("sessionEnded");
		const sessionEnded = events.find((e) => e.event?.case === "sessionEnded")
			?.event?.value;
		expect(sessionEnded).toMatchObject({
			articleId: overlayArtId,
			surface: ReadingSurface.SWIPE,
		});
	});

	it("navigates prev/next via replaceState and calls history.back() on close button", async () => {
		const backSpy = vi.spyOn(history, "back").mockImplementation(() => {
			currentPageState = {};
		});
		mockGetFeedContent
			.mockResolvedValueOnce({
				content: "<p>First article</p>",
				article_id: "art-1",
			})
			.mockResolvedValueOnce({
				content: "<p>Second article</p>",
				article_id: "art-2",
			});

		await render(ArticleReaderOverlay);

		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: [
				{
					articleId: "art-1",
					url: "https://example.com/1",
					title: "Article 1",
				},
				{
					articleId: "art-2",
					url: "https://example.com/2",
					title: "Article 2",
				},
			],
			currentIndex: 0,
		});

		expect(mockPushState).toHaveBeenCalledWith(
			"/articles/art-1",
			expect.anything(),
		);
		await expect
			.element(testPage.getByText("First article"))
			.toBeInTheDocument();

		await testPage.getByTestId("reader-next-button").click();

		expect(mockReplaceState).toHaveBeenCalledWith(
			"/articles/art-2",
			expect.objectContaining({
				reader: expect.objectContaining({
					currentIndex: 1,
				}),
			}),
		);
		await expect
			.element(testPage.getByText("Second article"))
			.toBeInTheDocument();

		await testPage.getByTestId("reader-overlay-close").click();
		expect(backSpy).toHaveBeenCalledTimes(1);

		backSpy.mockRestore();
	});

	it("sends opened once when articleId resolves, drops readArticleIds from queue, and notifies onArticlesRead", async () => {
		const resolvedOpenId = "01938e82-7c00-7a7b-9b10-000000000279";
		await readTodayQueue.refresh();
		vi.mocked(queueArticle).mockResolvedValueOnce({
			outcome: QueueArticleOutcome.QUEUED,
			items: [
				{
					articleId: resolvedOpenId,
					title: "Queued From Before",
					url: "https://example.com/open-1",
					sourceName: "Source",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 3600_000),
				},
			],
			cap: 7,
		});
		await readTodayQueue.queue({
			articleId: resolvedOpenId,
			surface: ReadingSurface.SWIPE,
			title: "Queued From Before",
			url: "https://example.com/open-1",
		});
		expect(readTodayQueue.isQueued(resolvedOpenId)).toBe(true);

		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Body for opened + readArticleIds.</p>",
			article_id: resolvedOpenId,
		});
		vi.mocked(recordReadingEvents).mockResolvedValueOnce({
			accepted: 2,
			duplicates: 0,
			readArticleIds: [resolvedOpenId],
		});

		const onArticlesRead = vi.fn();
		await render(ArticleReaderOverlay);

		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: [
				{
					url: "https://example.com/open-1",
					title: "Queued From Before",
				},
			],
			currentIndex: 0,
			onArticlesRead,
		});

		await expect
			.element(testPage.getByText("Body for opened + readArticleIds."))
			.toBeInTheDocument();

		// Close overlay -> flushes opened + sessionEnded
		currentPageState = {};

		await vi.waitFor(() =>
			expect(recordReadingEvents).toHaveBeenCalledTimes(1),
		);
		const events = vi.mocked(recordReadingEvents).mock.calls[0]?.[1] ?? [];
		const openedEvents = events.filter((e) => e.event?.case === "opened");
		expect(openedEvents).toHaveLength(1);
		expect(openedEvents[0]?.event?.value).toMatchObject({
			articleId: resolvedOpenId,
			surface: ReadingSurface.GALLERY,
		});

		await vi.waitFor(() =>
			expect(onArticlesRead).toHaveBeenCalledWith([resolvedOpenId]),
		);
		expect(readTodayQueue.isQueued(resolvedOpenId)).toBe(false);
	});

	it("toggles Read today / In Read today from the reader action cluster", async () => {
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Toggle queue body.</p>",
			article_id: "art-toggle-1",
		});
		vi.mocked(queueArticle).mockResolvedValueOnce({
			outcome: QueueArticleOutcome.QUEUED,
			items: [
				{
					articleId: "art-toggle-1",
					title: "Toggle Article",
					url: "https://example.com/toggle-1",
					sourceName: "Source",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 3600_000),
				},
			],
			cap: 7,
		});

		await render(ArticleReaderOverlay);

		openReaderOverlay({
			surface: ReadingSurface.OTHER,
			items: [
				{
					articleId: "art-toggle-1",
					url: "https://example.com/toggle-1",
					title: "Toggle Article",
				},
			],
			currentIndex: 0,
		});

		await expect
			.element(testPage.getByText("Toggle queue body."))
			.toBeInTheDocument();

		await openMore();
		const toggleBtn = testPage.getByTestId("read-today-toggle-button");
		await expect.element(toggleBtn).toHaveAccessibleName("Read today");

		await toggleBtn.click();

		await expect
			.element(toggleBtn)
			.toHaveAccessibleName("Remove from Read today");
		expect(queueArticle).toHaveBeenCalledWith(expect.anything(), {
			articleId: "art-toggle-1",
			surface: ReadingSurface.OTHER,
		});

		await toggleBtn.click();

		await expect.element(toggleBtn).toHaveAccessibleName("Read today");
		expect(unqueueArticle).toHaveBeenCalledWith(expect.anything(), {
			articleId: "art-toggle-1",
		});
	});

	it("reaches every control at 360px, directly or behind More, with 44px targets and no overflow", async () => {
		await testPage.viewport(360, 800);
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Mobile bar layout test.</p>",
			article_id: "art-bar-1",
		});
		vi.mocked(queueArticle).mockResolvedValueOnce({
			outcome: QueueArticleOutcome.QUEUED,
			items: [
				{
					articleId: "art-bar-1",
					title: "Article 1",
					url: "https://example.com/bar-1",
					sourceName: "Source",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 3600_000),
				},
			],
			cap: 7,
		});

		await render(ArticleReaderOverlay);

		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: [
				{
					articleId: "art-bar-1",
					url: "https://example.com/bar-1",
					title: "Article 1",
				},
				{
					articleId: "art-bar-2",
					url: "https://example.com/bar-2",
					title: "Article 2",
				},
			],
			currentIndex: 0,
			onMarkAsRead: vi.fn(),
		});

		await expect
			.element(testPage.getByText("Mobile bar layout test."))
			.toBeInTheDocument();

		const bar = document.querySelector<HTMLElement>("header.overlay-bar");
		expect(bar).not.toBeNull();
		if (bar) {
			expect(bar.scrollWidth).toBeLessThanOrEqual(bar.clientWidth);
		}

		await openMore();
		const controls = [
			testPage.getByTestId("reader-overlay-close").element(),
			testPage.getByTestId("reader-prev-button").element(),
			testPage.getByTestId("reader-next-button").element(),
			testPage.getByTestId("reader-mark-read-button").element(),
			testPage.getByTestId("read-today-toggle-button").element(),
			testPage.getByTestId("fetch-button").element(),
			testPage.getByTestId("translate-button").element(),
			testPage.getByTestId("summarize-button").element(),
			testPage.getByRole("link", { name: "Open original" }).element(),
		];

		for (const el of controls) {
			const rect = el.getBoundingClientRect();
			expect(rect.width).toBeGreaterThanOrEqual(36);
			expect(rect.height).toBeGreaterThanOrEqual(44);
			expect(rect.right).toBeLessThanOrEqual(360);
		}

		await openMore();
		await testPage.getByTestId("read-today-toggle-button").click();
		await expect
			.element(testPage.getByTestId("read-today-toggle-button"))
			.toHaveAccessibleName("Remove from Read today");
	});

	it("moves between articles on a bare arrow key but leaves modified arrows alone", async () => {
		mockGetFeedContent.mockResolvedValue({ content: "<p>Keys test.</p>" });
		await render(ArticleReaderOverlay);
		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: [1, 2, 3].map((n) => ({
				url: `https://example.com/keys-${n}`,
				title: `Keys ${n}`,
			})),
			currentIndex: 1,
		});
		const heading = testPage.getByRole("heading", { level: 1 });
		await expect.element(heading).toHaveTextContent("Keys 2");

		const press = (key: string, modifier: KeyboardEventInit = {}) => {
			const event = new KeyboardEvent("keydown", {
				key,
				...modifier,
				cancelable: true,
			});
			window.dispatchEvent(event);
			return event.defaultPrevented;
		};
		expect(press("ArrowRight", { shiftKey: true })).toBe(false);
		expect(press("ArrowLeft", { altKey: true })).toBe(false);
		expect(press("ArrowLeft", { metaKey: true })).toBe(false);
		expect(press("ArrowRight", { ctrlKey: true })).toBe(false);
		await expect.element(heading).toHaveTextContent("Keys 2");

		expect(press("ArrowRight")).toBe(true);
		await expect.element(heading).toHaveTextContent("Keys 3");
	});

	it("shows full-queue error without calling queueArticle when remainingSlots is 0", async () => {
		const targetId = "01938e82-7c00-7a7b-9b10-000000000555";
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: Array.from({ length: 6 }, (_, i) => ({
				articleId: `01938e82-7c00-7a7b-9b10-00000000060${i}`,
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
		await readTodayQueue.refresh();
		readTodayQueue.setPendingQueueCount(1);
		expect(readTodayQueue.remainingSlots).toBe(0);

		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Full queue test body.</p>",
			article_id: targetId,
		});

		await render(ArticleReaderOverlay);

		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: [
				{
					articleId: targetId,
					url: "https://example.com/full-queue-article",
					title: "Unqueued Article",
				},
			],
			currentIndex: 0,
		});

		await expect
			.element(testPage.getByText("Full queue test body."))
			.toBeInTheDocument();

		await openMore();
		const toggleBtn = testPage.getByTestId("read-today-toggle-button");
		await toggleBtn.click();

		expect(queueArticle).not.toHaveBeenCalled();
		await expect
			.element(
				testPage.getByText("Read today is full (7). Read or remove one first."),
			)
			.toBeInTheDocument();
	});

	it("shows a late Read today failure on the article it was for, and on no other", async () => {
		const ids = [1, 2].map((n) => `01938e82-7c00-7a7b-9b10-00000000070${n}`);
		mockGetFeedContent.mockImplementation(async (url: string) => ({
			content: `<p>Body of ${url}</p>`,
			article_id: ids[Number(url.slice(-1)) - 1],
		}));
		const answer = Promise.withResolvers<never>();
		vi.mocked(queueArticle).mockReturnValueOnce(answer.promise);
		await render(ArticleReaderOverlay);
		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: ids.map((articleId, i) => ({
				articleId,
				url: `https://example.com/late-${i + 1}`,
				title: `Late ${i + 1}`,
			})),
			currentIndex: 0,
		});
		await openMore();
		const toggle = testPage.getByTestId("read-today-toggle-button");
		await toggle.click();
		await testPage.getByTestId("reader-next-button").click();
		await expect
			.element(testPage.getByRole("heading", { level: 1 }))
			.toHaveTextContent("Late 2");
		await openMore();
		await expect.element(toggle).toBeEnabled();

		answer.reject(new Error("down"));
		await new Promise((resolve) => setTimeout(resolve, 50));
		const error = testPage.getByTestId("reader-queue-error");
		await expect.element(error).not.toBeInTheDocument();

		await testPage.getByTestId("reader-prev-button").click();
		await expect
			.element(error)
			.toHaveTextContent("Could not add to Read today.");
	});

	it("hands a Read today failure on when the reader closed before it came", async () => {
		const id = "01938e82-7c00-7a7b-9b10-000000000711";
		mockGetFeedContent.mockResolvedValue({
			content: "<p>Closing body.</p>",
			article_id: id,
		});
		const answer = Promise.withResolvers<never>();
		vi.mocked(queueArticle).mockReturnValueOnce(answer.promise);
		await render(ArticleReaderOverlay);
		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: [
				{ articleId: id, url: "https://example.com/c", title: "Closed early" },
			],
			currentIndex: 0,
		});
		await openMore();
		await testPage.getByTestId("read-today-toggle-button").click();
		currentPageState = {};
		await expect
			.element(testPage.getByTestId("reader-overlay"))
			.not.toBeInTheDocument();
		expect(readTodayQueue.pendingNotice).toBeNull();

		answer.reject(new Error("down"));

		await vi.waitFor(() =>
			expect(readTodayQueue.pendingNotice).toBe(
				"Closed early: Could not add to Read today.",
			),
		);
	});

	it("treats UNSPECIFIED outcome from queueArticle as a failure in reader toggle", async () => {
		const targetId = "01938e82-7c00-7a7b-9b10-000000000556";
		vi.mocked(queueArticle).mockResolvedValueOnce({
			outcome: QueueArticleOutcome.UNSPECIFIED,
			items: [],
			cap: 7,
		});
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Unspecified outcome body.</p>",
			article_id: targetId,
		});

		await render(ArticleReaderOverlay);

		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: [
				{
					articleId: targetId,
					url: "https://example.com/unspecified-article",
					title: "Unspecified Article",
				},
			],
			currentIndex: 0,
		});

		await expect
			.element(testPage.getByText("Unspecified outcome body."))
			.toBeInTheDocument();

		await openMore();
		const toggleBtn = testPage.getByTestId("read-today-toggle-button");
		await toggleBtn.click();

		await expect
			.element(testPage.getByText("Could not add to Read today."))
			.toBeInTheDocument();
	});

	it("renders the editorial rail with excerpt on wide viewports and omits it on narrow viewports", async () => {
		mockGetFeedContent.mockResolvedValue({
			content: "<p>Wide desktop article body.</p>",
			article_id: "art-rail-1",
		});

		await testPage.viewport(1440, 900);
		const { unmount } = await render(ArticleReaderOverlay);

		openReaderOverlay({
			surface: ReadingSurface.OTHER,
			items: [
				{
					articleId: "art-rail-1",
					url: "https://example.com/rail-article",
					title: "Rail Article",
					excerpt: "Editorial excerpt summary for the rail.",
				},
			],
			currentIndex: 0,
		});

		const rail = testPage.getByTestId("article-rail");
		await expect.element(rail).toBeVisible();
		await expect
			.element(rail.getByText("Editorial excerpt summary for the rail."))
			.toBeVisible();
		await expect.element(rail.getByText("example.com")).toBeVisible();

		await testPage.viewport(390, 844);
		await expect.element(rail).not.toBeInTheDocument();

		currentPageState = {};
		await unmount();
	});

	it.each([
		["Japanese text", `<p>${"記事の本文、です。".repeat(400)}</p>`, "6 min"],
		["English text", `<p>${"word ".repeat(1200)}</p>`, "5 min"],
		[
			"mixed text",
			`<p>${"漢字とかな".repeat(200)} ${"word ".repeat(480)}</p>`,
			"4 min",
		],
	])("estimates the reading time of %s", async (_name, content, minutes) => {
		await testPage.viewport(1440, 900);
		mockGetFeedContent.mockResolvedValue({ content, article_id: "art-time" });
		await render(ArticleReaderOverlay);
		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: [{ url: "https://example.com/time", title: "Time" }],
			currentIndex: 0,
		});
		await expect
			.element(testPage.getByTestId("article-rail"))
			.toMatchTextContent(minutes);
	});

	it("triggers prefetch for the next 2 articles when opened on a list", async () => {
		const triggerSpy = vi.spyOn(articlePrefetcher, "triggerPrefetch");
		mockGetFeedContent.mockResolvedValue({
			content: "<p>First article body.</p>",
			article_id: "art-1",
		});

		const { unmount } = await render(ArticleReaderOverlay);

		openReaderOverlay({
			surface: ReadingSurface.OTHER,
			items: [
				{
					articleId: "art-1",
					url: "https://example.com/1",
					title: "First",
				},
				{
					articleId: "art-2",
					url: "https://example.com/2",
					title: "Second",
				},
				{
					articleId: "art-3",
					url: "https://example.com/3",
					title: "Third",
				},
			],
			currentIndex: 0,
		});

		await vi.waitFor(() => expect(triggerSpy).toHaveBeenCalled());
		expect(triggerSpy).toHaveBeenCalledWith(
			[
				{ normalizedUrl: "https://example.com/1" },
				{ normalizedUrl: "https://example.com/2" },
				{ normalizedUrl: "https://example.com/3" },
			],
			0,
			2,
		);

		currentPageState = {};
		await unmount();
		triggerSpy.mockRestore();
	});

	it("seeds AI SUMMARY immediately from initialSummary without rendering Excerpt, resets on navigation, and clears on re-fetch", async () => {
		mockGetFeedContent
			.mockResolvedValueOnce({
				content: "<p>First seeded body.</p>",
				article_id: "art-seed-1",
			})
			.mockResolvedValueOnce({
				content: "<p>Refetched first body.</p>",
				article_id: "art-seed-1",
			})
			.mockResolvedValueOnce({
				content: "<p>Second unseeded body.</p>",
				article_id: "art-seed-2",
			});

		await testPage.viewport(1440, 900);
		const { unmount } = await render(ArticleReaderOverlay);

		openReaderOverlay({
			surface: ReadingSurface.OTHER,
			items: [
				{
					articleId: "art-seed-1",
					url: "https://example.com/seed-1",
					title: "Seeded Article",
					excerpt: null,
					fallbackDescription: null,
					initialSummary: "既存の日本語要約が最初から表示されます。",
				},
				{
					articleId: "art-seed-2",
					url: "https://example.com/seed-2",
					title: "Unseeded Article",
					excerpt: null,
					fallbackDescription: null,
					initialSummary: null,
				},
			],
			currentIndex: 0,
		});

		const rail = testPage.getByTestId("article-rail");
		await expect.element(rail).toBeVisible();
		const summary = testPage.getByTestId("ai-summary");
		await expect
			.element(summary)
			.toMatchTextContent("既存の日本語要約が最初から表示されます。");
		await expect
			.element(rail.getByRole("heading", { name: /^excerpt$/i }))
			.not.toBeInTheDocument();
		await expect
			.element(summary.getByTestId("summary-speech-button"))
			.toBeVisible();
		await expect
			.element(testPage.getByTestId("summarize-button"))
			.toHaveAccessibleName("Hide summary");
		await expect
			.element(summary.getByRole("button", { name: "Summarize again" }))
			.toBeVisible();
		expect(mockStreamSummarize).not.toHaveBeenCalled();

		// Re-fetch clears the seeded summary and does not re-seed the stale summary
		await rail.getByTestId("fetch-button").click();
		await expect
			.element(testPage.getByText("Refetched first body."))
			.toBeInTheDocument();
		await expect
			.element(testPage.getByTestId("ai-summary"))
			.not.toBeInTheDocument();

		// Navigating to an unseeded item keeps AI SUMMARY hidden
		await testPage.getByTestId("reader-next-button").click();
		await expect
			.element(testPage.getByText("Second unseeded body."))
			.toBeInTheDocument();
		await expect
			.element(testPage.getByTestId("ai-summary"))
			.not.toBeInTheDocument();

		currentPageState = {};
		await unmount();
	});

	it("keeps distinct RSS Excerpt alongside AI SUMMARY, but hides Excerpt when it duplicates AI SUMMARY", async () => {
		mockGetFeedContent.mockResolvedValue({
			content: "<p>Editorial rail dedupe body.</p>",
			article_id: "art-dedupe-1",
		});

		await testPage.viewport(1440, 900);
		const { unmount } = await render(ArticleReaderOverlay);

		// Case 1: distinct English RSS excerpt + Japanese AI summary -> both visible
		openReaderOverlay({
			surface: ReadingSurface.OTHER,
			items: [
				{
					articleId: "art-dedupe-1",
					url: "https://example.com/dedupe-1",
					title: "Distinct Excerpt",
					excerpt: "Original English RSS excerpt from publisher.",
					initialSummary: "日本語の AI 要約テキスト。",
				},
				{
					articleId: "art-dedupe-2",
					url: "https://example.com/dedupe-2",
					title: "Duplicate Excerpt",
					excerpt: "同じ日本語要約テキスト。\n  二文目です。",
					initialSummary: "同じ日本語要約テキスト。 二文目です。",
				},
			],
			currentIndex: 0,
		});

		const rail = testPage.getByTestId("article-rail");
		await expect.element(rail).toBeVisible();
		await expect
			.element(rail.getByRole("heading", { name: /^excerpt$/i }))
			.toBeVisible();
		await expect
			.element(rail.getByText("Original English RSS excerpt from publisher."))
			.toBeVisible();
		await expect
			.element(testPage.getByTestId("ai-summary"))
			.toMatchTextContent("日本語の AI 要約テキスト。");

		// Case 2: Excerpt duplicates AI SUMMARY (modulo whitespace) -> Excerpt hidden
		await testPage.getByTestId("reader-next-button").click();
		await expect
			.element(testPage.getByTestId("ai-summary"))
			.toMatchTextContent("同じ日本語要約テキスト。 二文目です。");
		await expect
			.element(rail.getByRole("heading", { name: /^excerpt$/i }))
			.not.toBeInTheDocument();

		currentPageState = {};
		await unmount();
	});

	it("notifies onArticleIdResolved when open, navigate, or replace hydrates missing articleIds from articlePrefetcher", async () => {
		const cachedOpenId = "01938e82-7c00-7a7b-9b10-000000000301";
		const cachedNextId = "01938e82-7c00-7a7b-9b10-000000000302";
		const cachedReplaceId = "01938e82-7c00-7a7b-9b10-000000000303";

		const onArticleIdResolved = vi.fn();

		articlePrefetcher.seedCache(
			"https://example.com/cached-open",
			"<p>Cached open body</p>",
			cachedOpenId,
			null,
		);

		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: [
				{
					articleId: null,
					url: "https://example.com/cached-open",
					title: "Cached Open",
				},
				{
					articleId: null,
					url: "https://example.com/cached-next",
					title: "Cached Next",
				},
			],
			currentIndex: 0,
			onArticleIdResolved,
		});

		expect(onArticleIdResolved).toHaveBeenCalledWith(
			"https://example.com/cached-open",
			cachedOpenId,
		);

		// Simulate prefetch completing while overlay is open, then navigating Next
		articlePrefetcher.seedCache(
			"https://example.com/cached-next",
			"<p>Cached next body</p>",
			cachedNextId,
			null,
		);
		navigateReaderOverlay(1);

		expect(onArticleIdResolved).toHaveBeenCalledWith(
			"https://example.com/cached-next",
			cachedNextId,
		);

		// Simulate replaceReaderOverlayItems after Mark as Read with a prefetched item
		articlePrefetcher.seedCache(
			"https://example.com/cached-replace",
			"<p>Cached replace body</p>",
			cachedReplaceId,
			null,
		);
		replaceReaderOverlayItems(
			[
				{
					articleId: null,
					url: "https://example.com/cached-replace",
					title: "Cached Replace",
				},
			],
			0,
			"https://example.com/cached-next",
		);

		expect(onArticleIdResolved).toHaveBeenCalledWith(
			"https://example.com/cached-replace",
			cachedReplaceId,
		);

		currentPageState = {};
	});

	it("keeps Translate in the action row at both widths, streaming XSS-safe inline translation and toggling original/translation", async () => {
		mockGetFeedContent.mockResolvedValue({
			content: "<p>Original English article paragraph.</p>",
			article_id: "art-tr-desktop",
		});

		mockStreamTranslate.mockImplementation(
			(
				_transport: unknown,
				_options: unknown,
				updateState: (text: string) => void,
				_rendererOptions: unknown,
				onComplete?: (result: unknown) => void,
			) => {
				updateState(
					"最初の翻訳段落です。<script>window.__xss=1</script>\n\n二番目の翻訳段落です。",
				);
				onComplete?.({
					articleId: "art-tr-desktop",
					wasCached: false,
					targetLanguage: "ja",
				});
				return new AbortController();
			},
		);

		await testPage.viewport(1440, 900);
		const { unmount } = await render(ArticleReaderOverlay);

		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: [
				{
					articleId: "art-tr-desktop",
					url: "https://example.com/tr-desktop",
					title: "Desktop Translate Story",
				},
			],
			currentIndex: 0,
		});

		await expect
			.element(testPage.getByText("Original English article paragraph."))
			.toBeInTheDocument();

		const rail = testPage.getByTestId("article-rail");
		await expect.element(rail).toBeVisible();

		// The side column is wide enough to write in.
		const railRect = rail.element().getBoundingClientRect();
		expect(railRect.width).toBeGreaterThanOrEqual(256);

		const orderOf = () =>
			Array.from(
				testPage.getByRole("group", { name: "Article actions" }).element()
					.children,
			).map((el) => el.getAttribute("data-testid") ?? el.textContent?.trim());
		expect(orderOf()).toEqual([
			"summarize-button",
			"translate-button",
			"Open original",
		]);

		// Click Translate -> streams inline translation into article body
		const translateBtn = testPage.getByTestId("translate-button");
		await expect.element(translateBtn).toHaveTextContent("Translate");
		await translateBtn.click();

		await expect
			.element(testPage.getByTestId("article-translation-banner"))
			.toBeVisible();
		const translationBody = testPage.getByTestId("article-translation-body");
		await expect.element(translationBody).toBeVisible();
		await expect
			.element(translationBody)
			.toMatchTextContent("最初の翻訳段落です。");
		await expect
			.element(translationBody)
			.toMatchTextContent("二番目の翻訳段落です。");
		// XSS script tag must be rendered as literal text, never executed as <script> element
		expect(translationBody.element().querySelector("script")).toBeNull();

		// Clicking Show original toggles back to original without re-invoking stream
		await expect.element(translateBtn).toHaveTextContent("Show original");
		await translateBtn.click();
		await expect
			.element(testPage.getByText("Original English article paragraph."))
			.toBeInTheDocument();
		await expect.element(translateBtn).toHaveTextContent("Show translation");
		expect(mockStreamTranslate).toHaveBeenCalledTimes(1);

		// Clicking Show translation restores translated view, and Re-translate passes forceRefresh=true
		await translateBtn.click();
		await testPage.getByTestId("translation-retranslate").click();
		expect(mockStreamTranslate).toHaveBeenCalledTimes(2);
		expect(mockStreamTranslate.mock.calls[1]?.[1]).toEqual(
			expect.objectContaining({ forceRefresh: true, targetLanguage: "ja" }),
		);

		// On a narrow screen the same row gains More.
		await testPage.viewport(390, 844);
		await expect
			.element(testPage.getByTestId("article-rail"))
			.not.toBeInTheDocument();
		expect(orderOf()).toEqual([
			"summarize-button",
			"translate-button",
			"Open original",
			"More",
		]);

		const mobileTranslateBtn = testPage.getByTestId("translate-button");
		await expect.element(mobileTranslateBtn).toBeVisible();
		await expect
			.element(mobileTranslateBtn)
			.toHaveAttribute("aria-pressed", "true");

		// Pressing it again toggles back to the original
		await mobileTranslateBtn.click();
		await expect
			.element(mobileTranslateBtn)
			.toHaveAttribute("aria-pressed", "false");
		await expect
			.element(testPage.getByText("Original English article paragraph."))
			.toBeInTheDocument();

		currentPageState = {};
		await unmount();
	});

	describe("in the middle of a long article", () => {
		const ID = "01938e82-7c00-7a7b-9b10-000000000901";

		async function openMidArticle(scrollTop = 2000): Promise<HTMLElement> {
			await testPage.viewport(390, 800);
			mockGetFeedContent.mockResolvedValue({
				content: "<p>A long paragraph.</p>".repeat(150),
				article_id: ID,
			});
			await render(ArticleReaderOverlay);
			openReaderOverlay({
				surface: ReadingSurface.GALLERY,
				items: [
					{ articleId: ID, url: "https://example.com/long", title: "Long" },
				],
				currentIndex: 0,
			});
			await expect
				.element(testPage.getByTestId("article-content-surface"))
				.toBeInTheDocument();
			const scroller = testPage
				.getByTestId("reader-overlay-body")
				.element() as HTMLElement;
			scroller.scrollTop = scrollTop;
			await vi.waitFor(() => expect(scroller.scrollTop).toBe(scrollTop));
			return scroller;
		}

		const isOnScreen = (el: Element) => {
			const { top, bottom, left, right } = el.getBoundingClientRect();
			return el.contains(
				document.elementFromPoint((left + right) / 2, (top + bottom) / 2),
			);
		};

		const streamsSummary = (
			finish: (calls: {
				update: (chunk: string) => void;
				complete: (result: unknown) => void;
				fail: (error: Error) => void;
			}) => void,
		) =>
			mockStreamSummarize.mockImplementationOnce(
				(
					_transport: unknown,
					_options: unknown,
					update: (chunk: string) => void,
					_rendererOptions: unknown,
					complete: (result: unknown) => void,
					fail: (error: Error) => void,
				) => {
					finish({ update, complete, fail });
					return new AbortController();
				},
			);

		// The row under the title is off screen here, so the back row offers the same actions.
		async function pressFromBackRow(name: string) {
			await testPage.getByRole("button", { name: "More actions" }).click();
			await testPage
				.getByRole("group", { name: "All article actions" })
				.getByRole("button", { name, exact: true })
				.click();
		}

		it("reaches every action from the back row once the row has scrolled away", async () => {
			const scroller = await openMidArticle();

			await testPage.getByRole("button", { name: "More actions" }).click();
			const panel = testPage.getByRole("group", {
				name: "All article actions",
			});
			for (const name of [
				"Summarize",
				"Translate",
				"Read today",
				"Fetch again",
			]) {
				await expect
					.element(panel.getByRole("button", { name, exact: true }))
					.toBeVisible();
			}
			await expect
				.element(panel.getByRole("link", { name: "Open original" }))
				.toBeVisible();

			await userEvent.keyboard("{Escape}");
			await expect.element(panel).not.toBeInTheDocument();
			expect(testPage.getByTestId("reader-overlay").query()).not.toBeNull();

			scroller.scrollTop = 0;
			await expect
				.element(testPage.getByRole("button", { name: "More actions" }))
				.not.toBeInTheDocument();
		});

		it("does not swallow Escape after More was left open through a rotation", async () => {
			await openMidArticle(0);
			await openMore();

			await testPage.viewport(1280, 800);
			await expect
				.element(testPage.getByTestId("article-rail"))
				.toBeInTheDocument();
			const back = vi.spyOn(history, "back").mockImplementation(() => {});
			await userEvent.keyboard("{Escape}");

			expect(back).toHaveBeenCalledTimes(1);
			back.mockRestore();
		});

		it("leaves room for the focus ring in the side column", async () => {
			await openMidArticle(0);
			await testPage.viewport(1280, 800);
			const rail = testPage.getByTestId("article-rail");
			await expect.element(rail).toBeInTheDocument();
			const control = rail.getByRole("button", { name: "Surprise" }).element();

			const gap =
				control.getBoundingClientRect().left -
				rail.element().getBoundingClientRect().left;
			expect(gap).toBeGreaterThanOrEqual(3);
		});

		it("shows a failed Read today add where the reader is", async () => {
			vi.mocked(queueArticle).mockRejectedValueOnce(new Error("down"));
			await openMidArticle();

			await pressFromBackRow("Read today");

			const error = testPage.getByText("Could not add to Read today.");
			await expect.element(error).toBeInTheDocument();
			expect(isOnScreen(error.element())).toBe(true);
		});

		it("offers the way to a summary that landed off screen", async () => {
			streamsSummary(({ update, complete }) => {
				update("A short summary.");
				complete({});
			});
			await openMidArticle();

			await pressFromBackRow("Summarize");

			const goThere = testPage.getByRole("button", { name: "Show summary" });
			await expect.element(goThere).toBeInTheDocument();
			expect(isOnScreen(goThere.element())).toBe(true);

			await goThere.click();
			await vi.waitFor(() =>
				expect(
					isOnScreen(testPage.getByText("A short summary.").element()),
				).toBe(true),
			);
			await expect.element(goThere).not.toBeInTheDocument();
		});

		it("says a summary failed when its error landed off screen", async () => {
			streamsSummary(({ fail }) => fail(new Error("Model refused")));
			await openMidArticle();

			await pressFromBackRow("Summarize");

			const notice = testPage.getByTestId("reader-summary-notice");
			await expect
				.element(notice)
				.toMatchTextContent("Could not summarize this article.");
			expect(isOnScreen(notice.element())).toBe(true);
		});

		it("adds no pointer to a summary that is already on screen", async () => {
			streamsSummary(({ update, complete }) => {
				update("A short summary.");
				complete({});
			});
			const scroller = await openMidArticle(0);

			await testPage.getByTestId("summarize-button").click();
			await expect
				.element(testPage.getByText("A short summary."))
				.toBeVisible();
			await new Promise((resolve) => setTimeout(resolve, 100));
			scroller.scrollTop = 2000;
			await new Promise((resolve) => setTimeout(resolve, 100));

			expect(
				testPage.getByRole("button", { name: "Show summary" }).query(),
			).toBeNull();
		});

		it("returns to the same place in the original after reading the translation", async () => {
			mockStreamTranslate.mockImplementationOnce(
				(
					_transport: unknown,
					_options: unknown,
					update: (chunk: string) => void,
					_rendererOptions: unknown,
					complete: (result: unknown) => void,
				) => {
					update("Translated paragraph.");
					complete({ targetLanguage: "ja" });
					return new AbortController();
				},
			);
			const scroller = await openMidArticle();

			await pressFromBackRow("Translate");
			await expect
				.element(testPage.getByTestId("article-translation-body"))
				.toBeInTheDocument();
			expect(scroller.scrollTop).toBeLessThan(500);

			await testPage.getByTestId("translation-show-original").click();
			await vi.waitFor(() => expect(scroller.scrollTop).toBe(2000));
		});
	});

	it("offers Summarize again for a summary whose article body did not load", async () => {
		mockGetFeedContent.mockRejectedValue(new Error("down"));
		await render(ArticleReaderOverlay);

		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: [
				{
					articleId: "art-kept",
					url: "https://example.com/kept",
					title: "Kept",
					initialSummary: "A summary made earlier.",
				},
			],
			currentIndex: 0,
		});

		await expect
			.element(testPage.getByTestId("article-content-failed"))
			.toBeInTheDocument();
		await expect
			.element(testPage.getByRole("button", { name: "Summarize again" }))
			.toBeEnabled();
	});

	it("draws a line under a saved excerpt, on the original only", async () => {
		const ID = "01938e82-7c00-7a7b-9b10-000000000777";
		vi.mocked(listArticleAnnotations).mockResolvedValue([
			{
				annotationId: "kept",
				articleId: ID,
				stance: AnnotationStance.INSIGHT,
				excerpt: "counts  instructions",
				note: "",
				createdAt: new Date(),
			},
		]);
		mockGetFeedContent.mockResolvedValue({
			content: "<p>Fuel <em>counts</em> instructions.</p>",
			article_id: ID,
		});
		mockStreamTranslate.mockImplementationOnce(
			(
				_transport: unknown,
				_options: unknown,
				update: (chunk: string) => void,
				_rendererOptions: unknown,
				complete: (result: unknown) => void,
			) => {
				update("Translated.");
				complete({ targetLanguage: "ja" });
				return new AbortController();
			},
		);
		const marked = () =>
			[...(CSS.highlights.get("yours") ?? [])].map((range) =>
				(range as Range).toString(),
			);

		await render(ArticleReaderOverlay);
		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: [{ articleId: ID, url: "https://example.com/m", title: "Marked" }],
			currentIndex: 0,
		});
		await vi.waitFor(() => expect(marked()).toEqual(["counts instructions"]));
		const surface = testPage.getByTestId("article-content-surface").element();
		expect(surface.querySelector("mark")).toBeNull();
		// Lower than the baseline, so that it clears the foot of Japanese letters.
		expect(
			getComputedStyle(
				surface.querySelector("em") as Element,
				"::highlight(yours)",
			).textUnderlineOffset,
		).toBe("6px");

		await testPage.getByTestId("translate-button").click();
		await vi.waitFor(() => expect(marked()).toEqual([]));

		await testPage.getByTestId("translation-show-original").click();
		await vi.waitFor(() => expect(marked()).toHaveLength(1));

		currentPageState = {};
		await vi.waitFor(() => expect(marked()).toEqual([]));
	});

	describe("reading-only summary restriction", () => {
		it("disables Summarize with an accessible note and keeps other actions usable when summary_unavailable is true", async () => {
			await testPage.viewport(390, 844);
			mockGetFeedContent.mockResolvedValue({
				content: "<p>Reading only body.</p>",
				article_id: "art-ro-1",
				summary_unavailable: true,
			});

			openReaderOverlay({
				surface: ReadingSurface.GALLERY,
				items: [
					{
						articleId: "art-ro-1",
						url: "https://example.com/reading-only",
						title: "Reading Only Article",
					},
				],
				currentIndex: 0,
			});

			const { unmount } = await render(ArticleReaderOverlay);

			await expect
				.element(testPage.getByText("Reading only body."))
				.toBeInTheDocument();

			const summarizeBtn = testPage.getByTestId("summarize-button");
			await expect.element(summarizeBtn).toBeVisible();
			await expect.element(summarizeBtn).toBeDisabled();

			const note = testPage.getByTestId("summarize-unavailable-note");
			await expect.element(note).toBeVisible();
			await expect
				.element(note)
				.toHaveTextContent("This source is for reading only.");
			const describedBy = summarizeBtn
				.element()
				.getAttribute("aria-describedby");
			expect(describedBy).toBeTruthy();
			expect(note.element().id).toBe(describedBy);

			await expect
				.element(testPage.getByTestId("translate-button"))
				.toBeEnabled();
			await expect
				.element(testPage.getByRole("link", { name: /open original/i }))
				.toBeVisible();
			expect(mockStreamSummarize).not.toHaveBeenCalled();

			currentPageState = {};
			await unmount();
		});

		it("shows the reading-only note from a cached prefetcher response without refetching", async () => {
			await testPage.viewport(1440, 900);
			mockGetFeedContent.mockResolvedValueOnce({
				content: "<p>Prefetched reading only body.</p>",
				article_id: "art-ro-cache",
				og_image_url: "",
				og_image_proxy_url: "",
				summary_unavailable: true,
			});
			await articlePrefetcher.ensureContent("https://example.com/ro-cached");
			mockGetFeedContent.mockClear();

			openReaderOverlay({
				surface: ReadingSurface.SWIPE,
				items: [
					{
						articleId: "art-ro-cache",
						url: "https://example.com/ro-cached",
						title: "Cached Reading Only",
					},
				],
				currentIndex: 0,
			});

			const { unmount } = await render(ArticleReaderOverlay);

			await expect
				.element(testPage.getByText("Prefetched reading only body."))
				.toBeInTheDocument();
			await expect
				.element(testPage.getByTestId("summarize-button"))
				.toBeDisabled();
			await expect
				.element(testPage.getByTestId("summarize-unavailable-note"))
				.toHaveTextContent("This source is for reading only.");
			expect(mockGetFeedContent).not.toHaveBeenCalled();
			expect(mockStreamSummarize).not.toHaveBeenCalled();

			currentPageState = {};
			await unmount();
		});

		it("disables Summarize with no retry when StreamSummarize returns a reading-only refusal", async () => {
			const { Code, ConnectError } = await import("@connectrpc/connect");
			await testPage.viewport(390, 844);
			mockGetFeedContent.mockResolvedValue({
				content: "<p>Body before refusal.</p>",
				article_id: "art-ro-refuse",
				summary_unavailable: false,
			});
			mockStreamSummarize.mockImplementationOnce(
				(
					_transport: unknown,
					_options: unknown,
					_update: unknown,
					_rendererOptions: unknown,
					_complete: unknown,
					fail: (error: Error) => void,
				) => {
					fail(
						new ConnectError(
							"reading only",
							Code.PermissionDenied,
							new Headers({ "X-Alt-Refusal": "reading-only" }),
						),
					);
					return new AbortController();
				},
			);

			openReaderOverlay({
				surface: ReadingSurface.GALLERY,
				items: [
					{
						articleId: "art-ro-refuse",
						url: "https://example.com/ro-refuse",
						title: "Refused Article",
					},
				],
				currentIndex: 0,
			});

			const { unmount } = await render(ArticleReaderOverlay);
			await expect
				.element(testPage.getByText("Body before refusal."))
				.toBeInTheDocument();

			const summarizeBtn = testPage.getByTestId("summarize-button");
			await summarizeBtn.click();

			await expect.element(summarizeBtn).toBeDisabled();
			await expect
				.element(summarizeBtn)
				.not.toHaveAccessibleName("Retry summarize");
			await expect
				.element(testPage.getByTestId("summarize-unavailable-note"))
				.toHaveTextContent("This source is for reading only.");
			expect(
				testPage.getByText("Could not summarize this article.").query(),
			).toBeNull();
			expect(mockStreamSummarize).toHaveBeenCalledTimes(1);

			currentPageState = {};
			await unmount();
		});
	});

	describe("the reader's own layout", () => {
		const ID = "01938e82-7c00-7a7b-9b10-000000000902";

		async function open(extra: Record<string, unknown> = {}) {
			mockGetFeedContent.mockResolvedValue({
				content: "<p>Layout body.</p>",
				article_id: ID,
			});
			await render(ArticleReaderOverlay);
			openReaderOverlay({
				surface: ReadingSurface.GALLERY,
				items: [
					{
						articleId: ID,
						url: "https://example.com/a",
						title: "First of two",
						publishedAt: "2020-01-05T00:00:00Z",
						...extra,
					},
					{ url: "https://example.org/b", title: "Second of two" },
				],
				currentIndex: 0,
			});
			await expect
				.element(testPage.getByText("Layout body."))
				.toBeInTheDocument();
		}

		it("says where Close goes, and where the article sits in the list", async () => {
			await testPage.viewport(390, 800);
			await open();

			const close = testPage.getByTestId("reader-overlay-close");
			await expect.element(close).toHaveTextContent("Gallery");
			await expect.element(close).toHaveAccessibleName("Back to Gallery");
			await expect.element(testPage.getByText("1 of 2")).toBeInTheDocument();
			await expect
				.element(testPage.getByTestId("article-masthead"))
				.toMatchTextContent("example.com · Jan 5, 2020");
		});

		it("moves the focus to the new title when Next or Previous reaches the end of the list", async () => {
			await testPage.viewport(390, 800);
			await open();

			await testPage.getByTestId("reader-next-button").click();
			await expect
				.element(
					testPage.getByRole("heading", { level: 1, name: "Second of two" }),
				)
				.toHaveFocus();

			await testPage.getByTestId("reader-prev-button").click();
			await expect
				.element(
					testPage.getByRole("heading", { level: 1, name: "First of two" }),
				)
				.toHaveFocus();
		});

		it("opens More as a disclosure that Escape closes without closing the reader", async () => {
			await testPage.viewport(360, 800);
			await open();
			const back = vi.spyOn(history, "back").mockImplementation(() => {});

			const more = testPage.getByRole("button", { name: "More", exact: true });
			await expect.element(more).toHaveAttribute("aria-expanded", "false");
			await more.click();
			await expect.element(more).toHaveAttribute("aria-expanded", "true");
			testPage.getByTestId("fetch-button").element().focus();

			await userEvent.keyboard("{Escape}");
			await expect.element(more).toHaveAttribute("aria-expanded", "false");
			expect(document.activeElement).toBe(more.element());
			expect(back).not.toHaveBeenCalled();

			await more.click();
			await testPage.getByText("Layout body.").click();
			await expect.element(more).toHaveAttribute("aria-expanded", "false");
			back.mockRestore();
		});

		it("hides and shows a summary without asking for another", async () => {
			await testPage.viewport(390, 800);
			await open({ initialSummary: "A seeded summary." });

			const toggle = testPage.getByTestId("summarize-button");
			await expect.element(toggle).toHaveAccessibleName("Hide summary");
			await expect
				.element(testPage.getByRole("heading", { name: "Summary by Alt" }))
				.toBeInTheDocument();

			await toggle.click();
			await expect
				.element(testPage.getByTestId("ai-summary"))
				.not.toBeInTheDocument();
			await expect.element(toggle).toHaveAccessibleName("Show summary");

			await toggle.click();
			await expect
				.element(testPage.getByTestId("ai-summary"))
				.toBeInTheDocument();
			expect(mockStreamSummarize).not.toHaveBeenCalled();
		});

		it("offers the next article of the list at the end", async () => {
			await testPage.viewport(390, 800);
			await open();

			const next = testPage.getByTestId("reader-next-article");
			await expect.element(next).toMatchTextContent("Second of two");
			await next.getByRole("button", { name: "Read next" }).click();
			await expect
				.element(testPage.getByRole("heading", { level: 1 }))
				.toHaveTextContent("Second of two");
		});

		it("keeps one takeaway form, and what was typed, through a rotation", async () => {
			await testPage.viewport(390, 800);
			await open();

			await testPage.getByRole("button", { name: "Insight" }).click();
			const note = testPage.getByRole("textbox", { name: "Your note" });
			await note.fill("Half a thought");

			await testPage.viewport(1440, 900);
			await expect
				.element(testPage.getByTestId("article-rail"))
				.toBeInTheDocument();
			expect(
				testPage.getByTestId("article-capture-bar").elements(),
			).toHaveLength(1);
			await expect.element(note).toHaveValue("Half a thought");
		});
	});
});
