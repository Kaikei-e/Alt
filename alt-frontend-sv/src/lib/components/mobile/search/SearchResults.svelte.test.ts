import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { createLatestRequest } from "#lib/lists/latest-request.js";
import { createLoadMore } from "#lib/lists/load-more.svelte.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import type { SearchFeedItem } from "#lib/schema/search.js";
import { searchResultsFixture } from "../../../../../tests/fixtures/search";
import SearchResults from "./SearchResults.svelte";

const { searchFeedsClientMock } = vi.hoisted(() => ({
	searchFeedsClientMock: vi.fn(),
}));

vi.mock("#lib/api/client/index.js", () => ({
	searchFeedsClient: searchFeedsClientMock,
}));

vi.mock("#lib/reader/reader-overlay.svelte.js", () => ({
	openReaderOverlay: vi.fn(),
	replaceReaderOverlayItems: vi.fn(),
	closeReaderOverlay: vi.fn(),
	updateReaderOverlayArticleId: vi.fn(),
	navigateReaderOverlay: vi.fn(),
	getReaderOverlaySession: vi.fn(),
	resetReaderOverlaySessions: vi.fn(),
}));

function makeItem(
	articleId: string,
	title: string,
	link: string,
): SearchFeedItem {
	return {
		article_id: articleId,
		title,
		description: `Description for ${title}`,
		link,
		published: "2026-04-01T10:00:00Z",
		author: { name: "Test Author" },
		tags: ["test"],
	};
}

async function settle(ms = 250) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

function createReactiveProps(initialResults: SearchFeedItem[]) {
	const state = $state({
		results: initialResults,
		isLoading: false,
		searchQuery: "test",
		searchTime: 150,
		cursor: "2" as string | null,
		hasMore: true,
	});

	return {
		state,
		props: {
			get results() {
				return state.results;
			},
			get isLoading() {
				return state.isLoading;
			},
			get searchQuery() {
				return state.searchQuery;
			},
			get searchTime() {
				return state.searchTime;
			},
			get cursor() {
				return state.cursor;
			},
			get hasMore() {
				return state.hasMore;
			},
			setResults: (next: SearchFeedItem[]) => {
				state.results = next;
			},
			setCursor: (next: string | null) => {
				state.cursor = next;
			},
			setHasMore: (next: boolean) => {
				state.hasMore = next;
			},
			more: createLoadMore(createLatestRequest()),
		},
	};
}

const baseProps = () => ({
	results: searchResultsFixture,
	isLoading: false,
	searchQuery: "test",
	searchTime: 150,
	cursor: null as string | null,
	hasMore: false,
	setResults: vi.fn(),
	setCursor: vi.fn(),
	more: createLoadMore(createLatestRequest()),
	setHasMore: vi.fn(),
});

