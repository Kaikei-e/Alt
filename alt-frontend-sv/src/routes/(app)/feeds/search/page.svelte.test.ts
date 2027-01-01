import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { searchFeedsClient } from "#lib/api/client/feeds.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";

// Only the leaf module is mocked, so that every import path meets the same spy.
vi.mock("#lib/api/client/feeds.js", { spy: true });
vi.mock("#lib/reader/reader-overlay.svelte.js", () => ({
	openReaderOverlay: vi.fn(),
	replaceReaderOverlayItems: vi.fn(),
	closeReaderOverlay: vi.fn(),
	updateReaderOverlayArticleId: vi.fn(),
	navigateReaderOverlay: vi.fn(),
	getReaderOverlaySession: vi.fn(),
	resetReaderOverlaySessions: vi.fn(),
}));
const { mockPageState } = vi.hoisted(() => ({
	mockPageState: { url: new URL("http://localhost/feeds/search") },
}));

vi.mock("$app/state", () => ({ page: mockPageState }));

const { gotoMock } = vi.hoisted(() => ({ gotoMock: vi.fn() }));
vi.mock("$app/navigation", () => ({
	afterNavigate: vi.fn(),
	goto: gotoMock,
	snapshot: vi.fn(),
}));

import Page from "./+page.svelte";

type Answer = Awaited<ReturnType<typeof searchFeedsClient>>;

const HIT = {
	title: "Svelte 5 runes in anger",
	description: "<p>What changed &amp; what runes cost.</p>",
	link: "https://example.com/runes",
	published: "2020-08-01T00:00:00Z",
	author: { name: "Casey" },
	tags: ["svelte", "runes", "ui", "dropped"],
	article_id: "art-1",
};

const answer = (titles: string[], next: number | null = null): Answer => ({
	results: titles.map((title) => ({
		...HIT,
		title,
		article_id: title,
		link: `https://example.com/${title}`,
	})),
	error: null,
	next_cursor: next,
	has_more: next !== null,
});
const failure: Answer = {
	results: [],
	error: "The line dropped.",
	next_cursor: null,
	has_more: false,
};

const box = () => page.getByRole("searchbox");
const search = () => page.getByRole("button", { name: "Search", exact: true });
const words = () =>
	vi.mocked(searchFeedsClient).mock.calls.map(([asked]) => asked);

