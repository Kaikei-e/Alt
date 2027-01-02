import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { ReaderOverlayRouteState } from "#lib/reader/types.js";

let currentPageState = $state<{ reader?: ReaderOverlayRouteState }>({});
let currentPageURL = $state(new URL("http://localhost/today"));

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

const { pageData } = vi.hoisted(() => ({
	pageData: {} as { absentStacks?: string[] },
}));

vi.mock("$app/state", () => ({
	page: {
		get data() {
			return pageData;
		},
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

vi.mock("#lib/connect/reading.js", { spy: true });
vi.mock("#lib/connect/recap.js", { spy: true });
vi.mock("#lib/connect/transport-client.js", { spy: true });
vi.mock("#lib/api/client/articles.js", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		getFeedContentOnTheFlyClient: vi.fn().mockResolvedValue({
			content: "<p>Queued article content.</p>",
			article_id: "art-1",
		}),
		getArticleSourceURLClient: vi
			.fn()
			.mockResolvedValue({ url: "", title: "" }),
	};
});

import {
	AnnotationStance,
	getReadTodayQueue,
	hideTakeawayFromRevisit,
	listArticleAnnotations,
	listArticleConnections,
	listRevisitTakeaways,
	listThemes,
	RevisitReason,
	type RevisitTakeawayView,
	recordReadingEvents,
	resolveTakeawayQuestion,
	unqueueArticle,
} from "#lib/connect/reading.js";
import { getThreeDayRecap } from "#lib/connect/recap.js";
import { createClientTransport } from "#lib/connect/transport-client.js";
import ArticleReaderOverlay from "#lib/reader/ArticleReaderOverlay.svelte";
import { resetReaderOverlaySessions } from "#lib/reader/reader-overlay.svelte.js";
import { flushReadingEvents } from "#lib/reading/instrumentation.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import Page from "./+page.svelte";
import "../../layout.css";

async function settle(ms = 120) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

describe("/today page", () => {
	beforeEach(async () => {
		resetReaderOverlaySessions();
		readTodayQueue.reset();
		currentPageState = {};
		currentPageURL = new URL("http://localhost/today");
		mockPushState.mockClear();
		mockReplaceState.mockClear();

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

		vi.mocked(createClientTransport).mockReturnValue(
			{} as ReturnType<typeof createClientTransport>,
		);
		vi.mocked(getReadTodayQueue).mockReset();
		vi.mocked(listArticleAnnotations).mockReset();
		vi.mocked(listArticleAnnotations).mockResolvedValue([]);
		vi.mocked(listRevisitTakeaways).mockReset();
		vi.mocked(listRevisitTakeaways).mockResolvedValue({
			items: [],
			selectorVersion: 1,
			totalCount: 0,
			totalCountCapped: false,
		});
		vi.mocked(hideTakeawayFromRevisit).mockReset();
		vi.mocked(resolveTakeawayQuestion).mockReset();
		vi.mocked(unqueueArticle).mockReset();
		vi.mocked(unqueueArticle).mockResolvedValue(undefined);
		vi.mocked(listArticleConnections).mockReset().mockResolvedValue([]);
		vi.mocked(listThemes).mockReset().mockResolvedValue([]);
		vi.mocked(getThreeDayRecap)
			.mockReset()
			.mockRejectedValue(new Error("no recap"));
		delete pageData.absentStacks;
		await page.viewport(390, 844);
	});

	it("leads with the first queued article, lists the rest, and says how many were read", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [
				{
					articleId: "art-1",
					title: "First Queued Story",
					url: "https://news.example.com/first",
					sourceName: "News Daily",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 41 * 3600_000 + 1800_000),
				},
				{
					articleId: "art-2",
					title: "Second Queued Story",
					url: "https://tech.example.com/second",
					sourceName: "Tech Weekly",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 25 * 60_000),
				},
			],
			cap: 7,
			readCountSince: 4,
		});

		await render(Page);
		await settle();

		await expect
			.element(page.getByRole("heading", { level: 1, name: "Today" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("heading", { level: 2, name: /Read today/i }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("heading", { name: "First Queued Story" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("button", { name: "Read First Queued Story" }))
			.toBeVisible();
		await expect
			.element(page.getByTestId("today-queue-count"))
			.toHaveTextContent("2 of 7 articles");
		expect(page.getByTestId("today-queue-row").elements()).toHaveLength(2);

		await expect.element(page.getByText(/News Daily/)).toBeInTheDocument();
		await expect
			.element(page.getByText("First Queued Story"))
			.toBeInTheDocument();
		await expect.element(page.getByText(/41h left/)).toBeInTheDocument();

		await expect.element(page.getByText("Tech Weekly")).toBeInTheDocument();
		await expect
			.element(page.getByText("Second Queued Story"))
			.toBeInTheDocument();
		await expect.element(page.getByText("under 1h left")).toBeInTheDocument();

		await expect
			.element(page.getByTestId("today-read-count"))
			.toHaveTextContent("Articles read today: 4");
	});

	it("hides Articles read today: N when readCountSince is 0 and shows calm empty state with Swipe and Gallery links", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 0,
		});

		await render(Page);
		await settle();

		await expect.element(page.getByText("Nothing queued.")).toBeInTheDocument();
		await expect
			.element(page.getByText(/stay here for 48 hours/))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Open Swipe" }))
			.toHaveAttribute("href", "/feeds/swipe/visual-preview");
		await expect
			.element(page.getByRole("link", { name: "Gallery" }))
			.toHaveAttribute("href", "/feeds/visual-preview");
		expect(
			page.getByRole("link", { name: "Open Swipe" }).element().parentElement
				?.className,
		).toContain("a-btnrow");
		await expect
			.element(page.getByTestId("today-read-count"))
			.not.toBeInTheDocument();
	});

	it("opens the reader overlay with queue items as prev/next context on tap", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [
				{
					articleId: "art-1",
					title: "First Queued Story",
					url: "https://news.example.com/first",
					sourceName: "News Daily",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 10 * 3600_000),
				},
				{
					articleId: "art-2",
					title: "Second Queued Story",
					url: "https://tech.example.com/second",
					sourceName: "Tech Weekly",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 20 * 3600_000),
				},
			],
			cap: 7,
			readCountSince: 0,
		});

		await render(Page);
		await render(ArticleReaderOverlay);
		await settle();

		await page.getByRole("button", { name: "Read First Queued Story" }).click();

		const overlay = page.getByTestId("reader-overlay");
		await expect.element(overlay).toBeVisible();
		expect(currentPageURL.pathname).toBe("/articles/art-1");
		await expect.element(page.getByTestId("reader-next-button")).toBeEnabled();
		await expect.element(page.getByTestId("reader-prev-button")).toBeDisabled();
	});

	it("removes an item when Remove is clicked", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [
				{
					articleId: "art-1",
					title: "First Queued Story",
					url: "https://news.example.com/first",
					sourceName: "News Daily",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 10 * 3600_000),
				},
			],
			cap: 7,
			readCountSince: 0,
		});

		await render(Page);
		await settle();

		const removeBtn = page.getByRole("button", {
			name: /Remove First Queued Story/i,
		});
		const removeRect = removeBtn.element().getBoundingClientRect();
		expect(removeRect.width).toBeGreaterThanOrEqual(44);
		expect(removeRect.height).toBeGreaterThanOrEqual(44);
		await removeBtn.click();

		expect(unqueueArticle).toHaveBeenCalledWith(expect.anything(), {
			articleId: "art-1",
		});
		await expect.element(page.getByText("Nothing queued.")).toBeInTheDocument();
	});

	it("shows loading and error states and retries when Retry is clicked", async () => {
		vi.mocked(getReadTodayQueue)
			.mockRejectedValueOnce(new Error("Service unavailable"))
			.mockResolvedValueOnce({
				items: [
					{
						articleId: "art-recovered",
						title: "Recovered Story",
						url: "https://example.com/recovered",
						sourceName: "Example",
						imageUrl: "",
						queuedAt: new Date(),
						expiresAt: new Date(Date.now() + 12 * 3600_000),
					},
				],
				cap: 7,
				readCountSince: 1,
			});

		await render(Page);
		await settle();

		await expect.element(page.getByTestId("today-error")).toBeInTheDocument();
		const retryBtn = page.getByRole("button", { name: "Retry" });
		await expect.element(retryBtn).toBeInTheDocument();

		await retryBtn.click();
		await settle();

		await expect.element(page.getByText("Recovered Story")).toBeInTheDocument();
		await expect
			.element(page.getByTestId("today-read-count"))
			.toHaveTextContent("Articles read today: 1");
	});

	it("renders a one-shot pendingNotice from the queue store above the list and clears it", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [
				{
					articleId: "art-1",
					title: "First Queued Story",
					url: "https://news.example.com/first",
					sourceName: "News Daily",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 10 * 3600_000),
				},
			],
			cap: 7,
			readCountSince: 0,
		});

		readTodayQueue.setPendingNotice(
			'Could not add "Deferred Story" to Read today.',
		);

		await render(Page);
		await settle();

		const notice = page.getByRole("status").filter({
			hasText: 'Could not add "Deferred Story" to Read today.',
		});
		await expect.element(notice).toBeVisible();
		expect(readTodayQueue.pendingNotice).toBeNull();
	});

	function revisitFixture(
		overrides: Partial<RevisitTakeawayView> = {},
	): RevisitTakeawayView {
		return {
			annotationId: "01938e82-7c00-7a7b-9b20-000000000001",
			articleId: "01938e82-7c00-7a7b-9b10-200000000001",
			stance: AnnotationStance.INSIGHT,
			excerpt: "Memory arenas avoid fragmentation.",
			note: "Applies to projector batches",
			createdAt: new Date("2026-11-16T02:00:00Z"),
			articleTitle: "Arena allocators",
			articleUrl: "https://example.com/arena",
			themeIds: [],
			hiddenAt: null,
			resolvedAt: null,
			resolutionNote: "",
			reason: RevisitReason.SAVED_DAYS_AGO,
			daysSinceSaved: 12,
			relatedArticleId: "",
			relatedArticleTitle: "",
			...overrides,
		};
	}

	function mockRevisit(items: RevisitTakeawayView[], total = items.length) {
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 0,
		});
		vi.mocked(listRevisitTakeaways).mockResolvedValue({
			items,
			selectorVersion: 1,
			totalCount: total,
			totalCountCapped: false,
		});
	}

	it("renders revisit rows with factual reason lines, title, and a count linking to the takeaway index", async () => {
		mockRevisit(
			[
				revisitFixture(),
				revisitFixture({
					annotationId: "01938e82-7c00-7a7b-9b20-000000000002",
					stance: AnnotationStance.QUESTION,
					note: "Does it scale?",
					reason: RevisitReason.OPEN_QUESTION,
				}),
				revisitFixture({
					annotationId: "01938e82-7c00-7a7b-9b20-000000000003",
					reason: RevisitReason.RELATED_RECENT_READ,
					relatedArticleId: "01938e82-7c00-7a7b-9b10-200000000009",
					relatedArticleTitle: "Chip supply",
				}),
			],
			42,
		);

		await render(Page);
		await settle();

		expect(listRevisitTakeaways).toHaveBeenCalledWith(
			expect.anything(),
			expect.any(Date),
		);
		const section = page.getByTestId("today-recall-section");
		await expect.element(section).toBeInTheDocument();
		await expect
			.element(section.getByText("saved 12 days ago"))
			.toBeInTheDocument();
		await expect
			.element(section.getByText("Question", { exact: true }))
			.toBeInTheDocument();
		expect(section.getByText("open question").elements()).toHaveLength(0);
		// The question row has no reason, so it says when it was saved instead.
		expect(section.getByTestId("takeaway-saved").elements()).toHaveLength(1);
		await expect
			.element(section.getByText('related to "Chip supply"'))
			.toBeInTheDocument();
		await expect
			.element(section.getByText("Arena allocators").first())
			.toBeInTheDocument();
		const count = page.getByRole("link", { name: "All 42 takeaways" });
		await expect.element(count).toHaveAttribute("href", "/knowledge/takeaways");
	});

	it("shows the server days_since_saved once per row, with no second saved-ago line", async () => {
		mockRevisit([
			revisitFixture({
				daysSinceSaved: 12,
				createdAt: new Date(Date.now() - 3 * 24 * 3600_000),
			}),
		]);
		await render(Page);
		await settle();
		const section = page.getByTestId("today-recall-section");
		await expect
			.element(section.getByText("saved 12 days ago"))
			.toBeInTheDocument();
		expect(
			section.getByText(/saved \d+ days? ago|saved today/).elements(),
		).toHaveLength(1);
	});

	it("shows 500+ when the revisit count is capped and hides the section when there are no items", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 0,
		});
		vi.mocked(listRevisitTakeaways).mockResolvedValue({
			items: [revisitFixture()],
			selectorVersion: 1,
			totalCount: 500,
			totalCountCapped: true,
		});
		const view = await render(Page);
		await settle();
		await expect
			.element(page.getByRole("link", { name: "All 500+" }))
			.toBeInTheDocument();
		await view.unmount();

		mockRevisit([]);
		await render(Page);
		await settle();
		expect(page.getByTestId("today-recall-section").elements()).toHaveLength(0);
	});

	it("shows a quiet sentence and the count link when eligible takeaways exist but none are due", async () => {
		mockRevisit([], 4);
		await render(Page);
		await settle();
		const section = page.getByTestId("today-recall-section");
		await expect.element(section).toBeInTheDocument();
		await expect
			.element(section.getByText("Nothing to revisit today."))
			.toBeInTheDocument();
		await expect
			.element(section.getByRole("link", { name: /4/ }))
			.toHaveAttribute("href", "/knowledge/takeaways");
		expect(page.getByTestId("today-recall-row").elements()).toHaveLength(0);
	});

	it("reloads revisit when the reader overlay closes", async () => {
		mockRevisit([revisitFixture()]);
		await render(Page);
		await render(ArticleReaderOverlay);
		await settle();
		expect(listRevisitTakeaways).toHaveBeenCalledTimes(1);

		await page
			.getByTestId("today-recall-section")
			.getByRole("button", { name: "Arena allocators", exact: true })
			.click();
		await expect.element(page.getByTestId("reader-overlay")).toBeVisible();
		expect(listRevisitTakeaways).toHaveBeenCalledTimes(1);

		currentPageState = {};
		await settle();
		expect(listRevisitTakeaways).toHaveBeenCalledTimes(2);
	});

	it("ignores a stale revisit response that arrives after a row was hidden", async () => {
		const stale = revisitFixture();
		let releaseSecond: (
			v: Awaited<ReturnType<typeof listRevisitTakeaways>>,
		) => void = () => {};
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 0,
		});
		vi.mocked(listRevisitTakeaways)
			.mockResolvedValueOnce({
				items: [
					stale,
					revisitFixture({
						annotationId: "01938e82-7c00-7a7b-9b20-000000000002",
						articleTitle: "Other",
					}),
				],
				selectorVersion: 1,
				totalCount: 2,
				totalCountCapped: false,
			})
			.mockImplementationOnce(
				() =>
					new Promise<Awaited<ReturnType<typeof listRevisitTakeaways>>>(
						(resolve) => {
							releaseSecond = resolve;
						},
					),
			);
		vi.mocked(hideTakeawayFromRevisit).mockResolvedValue(undefined);
		await render(Page);
		await render(ArticleReaderOverlay);
		await settle();

		await page
			.getByTestId("today-recall-section")
			.getByRole("button", { name: "Arena allocators", exact: true })
			.click();
		currentPageState = {};
		await settle();
		await page
			.getByRole("button", { name: 'Hide "Arena allocators" from revisit' })
			.click();
		await settle();
		expect(page.getByTestId("today-recall-row").elements()).toHaveLength(1);

		releaseSecond({
			items: [stale],
			selectorVersion: 1,
			totalCount: 2,
			totalCountCapped: false,
		});
		await settle();
		expect(page.getByText("Arena allocators").elements()).toHaveLength(0);
	});

	it("says the takeaways could not be loaded and loads them again", async () => {
		mockRevisit([revisitFixture()]);
		vi.mocked(listRevisitTakeaways).mockRejectedValueOnce(
			new Error("upstream"),
		);

		await render(Page);

		const section = page.getByTestId("today-recall-section");
		await expect
			.element(section.getByText("Could not load takeaways."))
			.toBeInTheDocument();
		expect(section.getByText("Nothing to revisit today.").elements()).toEqual(
			[],
		);
		expect(page.getByTestId("today-recall-count").elements()).toHaveLength(0);

		await section.getByRole("button", { name: "Retry" }).click();

		await expect
			.element(section.getByText("Arena allocators").first())
			.toBeInTheDocument();
		expect(
			section.getByText("Could not load takeaways.").elements(),
		).toHaveLength(0);
	});

	it("keeps the rows on screen when a later reload fails", async () => {
		mockRevisit([revisitFixture()]);
		await render(Page);
		await render(ArticleReaderOverlay);
		await settle();
		vi.mocked(listRevisitTakeaways).mockRejectedValueOnce(
			new Error("upstream"),
		);

		await page
			.getByTestId("today-recall-section")
			.getByRole("button", { name: "Arena allocators", exact: true })
			.click();
		await expect.element(page.getByTestId("reader-overlay")).toBeVisible();
		currentPageState = {};
		await settle();

		expect(listRevisitTakeaways).toHaveBeenCalledTimes(2);
		expect(page.getByTestId("today-recall-row").elements()).toHaveLength(1);
	});

	it("opens a revisit row's article in the reader overlay with the revisit surface and item url/title", async () => {
		mockRevisit([revisitFixture()]);

		await render(Page);
		await render(ArticleReaderOverlay);
		await settle();

		await page
			.getByTestId("today-recall-section")
			.getByRole("button", { name: "Arena allocators", exact: true })
			.click();

		await expect.element(page.getByTestId("reader-overlay")).toBeVisible();
		expect(currentPageState.reader?.surface).toBe(ReadingSurface.TODAY_REVISIT);
		expect(currentPageState.reader?.article.url).toBe(
			"https://example.com/arena",
		);
		expect(currentPageState.reader?.article.title).toBe("Arena allocators");
	});

	it("opens queue rows with the today queue surface", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [
				{
					articleId: "art-1",
					title: "First Queued Story",
					url: "https://news.example.com/first",
					sourceName: "News Daily",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 10 * 3600_000),
				},
			],
			cap: 7,
			readCountSince: 0,
		});
		await render(Page);
		await render(ArticleReaderOverlay);
		await settle();
		await page.getByRole("button", { name: "Read First Queued Story" }).click();
		expect(currentPageState.reader?.surface).toBe(ReadingSurface.TODAY_QUEUE);
	});

	it("passes the first theme id to Ask Augur when the item has themes", async () => {
		mockRevisit([revisitFixture({ themeIds: ["theme-1", "theme-2"] })]);
		await render(Page);
		await settle();
		const link = page
			.getByTestId("today-recall-section")
			.getByRole("link", { name: "Ask Augur" });
		const href = link.element().getAttribute("href") ?? "";
		const params = new URL(href, "http://localhost").searchParams;
		expect(params.get("themeId")).toBe("theme-1");
		expect(params.get("q")).toBe("Applies to projector batches");
	});

	it("keeps the row until Hide resolves, then removes it and announces it", async () => {
		mockRevisit([revisitFixture()]);
		let finish: () => void = () => {};
		vi.mocked(hideTakeawayFromRevisit).mockImplementation(
			() => new Promise<void>((resolve) => (finish = resolve)),
		);
		await render(Page);
		await settle();

		await page
			.getByTestId("today-recall-section")
			.getByRole("button", { name: 'Hide "Arena allocators" from revisit' })
			.click();
		await settle();

		expect(hideTakeawayFromRevisit).toHaveBeenCalledWith(
			expect.anything(),
			"01938e82-7c00-7a7b-9b20-000000000001",
		);
		expect(page.getByTestId("today-recall-row").elements()).toHaveLength(1);

		finish();
		await settle();
		expect(page.getByTestId("today-recall-row").elements()).toHaveLength(0);
		const live = document.querySelector('[aria-live="polite"]');
		expect(live?.textContent?.trim()).toBe("Hidden from revisit");
	});

	/** Two presses on one spot of the screen, 120 ms apart, whatever is under it by then. */
	async function pressTwice(button: Element) {
		button.scrollIntoView({ block: "center" });
		const box = button.getBoundingClientRect();
		const press = () =>
			document
				.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2)
				?.dispatchEvent(
					new MouseEvent("click", { bubbles: true, cancelable: true }),
				);
		press();
		await settle();
		press();
		await settle();
	}

	function queueOf(count: number) {
		return {
			items: Array.from({ length: count }, (_, i) => ({
				articleId: `art-${i + 1}`,
				title: `Queued story ${i + 1}`,
				url: `https://news.example.com/${i + 1}`,
				sourceName: "News Daily",
				imageUrl: "",
				queuedAt: new Date(),
				expiresAt: new Date(Date.now() + 10 * 3600_000),
			})),
			cap: 7,
			readCountSince: 0,
		};
	}

	it("removes one article when Remove is pressed twice", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(3));
		await render(Page);
		await settle();

		await pressTwice(
			page
				.getByRole("button", { name: "Remove Queued story 1", exact: true })
				.element(),
		);

		expect(
			vi.mocked(unqueueArticle).mock.calls.map(([, input]) => input.articleId),
		).toEqual(["art-1"]);

		await settle(500);
		await page
			.getByRole("button", { name: "Remove Queued story 2", exact: true })
			.click();
		expect(unqueueArticle).toHaveBeenCalledTimes(2);
	});

	it("says on screen that a row far down the list could not be removed", async () => {
		await page.viewport(360, 400);
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(7));
		vi.mocked(unqueueArticle).mockRejectedValue(new Error("The line dropped"));
		await render(Page);
		await settle();

		const remove = page.getByRole("button", {
			name: "Remove Queued story 7",
			exact: true,
		});
		remove.element().scrollIntoView({ block: "center" });
		await remove.click();

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Could not remove the article. It is still queued.");
		await expect.element(page.getByRole("alert")).toBeInViewport();
		await expect.element(remove).toBeInViewport();
		expect(
			page
				.getByRole("alert")
				.element()
				.closest('[data-testid="today-queue-row"]')
				?.contains(remove.element()),
		).toBe(true);
	});

	it("sets the lead across a desktop screen", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(2));
		await render(Page);
		await settle();

		await expect
			.element(page.getByRole("heading", { name: "Queued story 1" }))
			.toHaveClass("t-lead--wide");
	});

	it("hides one takeaway when Hide is pressed twice", async () => {
		mockRevisit(
			[1, 2, 3].map((n) =>
				revisitFixture({
					annotationId: `note-${n}`,
					articleTitle: `Story ${n}`,
				}),
			),
		);
		vi.mocked(hideTakeawayFromRevisit).mockResolvedValue(undefined);
		await render(Page);
		await settle();

		await pressTwice(
			page
				.getByRole("button", { name: 'Hide "Story 1" from revisit' })
				.element(),
		);

		expect(
			vi.mocked(hideTakeawayFromRevisit).mock.calls.map(([, id]) => id),
		).toEqual(["note-1"]);
	});

	it("moves focus to the next row's title after Hide, and to the heading when none is left", async () => {
		mockRevisit([
			revisitFixture(),
			revisitFixture({
				annotationId: "01938e82-7c00-7a7b-9b20-000000000002",
				articleTitle: "Second takeaway article",
			}),
		]);
		vi.mocked(hideTakeawayFromRevisit).mockResolvedValue(undefined);
		await render(Page);
		await settle();
		const section = page.getByTestId("today-recall-section");

		await section
			.getByRole("button", { name: 'Hide "Arena allocators" from revisit' })
			.click();
		await settle();
		expect(document.activeElement?.textContent?.trim()).toBe(
			"Second takeaway article",
		);

		await settle(500);
		await section
			.getByRole("button", {
				name: 'Hide "Second takeaway article" from revisit',
			})
			.click();
		await settle();
		expect(document.activeElement?.id).toBe(
			section.getByRole("heading", { level: 2 }).element().id,
		);
	});

	it("keeps the row and shows an error when Hide fails", async () => {
		mockRevisit([revisitFixture()]);
		vi.mocked(hideTakeawayFromRevisit).mockRejectedValue(new Error("boom"));
		await render(Page);
		await settle();

		await page
			.getByTestId("today-recall-section")
			.getByRole("button", { name: /^Hide / })
			.click();
		await settle();

		expect(page.getByTestId("today-recall-row").elements()).toHaveLength(1);
		await expect
			.element(page.getByTestId("today-recall-error"))
			.toBeInTheDocument();
		expect(
			page.getByText("Could not hide this takeaway.").elements(),
		).toHaveLength(1);
	});

	it("offers Resolve only on unresolved questions and saves the note inline", async () => {
		mockRevisit([
			revisitFixture({
				annotationId: "01938e82-7c00-7a7b-9b20-000000000002",
				stance: AnnotationStance.QUESTION,
				note: "Does it scale?",
				reason: RevisitReason.OPEN_QUESTION,
			}),
			revisitFixture(),
		]);
		vi.mocked(resolveTakeawayQuestion).mockResolvedValue(undefined);
		await render(Page);
		await settle();

		const section = page.getByTestId("today-recall-section");
		expect(
			section.getByRole("button", { name: /^Resolve / }).elements(),
		).toHaveLength(1);
		const resolveBtn = section.getByRole("button", { name: /^Resolve / });
		await expect.element(resolveBtn).toHaveAttribute("aria-expanded", "false");
		await resolveBtn.click();
		await expect.element(resolveBtn).toHaveAttribute("aria-expanded", "true");
		const input = section.getByRole("textbox", { name: "Resolution note" });
		expect(document.activeElement).toBe(input.element());
		await expect.element(input).toHaveAttribute("maxlength", "500");
		await input.fill("Yes, per the follow-up benchmark");
		await section.getByRole("button", { name: "Save" }).click();
		await settle();

		expect(resolveTakeawayQuestion).toHaveBeenCalledWith(
			expect.anything(),
			"01938e82-7c00-7a7b-9b20-000000000002",
			"Yes, per the follow-up benchmark",
		);
		expect(page.getByTestId("today-recall-row").elements()).toHaveLength(1);
	});

	it("does not hide the next row on the second tap of Cancel", async () => {
		mockRevisit([
			revisitFixture({
				stance: AnnotationStance.QUESTION,
				reason: RevisitReason.OPEN_QUESTION,
			}),
			revisitFixture({ annotationId: "next-row" }),
		]);
		await render(Page);
		await settle();
		const section = page.getByTestId("today-recall-section");
		await section.getByRole("button", { name: /^Resolve / }).click();
		const hide = section
			.getByRole("button", { name: /^Hide / })
			.elements()[1] as HTMLElement;
		(
			section.getByRole("button", { name: "Cancel" }).element() as HTMLElement
		).click();
		hide.click();
		await settle();
		expect(hideTakeawayFromRevisit).not.toHaveBeenCalled();

		await settle(600);
		hide.click();
		await settle();
		expect(hideTakeawayFromRevisit).toHaveBeenCalledOnce();
	});

	it("does not resolve another question with nothing written on a double tap", async () => {
		const open = {
			stance: AnnotationStance.QUESTION,
			reason: RevisitReason.OPEN_QUESTION,
		};
		mockRevisit([
			revisitFixture(open),
			revisitFixture({ ...open, annotationId: "next-row" }),
		]);
		await render(Page);
		await settle();
		const section = page.getByTestId("today-recall-section");
		const [first, second] = section
			.getByRole("button", { name: /^Resolve / })
			.elements() as HTMLElement[];
		first?.click();
		await settle(600);
		second?.click();
		await settle(50);
		(
			section.getByRole("button", { name: "Save" }).element() as HTMLElement
		).click();
		await settle();
		expect(resolveTakeawayQuestion).not.toHaveBeenCalled();
	});

	it("keeps the written note when Resolve is pressed again", async () => {
		mockRevisit([
			revisitFixture({
				stance: AnnotationStance.QUESTION,
				reason: RevisitReason.OPEN_QUESTION,
			}),
		]);
		await render(Page);
		await settle();
		const section = page.getByTestId("today-recall-section");
		const resolve = section.getByRole("button", { name: /^Resolve / });
		await resolve.click();
		const note = section.getByRole("textbox", { name: "Resolution note" });
		await note.fill("Fuel is for tests");
		await resolve.click();
		await expect.element(note).toHaveValue("Fuel is for tests");
		await expect.element(note).toHaveFocus();
	});

	it("cancels the inline Resolve input without calling the API", async () => {
		mockRevisit([
			revisitFixture({
				stance: AnnotationStance.QUESTION,
				reason: RevisitReason.OPEN_QUESTION,
			}),
		]);
		await render(Page);
		await settle();
		const section = page.getByTestId("today-recall-section");
		await section.getByRole("button", { name: /^Resolve / }).click();
		await section.getByRole("button", { name: "Cancel" }).click();
		expect(section.getByRole("textbox").elements()).toHaveLength(0);
		expect(resolveTakeawayQuestion).not.toHaveBeenCalled();
	});

	it("gives an unsent resolve note back when the page opens again, and forgets it on Cancel", async () => {
		mockRevisit([
			revisitFixture({
				stance: AnnotationStance.QUESTION,
				reason: RevisitReason.OPEN_QUESTION,
			}),
		]);
		const section = page.getByTestId("today-recall-section");
		const openResolve = async () => {
			const view = await render(Page);
			await settle();
			await section.getByRole("button", { name: /^Resolve / }).click();
			return view;
		};
		const first = await openResolve();
		await section.getByRole("textbox").fill("The second report settles it.");
		await first.unmount();

		const second = await openResolve();
		await expect
			.element(section.getByRole("textbox"))
			.toHaveValue("The second report settles it.");
		await section.getByRole("button", { name: "Cancel" }).click();
		await second.unmount();

		await openResolve();
		await expect.element(section.getByRole("textbox")).toHaveValue("");
	});

	const TWO_QUESTIONS = [
		revisitFixture({
			stance: AnnotationStance.QUESTION,
			reason: RevisitReason.OPEN_QUESTION,
			articleTitle: "Arena allocators",
		}),
		revisitFixture({
			annotationId: "01938e82-7c00-7a7b-9b20-000000000002",
			stance: AnnotationStance.QUESTION,
			reason: RevisitReason.OPEN_QUESTION,
			articleTitle: "Chip supply",
		}),
	];
	const resolveButton = (title: string) =>
		page.getByRole("button", { name: `Resolve "${title}"` });
	const resolutionNote = () =>
		page.getByRole("textbox", { name: "Resolution note" });

	it("keeps an unsent resolve note with its question", async () => {
		mockRevisit(TWO_QUESTIONS);
		await render(Page);
		await settle();
		await resolveButton("Arena allocators").click();
		await resolutionNote().fill("The second report settles it.");

		await resolveButton("Chip supply").click();
		await expect.element(resolutionNote()).toHaveValue("");

		await resolveButton("Arena allocators").click();
		await expect
			.element(resolutionNote())
			.toHaveValue("The second report settles it.");
	});

	it("leaves the note being written alone when the question before it is resolved late", async () => {
		mockRevisit(TWO_QUESTIONS);
		let resolved: () => void = () => {};
		vi.mocked(resolveTakeawayQuestion).mockReturnValueOnce(
			new Promise((resolve) => {
				resolved = () => resolve(undefined as never);
			}),
		);
		await render(Page);
		await settle();
		await resolveButton("Arena allocators").click();
		await resolutionNote().fill("The second report settles it.");
		await page.getByRole("button", { name: "Save" }).click();
		await resolveButton("Chip supply").click();
		await resolutionNote().fill("Still open in the north.");

		resolved();
		await settle();

		await expect
			.element(resolveButton("Arena allocators"))
			.not.toBeInTheDocument();
		await expect
			.element(resolutionNote())
			.toHaveValue("Still open in the north.");
		await expect.element(resolutionNote()).toHaveFocus();
	});

	it("prints the stance of a takeaway in pencil", async () => {
		mockRevisit([revisitFixture()]);
		await render(Page);
		await settle();
		const stance = page.getByTestId("takeaway-stance").element();
		expect(stance.classList).toContain("yours");
	});

	it("keeps one primary action and moves the next article up when the first is removed", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: ["One", "Two"].map((title, i) => ({
				articleId: `art-${i}`,
				title,
				url: `https://example.com/${i}`,
				sourceName: "Example",
				imageUrl: "",
				queuedAt: new Date(),
				expiresAt: new Date(Date.now() + 10 * 3600_000),
			})),
			cap: 7,
			readCountSince: 0,
		});
		await render(Page);
		await settle();

		await page.getByRole("button", { name: "Remove One" }).click();

		await expect
			.element(page.getByRole("button", { name: "Read Two" }))
			.toBeVisible();
		expect(
			document.querySelectorAll(
				".a-btn:not(.a-btn--secondary, .a-btn--quiet, .a-btn--danger)",
			),
		).toHaveLength(1);
	});

	const recap = {
		jobId: "job-1",
		executedAt: "2027-01-01T00:00:00Z",
		windowStart: "2026-12-29T00:00:00Z",
		windowEnd: "2027-01-01T00:00:00Z",
		totalArticles: 3,
		genres: [
			{
				genre: "software_dev",
				summary: "Runtimes that can be stopped\nA long first point.",
				topTerms: [],
				articleCount: 3,
				clusterCount: 1,
				evidenceLinks: [],
				bullets: [],
				references: [],
			},
		],
		surfaceStatus: null,
	};

	const theme = {
		themeId: "theme-1",
		title: "Sandboxing plugins",
		latestVersion: 4,
		articleCount: 6,
		updatedAt: new Date(2027, 0, 1),
		lastOpenedAt: null,
		lastOpenedVersion: 0,
	};

	it("shows the last three days in the recap's own first line", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(2));
		vi.mocked(getThreeDayRecap).mockResolvedValue(recap);
		await render(Page);
		await settle();

		await expect
			.element(
				page.getByRole("heading", { level: 2, name: "From the last 3 days" }),
			)
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Runtimes that can be stopped", { exact: true }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Recap", exact: true }))
			.toHaveAttribute("href", "/recap");
	});

	it("leaves out the sections that fail or have nothing, and keeps the rest", async () => {
		await page.viewport(1280, 800);
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(2));
		vi.mocked(listThemes).mockRejectedValue(new Error("down"));
		mockRevisit([revisitFixture()]);
		await render(Page);
		await settle();

		await expect
			.element(page.getByTestId("today-recall-section"))
			.toBeInTheDocument();
		expect(getThreeDayRecap).toHaveBeenCalled();
		expect(page.getByText("From the last 3 days").elements()).toHaveLength(0);
		expect(page.getByText("Updated themes").elements()).toHaveLength(0);
		expect(page.getByRole("alert").elements()).toHaveLength(0);
	});

	it("lists updated themes on a desktop screen only", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(2));
		vi.mocked(listThemes).mockResolvedValue([theme]);
		await render(Page);
		await settle();
		expect(page.getByText("Updated themes").elements()).toHaveLength(0);

		await page.viewport(1280, 800);
		await expect
			.element(page.getByRole("link", { name: /Sandboxing plugins/ }))
			.toHaveAttribute("href", "/knowledge/themes/theme-1");
		await expect
			.element(page.getByText(/^Version 4 · 6 articles · Jan 1/))
			.toBeInTheDocument();
	});

	it("sets the three lower sections side by side on a desktop screen", async () => {
		await page.viewport(1280, 800);
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(2));
		vi.mocked(getThreeDayRecap).mockResolvedValue(recap);
		vi.mocked(listThemes).mockResolvedValue([theme]);
		mockRevisit([revisitFixture()]);
		await render(Page);
		await settle();

		const tops = [
			"Revisit your takeaways",
			"From the last 3 days",
			"Updated themes",
		].map((name) =>
			Math.round(
				page.getByRole("heading", { name }).element().getBoundingClientRect()
					.top,
			),
		);
		expect(new Set(tops).size).toBe(1);
	});

	it("neither asks for nor shows recap sections when that stack is absent", async () => {
		await page.viewport(1280, 800);
		pageData.absentStacks = ["recap"];
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(2));
		await render(Page);
		await settle();

		expect(getThreeDayRecap).not.toHaveBeenCalled();
		expect(listThemes).not.toHaveBeenCalled();
	});

	function connectionsFor(articleId: string, note: string) {
		return [
			{
				targetArticleId: `${articleId}-linked`,
				title: "An article read before",
				url: "https://news.example.com/linked",
				readAt: null,
				judgment: 0,
				takeaways: [
					{
						annotationId: "note-1",
						articleId: `${articleId}-linked`,
						stance: AnnotationStance.QUESTION,
						excerpt: "",
						note,
						createdAt: new Date(2026, 11, 20),
					},
				],
			},
		];
	}

	it("says why the lead is here from the reader's own note, and drops it with the lead", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(2));
		vi.mocked(listArticleConnections).mockImplementation(async (_, id) =>
			id === "art-1" ? connectionsFor(id, "Is fuel needed too?") : [],
		);
		await render(Page);
		await settle();

		await expect
			.element(page.getByText("Your question, Dec 20, 2026"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Is fuel needed too?"))
			.toBeInTheDocument();
		expect(listArticleConnections).toHaveBeenCalledTimes(1);

		vi.mocked(getReadTodayQueue).mockResolvedValue({
			...queueOf(2),
			items: queueOf(2).items.slice(1),
		});
		await readTodayQueue.refresh();
		await settle();
		expect(page.getByText("Is fuel needed too?").elements()).toHaveLength(0);
	});

	it("draws no rule under a lone article", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(1));
		await render(Page);
		await settle();

		const lead = page.getByTestId("today-queue-row").element();
		expect(getComputedStyle(lead).borderBottomWidth).toBe("0px");
	});

	const press = (name: string) =>
		(
			page.getByRole("button", { name, exact: true }).element() as HTMLElement
		).click();

	/** Holds the lead's reason back until the returned function is called. */
	function lateReason() {
		let arrive: (list: ReturnType<typeof connectionsFor>) => void = () => {};
		vi.mocked(listArticleConnections).mockReturnValue(
			new Promise((resolve) => {
				arrive = resolve;
			}),
		);
		return async () => {
			arrive(connectionsFor("art-1", "Is fuel needed too?"));
			await settle(50);
		};
	}

	function lateRecap() {
		let arrive: (value: typeof recap) => void = () => {};
		vi.mocked(getThreeDayRecap).mockReturnValue(
			new Promise((resolve) => {
				arrive = resolve;
			}),
		);
		return async () => {
			arrive(recap);
			await settle(50);
		};
	}

	it("opens the reader on a Read pressed just as the lead's reason arrives", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(2));
		const arrive = lateReason();
		await render(Page);
		await settle();

		await arrive();
		press("Read Queued story 1");
		await settle();
		expect(currentPageState.reader?.surface).toBe(ReadingSurface.TODAY_QUEUE);
	});

	it("opens the reader on a row pressed just as the last three days arrive", async () => {
		mockRevisit([revisitFixture()]);
		const arrive = lateRecap();
		await render(Page);
		await settle();

		await arrive();
		press("Arena allocators");
		await settle();
		expect(currentPageState.reader?.surface).toBe(ReadingSurface.TODAY_REVISIT);
	});

	it("removes nothing on a Remove pressed just as the lead's reason arrives", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(3));
		const arrive = lateReason();
		await render(Page);
		await settle();

		await arrive();
		press("Remove Queued story 2");
		await settle();
		expect(unqueueArticle).not.toHaveBeenCalled();

		await settle(500);
		press("Remove Queued story 2");
		await settle();
		expect(unqueueArticle).toHaveBeenCalledOnce();
	});

	for (const [name, late] of [
		["the lead's reason arrives", lateReason],
		["the last three days arrive", lateRecap],
	] as const) {
		it(`hides nothing on a Hide pressed just as ${name}`, async () => {
			mockRevisit([revisitFixture()]);
			vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(2));
			vi.mocked(hideTakeawayFromRevisit).mockResolvedValue(undefined);
			const arrive = late();
			await render(Page);
			await settle();

			await arrive();
			press('Hide "Arena allocators" from revisit');
			await settle();
			expect(hideTakeawayFromRevisit).not.toHaveBeenCalled();

			await settle(500);
			press('Hide "Arena allocators" from revisit');
			await settle();
			expect(hideTakeawayFromRevisit).toHaveBeenCalledOnce();
		});
	}

	it("removes on a Remove pressed just as the last three days arrive", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(3));
		const arrive = lateRecap();
		await render(Page);
		await settle();

		await arrive();
		press("Remove Queued story 2");
		await settle();
		expect(unqueueArticle).toHaveBeenCalledOnce();
	});

	it("cuts a long reason at three lines", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(2));
		vi.mocked(listArticleConnections).mockResolvedValue(
			connectionsFor("art-1", "A note that goes on and on. ".repeat(20)),
		);
		await render(Page);
		await settle();

		const note = page.getByText(/^A note that goes on/).element();
		const lines =
			note.getBoundingClientRect().height /
			Number.parseFloat(getComputedStyle(note).lineHeight);
		expect(lines).toBeLessThanOrEqual(3.05);
	});

	const headings = () =>
		page
			.getByRole("heading", { level: 2 })
			.elements()
			.map((h) => h.textContent?.trim())
			.filter((t) => t !== "Read today");

	for (const [queued, order] of [
		[2, ["From the last 3 days", "Revisit your takeaways", "Updated themes"]],
		[0, ["Revisit your takeaways", "From the last 3 days", "Updated themes"]],
	] as const) {
		it(`orders the lower sections for a queue of ${queued}`, async () => {
			await page.viewport(1280, 800);
			mockRevisit([revisitFixture()]);
			// After mockRevisit, which sets an empty queue of its own.
			vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(queued));
			vi.mocked(getThreeDayRecap).mockResolvedValue(recap);
			vi.mocked(listThemes).mockResolvedValue([theme]);
			await render(Page);
			await settle();

			expect(headings().filter((t) => order.includes(t as never))).toEqual(
				order,
			);
		});
	}

	it("says nothing of a recap that has gone stale", async () => {
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(2));
		vi.mocked(getThreeDayRecap).mockResolvedValue({
			...recap,
			surfaceStatus: {
				generatedAt: "",
				windowStart: "",
				windowEnd: "",
				isStale: true,
				staleAfter: "",
				degradationReasons: [],
			},
		});
		await render(Page);
		await settle();

		expect(getThreeDayRecap).toHaveBeenCalled();
		expect(page.getByText("From the last 3 days").elements()).toHaveLength(0);
	});

	it("gives the takeaways the whole width when there is no recap stack", async () => {
		await page.viewport(1280, 800);
		pageData.absentStacks = ["recap"];
		vi.mocked(getReadTodayQueue).mockResolvedValue(queueOf(2));
		mockRevisit([revisitFixture()]);
		await render(Page);
		await settle();

		const section = page.getByTestId("today-recall-section").element();
		const parent = section.parentElement as Element;
		expect(section.getBoundingClientRect().width).toBe(
			parent.getBoundingClientRect().width,
		);
	});
});