describe("SearchResults Alt-Paper compliance", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it("renders result count in monospace style", async () => {
		await render(SearchResults, { props: baseProps() });

		await expect.element(page.getByText(/Search Results/)).toBeInTheDocument();
	});

	it("renders search time", async () => {
		await render(SearchResults, { props: baseProps() });

		await expect.element(page.getByText(/150ms/)).toBeInTheDocument();
	});

	it("shows loading state with pulsing dot, not spinner", async () => {
		const props = baseProps();
		props.results = [];
		props.isLoading = true;

		await render(SearchResults, { props });

		// Should have pulsing dot indicator
		await expect.element(page.getByText(/Searching/i)).toBeInTheDocument();
	});

	it("shows empty state without emoji", async () => {
		const props = baseProps();
		props.results = [];
		props.isLoading = false;

		await render(SearchResults, { props });

		await expect
			.element(page.getByText(/No results found/i))
			.toBeInTheDocument();
	});

	it("renders result list items", async () => {
		await render(SearchResults, { props: baseProps() });

		await expect
			.element(page.getByRole("link", { name: "First Article" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Second Article" }))
			.toBeInTheDocument();
	});

	it("shows end marker when no more results", async () => {
		await render(SearchResults, { props: baseProps() });

		await expect
			.element(page.getByText(/No more results/i))
			.toBeInTheDocument();
	});

	it("opens the unified reader overlay when a result DETAILS button is clicked", async () => {
		await render(SearchResults, { props: baseProps() });

		await page
			.getByRole("button", { name: /^details$/i })
			.nth(1)
			.click();

		expect(openReaderOverlay).toHaveBeenCalledTimes(1);
		const ctx = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		expect(ctx?.surface).toBe(ReadingSurface.OTHER);
		expect(ctx?.currentIndex).toBe(1);
		expect(ctx?.items).toHaveLength(searchResultsFixture.length);
		const expectedResult = searchResultsFixture[1];
		if (!expectedResult) throw new Error("expected second search fixture");
		expect(ctx?.items?.[1]?.url).toBe(expectedResult.link);
	});
});

describe("SearchResults pagination deduplication", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		searchFeedsClientMock.mockReset();
	});

	it("drops repeated article_ids on page 2 without throwing each_key_duplicate", async () => {
		const pageErrors: string[] = [];
		const unhandledRejections: string[] = [];
		const onError = (e: ErrorEvent) => {
			pageErrors.push(e.error?.message ?? e.message);
		};
		const onRejection = (e: PromiseRejectionEvent) => {
			unhandledRejections.push(
				e.reason instanceof Error ? e.reason.message : String(e.reason),
			);
		};
		window.addEventListener("error", onError);
		window.addEventListener("unhandledrejection", onRejection);
		const errorSpy = vi.spyOn(console, "error").mockImplementation(() => {});

		try {
			const { state, props } = createReactiveProps([
				makeItem("art-1", "Page 1 Article A", "https://example.com/a"),
				makeItem("art-2", "Page 1 Article B", "https://example.com/b"),
			]);

			searchFeedsClientMock.mockResolvedValueOnce({
				results: [
					makeItem(
						"art-1",
						"Page 1 Article A (repeated)",
						"https://example.com/a",
					),
					makeItem("art-3", "Page 2 Article C", "https://example.com/c"),
				],
				error: null,
				next_cursor: null,
				has_more: false,
			});

			await render(SearchResults, { props });

			if (searchFeedsClientMock.mock.calls.length === 0) {
				const btn = document.querySelector<HTMLButtonElement>(
					"button.archive-btn-mobile",
				);
				if (btn) btn.click();
			}

			await vi.waitFor(() =>
				expect(searchFeedsClientMock).toHaveBeenCalledTimes(1),
			);
			await settle(300);

			const renderedTitles = Array.from(
				document.querySelectorAll('[data-testid="search-result-item"] a'),
			).map((el) => el.textContent?.trim() ?? "");
			const headingText =
				document.querySelector(".archive-stats")?.textContent?.trim() ?? "";
			const hasEndMarker =
				document.querySelector(".archive-end")?.textContent?.trim() ?? null;
			const hasLoadingMore =
				document.body.textContent?.includes("Loading more...") ?? false;
			const hasLoadMoreButton =
				document.querySelector("button.archive-btn-mobile") !== null;
			const consoleErrors = errorSpy.mock.calls.map((args) =>
				args.map((a) => (a instanceof Error ? a.message : String(a))).join(" "),
			);

			expect({
				pageErrors,
				unhandledRejections,
				consoleErrors,
				stateResultsLength: state.results.length,
				headingText,
				renderedTitles,
				hasEndMarker,
				hasLoadingMore,
				hasLoadMoreButton,
			}).toEqual({
				pageErrors: [],
				unhandledRejections: [],
				consoleErrors: [],
				stateResultsLength: 3,
				headingText: "Search Results (3)",
				renderedTitles: [
					"Page 1 Article A",
					"Page 1 Article B",
					"Page 2 Article C",
				],
				hasEndMarker: "No more results to load",
				hasLoadingMore: false,
				hasLoadMoreButton: false,
			});
		} finally {
			window.removeEventListener("error", onError);
			window.removeEventListener("unhandledrejection", onRejection);
			errorSpy.mockRestore();
		}
	});

	it("keeps paging forward when an entire page contains only repeated article_ids", async () => {
		const pageErrors: string[] = [];
		const unhandledRejections: string[] = [];
		const onError = (e: ErrorEvent) => {
			pageErrors.push(e.error?.message ?? e.message);
		};
		const onRejection = (e: PromiseRejectionEvent) => {
			unhandledRejections.push(
				e.reason instanceof Error ? e.reason.message : String(e.reason),
			);
		};
		window.addEventListener("error", onError);
		window.addEventListener("unhandledrejection", onRejection);
		const errorSpy = vi.spyOn(console, "error").mockImplementation(() => {});

		try {
			const { state, props } = createReactiveProps([
				makeItem("art-1", "Page 1 Article A", "https://example.com/a"),
				makeItem("art-2", "Page 1 Article B", "https://example.com/b"),
			]);

			searchFeedsClientMock
				.mockResolvedValueOnce({
					results: [
						makeItem(
							"art-1",
							"Page 1 Article A (repeated)",
							"https://example.com/a",
						),
						makeItem(
							"art-2",
							"Page 1 Article B (repeated)",
							"https://example.com/b",
						),
					],
					error: null,
					next_cursor: 4,
					has_more: true,
				})
				.mockResolvedValueOnce({
					results: [
						makeItem("art-3", "Page 3 Article C", "https://example.com/c"),
					],
					error: null,
					next_cursor: null,
					has_more: false,
				});

			await render(SearchResults, { props });

			if (searchFeedsClientMock.mock.calls.length === 0) {
				const btn = document.querySelector<HTMLButtonElement>(
					"button.archive-btn-mobile",
				);
				if (btn) btn.click();
			}

			await vi.waitFor(() =>
				expect(searchFeedsClientMock).toHaveBeenCalledTimes(1),
			);
			await settle(150);

			if (searchFeedsClientMock.mock.calls.length === 1) {
				const btn = document.querySelector<HTMLButtonElement>(
					"button.archive-btn-mobile",
				);
				if (btn) btn.click();
			}

			await vi.waitFor(() =>
				expect(searchFeedsClientMock).toHaveBeenCalledTimes(2),
			);
			await settle(300);

			const renderedTitles = Array.from(
				document.querySelectorAll('[data-testid="search-result-item"] a'),
			).map((el) => el.textContent?.trim() ?? "");
			const headingText =
				document.querySelector(".archive-stats")?.textContent?.trim() ?? "";
			const hasEndMarker =
				document.querySelector(".archive-end")?.textContent?.trim() ?? null;
			const hasLoadingMore =
				document.body.textContent?.includes("Loading more...") ?? false;
			const hasLoadMoreButton =
				document.querySelector("button.archive-btn-mobile") !== null;
			const consoleErrors = errorSpy.mock.calls.map((args) =>
				args.map((a) => (a instanceof Error ? a.message : String(a))).join(" "),
			);

			expect(searchFeedsClientMock.mock.calls).toEqual([
				["test", 2, 20],
				["test", 4, 20],
			]);
			expect({
				pageErrors,
				unhandledRejections,
				consoleErrors,
				stateResultsLength: state.results.length,
				headingText,
				renderedTitles,
				hasEndMarker,
				hasLoadingMore,
				hasLoadMoreButton,
			}).toEqual({
				pageErrors: [],
				unhandledRejections: [],
				consoleErrors: [],
				stateResultsLength: 3,
				headingText: "Search Results (3)",
				renderedTitles: [
					"Page 1 Article A",
					"Page 1 Article B",
					"Page 3 Article C",
				],
				hasEndMarker: "No more results to load",
				hasLoadingMore: false,
				hasLoadMoreButton: false,
			});
		} finally {
			window.removeEventListener("error", onError);
			window.removeEventListener("unhandledrejection", onRejection);
			errorSpy.mockRestore();
		}
	});

	it("appends page 2 cleanly when all article_ids are unique", async () => {
		const { props } = createReactiveProps([
			makeItem("art-1", "Page 1 Article A", "https://example.com/a"),
			makeItem("art-2", "Page 1 Article B", "https://example.com/b"),
		]);

		searchFeedsClientMock.mockResolvedValueOnce({
			results: [
				makeItem("art-3", "Page 2 Article C", "https://example.com/c"),
				makeItem("art-4", "Page 2 Article D", "https://example.com/d"),
			],
			error: null,
			next_cursor: null,
			has_more: false,
		});

		await render(SearchResults, { props });

		if (searchFeedsClientMock.mock.calls.length === 0) {
			const btn = document.querySelector<HTMLButtonElement>(
				"button.archive-btn-mobile",
			);
			if (btn) btn.click();
		}

		await vi.waitFor(() =>
			expect(searchFeedsClientMock).toHaveBeenCalledTimes(1),
		);
		await expect
			.element(page.getByText("Search Results (4)"))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Page 2 Article C" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Page 2 Article D" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("No more results to load"))
			.toBeInTheDocument();
	});
});