describe("/feeds/search", () => {
	beforeEach(async () => {
		await page.viewport(390, 844);
		mockPageState.url = new URL("http://localhost/feeds/search?q=runes");
		gotoMock.mockReset();
		vi.mocked(openReaderOverlay).mockReset();
		vi.restoreAllMocks();
		vi.spyOn(readTodayQueue, "refresh").mockResolvedValue(undefined);
		vi.mocked(searchFeedsClient).mockReset();
		vi.mocked(searchFeedsClient).mockResolvedValue({
			results: [HIT],
			error: null,
			next_cursor: null,
			has_more: false,
		});
	});

	it("goes back to Search with the words, and counts the articles", async () => {
		await render(Page);

		await expect
			.element(page.getByRole("link", { name: "Search" }))
			.toHaveAttribute("href", "/search?q=runes");
		await expect
			.element(page.getByText("1 article", { exact: true }))
			.toBeVisible();
		expect(searchFeedsClient).toHaveBeenCalledTimes(1);
	});

	it("shows plain text, the searched word in bold, the author, date and three tags", async () => {
		await render(Page);

		await expect
			.element(page.getByText("What changed & what", { exact: false }))
			.toBeVisible();
		const row = document.querySelector("[data-testid='search-result-item']");
		expect(row?.querySelector("b")?.textContent).toBe("runes");
		expect(row?.textContent).toContain(
			"Casey · Aug 1, 2020 · svelte, runes, ui",
		);
		expect(row?.textContent).not.toContain("dropped");
		expect(row?.textContent).not.toContain("<p>");
	});

	it("opens the reader over the results when a row is pressed", async () => {
		await render(Page);

		await page.getByRole("button", { name: /Svelte 5 runes in anger/ }).click();

		expect(openReaderOverlay).toHaveBeenCalledTimes(1);
		const context = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		expect(context?.surface).toBe(ReadingSurface.OTHER);
		expect(context?.currentIndex).toBe(0);
		expect(context?.items?.[0]?.url).toBe(HIT.link);
	});

	it("keeps the results and the words across a rotation without asking again", async () => {
		await render(Page);
		await expect.element(page.getByText(HIT.title)).toBeVisible();
		await box().fill("signals");

		await page.viewport(1180, 820);

		await expect.element(page.getByText(HIT.title)).toBeVisible();
		await expect.element(box()).toHaveValue("signals");
		expect(searchFeedsClient).toHaveBeenCalledTimes(1);
	});

	it("searches a single letter, as the All link can send one", async () => {
		mockPageState.url = new URL("http://localhost/feeds/search?q=a");
		await render(Page);

		await expect.element(page.getByText(HIT.title)).toBeVisible();
		expect(words()).toEqual(["a"]);
	});

	it("says why a longer query than the field takes is not searched", async () => {
		mockPageState.url = new URL(
			`http://localhost/feeds/search?q=${"a".repeat(101)}`,
		);
		await render(Page);

		await expect
			.element(page.getByText("Search query must be at most 100 characters"))
			.toBeVisible();
		expect(searchFeedsClient).not.toHaveBeenCalled();
	});

	it("takes new words while the last ones are still on their way", async () => {
		const slow = Promise.withResolvers<Answer>();
		vi.mocked(searchFeedsClient)
			.mockReturnValueOnce(slow.promise)
			.mockResolvedValueOnce(answer(["About signals"]));
		await render(Page);

		await box().fill("signals");
		await search().click();

		await expect.element(page.getByText("About signals")).toBeVisible();
		slow.resolve(answer(["Late runes"]));
		await expect.element(page.getByText("Late runes")).not.toBeInTheDocument();
	});

	it("marks a result that is already in Read today", async () => {
		vi.spyOn(readTodayQueue, "isQueued").mockImplementation(
			(id) => id === "art-1",
		);
		await render(Page);

		await expect.element(page.getByText(/in Read today/)).toBeInTheDocument();
		expect(readTodayQueue.refresh).toHaveBeenCalledTimes(1);
	});

	it("puts the words of a new search in the address", async () => {
		await render(Page);
		await expect.element(page.getByText(HIT.title)).toBeVisible();
		expect(gotoMock).not.toHaveBeenCalled();

		await box().fill("signals? runes");
		await search().click();

		await expect
			.poll(() => gotoMock.mock.calls)
			.toEqual([
				["/feeds/search?q=signals%3F%20runes", { replace: true, reset: false }],
			]);
	});

	it("says what was searched for when nothing matches", async () => {
		vi.mocked(searchFeedsClient).mockResolvedValue(answer([]));
		await render(Page);

		await expect
			.element(page.getByText("Nothing matches “runes”."))
			.toBeVisible();
	});

	it("says it could not search, and Retry asks again and hands focus to the box", async () => {
		vi.mocked(searchFeedsClient).mockResolvedValueOnce(failure);
		await render(Page);

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent(
				/Could not search\.\s*The line dropped\. Your words are kept\./,
			);
		await expect.element(box()).toHaveValue("runes");

		await page.getByRole("button", { name: "Retry" }).click();

		await expect.element(page.getByText(HIT.title)).toBeVisible();
		await expect
			.poll(() => document.activeElement?.getAttribute("type"))
			.toBe("search");
	});

	it("asks once when the next page fails and again on Retry", async () => {
		vi.mocked(searchFeedsClient)
			.mockResolvedValueOnce(answer(["First"], 20))
			.mockResolvedValue(failure);
		await render(Page);

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Could not load more.");
		await new Promise((resolve) => setTimeout(resolve, 600));
		expect(searchFeedsClient).toHaveBeenCalledTimes(2);
		await expect.element(page.getByText("First")).toBeVisible();
		await expect.element(page.getByText("1 shown")).toBeVisible();

		vi.mocked(searchFeedsClient).mockResolvedValue(answer(["Second"]));
		await page.getByRole("button", { name: "Retry" }).click();

		await expect.element(page.getByText("Second")).toBeVisible();
		await expect.element(page.getByText("2 articles")).toBeVisible();
		expect(vi.mocked(searchFeedsClient).mock.calls.at(-1)).toEqual([
			"runes",
			20,
			20,
		]);
	});

	it("pages through the words searched, not the words being typed, without repeats", async () => {
		const second = Promise.withResolvers<Answer>();
		vi.mocked(searchFeedsClient)
			.mockResolvedValueOnce(answer(["First"], 20))
			.mockReturnValueOnce(second.promise)
			.mockResolvedValueOnce(answer(["Third"]));
		await render(Page);
		await expect.poll(() => words().length).toBe(2);

		await box().fill("signals");
		second.resolve(answer(["First", "Second"], 40));

		await expect.element(page.getByText("Third")).toBeVisible();
		expect(words()).toEqual(["runes", "runes", "runes"]);
		expect(
			document.querySelectorAll("[data-testid='search-result-item']"),
		).toHaveLength(3);
	});

	it("keeps paging forward when an entire page contains only repeated article_ids", async () => {
		vi.mocked(searchFeedsClient)
			.mockResolvedValueOnce(answer(["First", "Second"], 2))
			.mockResolvedValueOnce(answer(["First", "Second"], 4))
			.mockResolvedValueOnce(answer(["Third"]));
		await render(Page);

		await expect.element(page.getByText("3 articles")).toBeVisible();
		expect(
			vi.mocked(searchFeedsClient).mock.calls.map((call) => call[1]),
		).toEqual([undefined, 2, 4]);
	});

	it("stops when the cursor does not move forward", async () => {
		vi.mocked(searchFeedsClient)
			.mockResolvedValueOnce(answer(["First"], 20))
			.mockResolvedValue(answer(["First"], 20));
		await render(Page);

		await expect
			.element(page.getByText("No more results to load"))
			.toBeVisible();
		expect(searchFeedsClient).toHaveBeenCalledTimes(2);
	});

	const noObserver = () =>
		vi.stubGlobal(
			"IntersectionObserver",
			class {
				observe() {}
				unobserve() {}
				disconnect() {}
			},
		);

	it("does not call the list complete when the server stops at 200", async () => {
		const pageOf = (n: number) =>
			Array.from({ length: 20 }, (_, i) => `Hit ${n * 20 + i}`);
		// The tenth page is the last the server serves: it arrives with no cursor.
		vi.mocked(searchFeedsClient).mockImplementation(async (_words, cursor) => {
			const n = (cursor ?? 0) / 20;
			return answer(pageOf(n), n < 9 ? (n + 1) * 20 : null);
		});
		noObserver();
		await render(Page);

		for (let shown = 20; shown < 200; shown += 20) {
			await expect.element(page.getByText(`${shown} shown`)).toBeVisible();
			await page.getByRole("button", { name: "Load more" }).click();
		}

		await expect
			.element(page.getByText("Showing the first 200 results."))
			.toBeInTheDocument();
		await expect.element(page.getByText("200 shown")).toBeVisible();
		await expect
			.element(page.getByText("No more results to load"))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByRole("button", { name: "Load more" }))
			.not.toBeInTheDocument();
		expect(searchFeedsClient).toHaveBeenCalledTimes(10);
		vi.unstubAllGlobals();
	});

	it("stops asking by itself after five pages with nothing new, and keeps Load more", async () => {
		vi.mocked(searchFeedsClient).mockImplementation(async (_words, cursor) =>
			answer(["First"], (cursor ?? 0) + 20),
		);
		await render(Page);

		await expect
			.poll(() => vi.mocked(searchFeedsClient).mock.calls.length)
			.toBe(6);
		await new Promise((resolve) => setTimeout(resolve, 600));
		expect(searchFeedsClient).toHaveBeenCalledTimes(6);
		await expect
			.element(page.getByTestId("infinite-scroll-sentinel"))
			.not.toBeInTheDocument();

		await page.getByRole("button", { name: "Load more" }).click();
		await expect
			.poll(() => vi.mocked(searchFeedsClient).mock.calls.length)
			.toBe(7);
	});

	it("keeps the focus in the list when the last page takes Load more away", async () => {
		noObserver();
		vi.mocked(searchFeedsClient)
			.mockResolvedValueOnce(answer(["First"], 20))
			.mockResolvedValueOnce(answer(["Second"]));
		await render(Page);

		await page.getByRole("button", { name: "Load more" }).click();

		await expect
			.poll(() => document.activeElement?.textContent)
			.toContain("Second");
		vi.unstubAllGlobals();
	});

	it("drops a page of the search before", async () => {
		const late = Promise.withResolvers<Answer>();
		vi.mocked(searchFeedsClient)
			.mockResolvedValueOnce(answer(["First"], 20))
			.mockReturnValueOnce(late.promise)
			.mockResolvedValueOnce(answer(["About signals"]));
		await render(Page);
		await expect.poll(() => words().length).toBe(2);

		await box().fill("signals");
		await search().click();
		await expect.element(page.getByText("About signals")).toBeVisible();
		late.resolve(answer(["Late runes"]));
		await new Promise((resolve) => setTimeout(resolve, 200));

		await expect.element(page.getByText("Late runes")).not.toBeInTheDocument();
	});
});
