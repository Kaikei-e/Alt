import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { getReadTodayQueue } from "#lib/connect/reading.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import FeedGrid from "./FeedGrid.svelte";
import type { FeedGridApi } from "./feed-grid-types.js";

vi.mock("#lib/connect/reading.js", { spy: true });
vi.mock("#lib/connect/transport-client.js", { spy: true });

function makeFeed(
	index: number,
	overrides: Partial<RenderFeed> = {},
): RenderFeed {
	const id = `01938e82-7c00-7a7b-9b10-${String(index).padStart(12, "0")}`;
	return {
		id: `feed-${index}`,
		articleId: id,
		title: `Dispatch ${index}`,
		description: `Description ${index}`,
		link: `https://example.com/articles/${index}`,
		normalizedUrl: `https://example.com/articles/${index}`,
		published: "2026-11-18T12:00:00Z",
		created_at: `2026-11-18T12:${String(index).padStart(2, "0")}:00Z`,
		author: "Alt",
		mergedTagsLabel: "Tech",
		excerpt: `Excerpt ${index}`,
		isRead: false,
		...overrides,
	};
}

async function settle(ms = 200) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

describe("FeedGrid pagination under hidden rows", () => {
	beforeEach(() => {
		readTodayQueue.reset();
		vi.mocked(getReadTodayQueue).mockReset();
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 0,
		});
	});

	it("loads more when queued rows reduce visible count below a page while hasNextPage is true", async () => {
		const page1 = Array.from({ length: 20 }, (_, i) => makeFeed(i + 1));
		const page2 = Array.from({ length: 5 }, (_, i) => makeFeed(21 + i));

		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: page1.slice(0, 5).map((f) => ({
				articleId: f.articleId ?? "",
				title: f.title,
				url: f.normalizedUrl,
				sourceName: "Alt",
				imageUrl: "",
				queuedAt: new Date(),
				expiresAt: new Date(Date.now() + 3600_000),
			})),
			cap: 7,
			readCountSince: 0,
		});

		const fetchFn = vi
			.fn()
			.mockResolvedValueOnce({
				data: page1,
				next_cursor: "cursor-2",
				has_more: true,
			})
			.mockResolvedValueOnce({
				data: page2,
				next_cursor: "",
				has_more: false,
			});

		await render(FeedGrid, {
			props: {
				unreadOnly: true,
				excludeQueued: true,
				fetchFn,
				onSelectFeed: vi.fn(),
			},
		});

		await vi.waitFor(() => expect(fetchFn).toHaveBeenCalledTimes(2));
		await expect
			.element(page.getByText("Dispatch 21", { exact: true }))
			.toBeInTheDocument();
		expect(page.getByText("Dispatch 1", { exact: true }).query()).toBeNull();
	});

	it("recovers instead of stalling on empty state when all visible rows are marked read while hasNextPage is true", async () => {
		await page.viewport(800, 600);
		const page1 = Array.from({ length: 20 }, (_, i) => makeFeed(i + 1));
		const page2 = [makeFeed(21), makeFeed(22)];

		const fetchFn = vi
			.fn()
			.mockResolvedValueOnce({
				data: page1,
				next_cursor: "cursor-2",
				has_more: true,
			})
			.mockResolvedValueOnce({
				data: page2,
				next_cursor: "",
				has_more: false,
			});

		let gridApi: FeedGridApi | null = null;
		const onReady = (api: FeedGridApi) => {
			gridApi = api;
		};
		await render(FeedGrid, {
			props: {
				unreadOnly: true,
				excludeQueued: true,
				fetchFn,
				onSelectFeed: vi.fn(),
				onReady,
			},
		});

		await vi.waitFor(() => expect(gridApi).not.toBeNull());
		await expect
			.element(page.getByText("Dispatch 1", { exact: true }))
			.toBeInTheDocument();
		expect(fetchFn).toHaveBeenCalledTimes(1);

		// Mark all 20 rows from page 1 as read -> visible rows drop to 0 while hasNextPage is true
		const api = gridApi as FeedGridApi | null;
		api?.markFeedReadByArticleIds(page1.map((f) => f.articleId ?? ""));

		await vi.waitFor(() => expect(fetchFn).toHaveBeenCalledTimes(2));
		await expect
			.element(page.getByText("Dispatch 21", { exact: true }))
			.toBeInTheDocument();
	});

	it("stops auto-loading when a page returns no rows even if has_more is true", async () => {
		const page1 = Array.from({ length: 5 }, (_, i) => makeFeed(i + 1));
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: page1.map((f) => ({
				articleId: f.articleId ?? "",
				title: f.title,
				url: f.normalizedUrl,
				sourceName: "Alt",
				imageUrl: "",
				queuedAt: new Date(),
				expiresAt: new Date(Date.now() + 3600_000),
			})),
			cap: 7,
			readCountSince: 0,
		});

		const fetchFn = vi
			.fn()
			.mockResolvedValueOnce({
				data: page1,
				next_cursor: "cursor-2",
				has_more: true,
			})
			.mockResolvedValue({
				data: [],
				next_cursor: "cursor-loop",
				has_more: true,
			});

		await render(FeedGrid, {
			props: {
				unreadOnly: true,
				excludeQueued: true,
				fetchFn,
				onSelectFeed: vi.fn(),
			},
		});

		await settle(400);
		expect(fetchFn).toHaveBeenCalledTimes(2);
	});
});

describe("FeedGrid unreadOnly safety, request generation guards, and next-feed order", () => {
	beforeEach(() => {
		readTodayQueue.reset();
		vi.mocked(getReadTodayQueue).mockReset();
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 0,
		});
	});

	it("never renders feeds with isRead=true when unreadOnly is enabled", async () => {
		const fetchFn = vi.fn().mockResolvedValueOnce({
			data: [
				makeFeed(1, { title: "Read Leakage", isRead: true }),
				makeFeed(2, { title: "Still Unread", isRead: false }),
			],
			next_cursor: "",
			has_more: false,
		});

		await render(FeedGrid, {
			props: {
				unreadOnly: true,
				fetchFn,
				onSelectFeed: vi.fn(),
			},
		});

		await expect
			.element(page.getByText("Still Unread", { exact: true }))
			.toBeInTheDocument();
		expect(page.getByText("Read Leakage", { exact: true }).query()).toBeNull();
	});

	it("ignores stale fetchReplacementFeed responses that resolve after switching to unreadOnly", async () => {
		type FeedPage = {
			data: RenderFeed[];
			next_cursor: string;
			has_more: boolean;
		};
		const replacementDeferred = Promise.withResolvers<FeedPage>();
		let replacementRequested = false;
		let mode: "all" | "unread" = "all";
		const onSelectFeed = vi.fn();
		const fetchFn = vi.fn(async (cursor?: string, limit?: number) => {
			if (cursor === "cursor-all-2" && limit === 1) {
				replacementRequested = true;
				return replacementDeferred.promise;
			}
			if (mode === "all") {
				return {
					data: Array.from({ length: 20 }, (_, i) =>
						makeFeed(i + 1, { title: `All ${i + 1}`, isRead: i === 1 }),
					),
					next_cursor: "cursor-all-2",
					has_more: true,
				};
			}
			return {
				data: [makeFeed(100, { title: "Unread Fresh", isRead: false })],
				next_cursor: "",
				has_more: false,
			};
		});

		let gridApi: FeedGridApi | null = null;
		const onReady = (api: FeedGridApi) => {
			gridApi = api;
		};
		const { rerender } = await render(FeedGrid, {
			props: {
				unreadOnly: false,
				fetchFn,
				onSelectFeed,
				onReady,
			},
		});

		await vi.waitFor(() => expect(gridApi).not.toBeNull());

		// Trigger background replacement fetch in All mode, then toggle unreadOnly=true before it settles.
		(gridApi as FeedGridApi | null)?.fetchReplacementFeed();
		await vi.waitFor(() => expect(replacementRequested).toBe(true));

		mode = "unread";
		await rerender({
			unreadOnly: true,
			fetchFn,
			onSelectFeed,
			onReady,
		});

		await expect
			.element(page.getByText("Unread Fresh", { exact: true }))
			.toBeInTheDocument();

		// Now resolve the stale All-mode replacement response.
		replacementDeferred.resolve({
			data: [makeFeed(300, { title: "Stale Replacement Item", isRead: false })],
			next_cursor: "cursor-stale",
			has_more: true,
		});
		await settle(250);

		expect(
			page.getByText("Stale Replacement Item", { exact: true }).query(),
		).toBeNull();
		await expect
			.element(page.getByText("Unread Fresh", { exact: true }))
			.toBeInTheDocument();
	});

	it("prevents fetchReplacementFeed and auto-refill loadMore from issuing duplicate concurrent fetches on the same cursor", async () => {
		const page1 = Array.from({ length: 20 }, (_, i) => makeFeed(i + 1));
		const cursors: Array<string | undefined> = [];
		const replacementDeferred = Promise.withResolvers<{
			data: RenderFeed[];
			next_cursor: string;
			has_more: boolean;
		}>();

		const fetchFn = vi
			.fn()
			.mockImplementationOnce(async (cursor?: string) => {
				cursors.push(cursor);
				return {
					data: page1,
					next_cursor: "cursor-2",
					has_more: true,
				};
			})
			.mockImplementationOnce((cursor?: string) => {
				cursors.push(cursor);
				return replacementDeferred.promise;
			})
			.mockImplementationOnce(async (cursor?: string) => {
				cursors.push(cursor);
				return {
					data: [makeFeed(22)],
					next_cursor: "",
					has_more: false,
				};
			});

		let gridApi: FeedGridApi | null = null;
		await render(FeedGrid, {
			props: {
				unreadOnly: true,
				fetchFn,
				onSelectFeed: vi.fn(),
				onReady: (api: FeedGridApi) => {
					gridApi = api;
				},
			},
		});

		await vi.waitFor(() => expect(gridApi).not.toBeNull());
		expect(fetchFn).toHaveBeenCalledTimes(1);

		const firstFeed = page1[0];
		expect(firstFeed).toBeDefined();
		if (!firstFeed) return;

		const api = gridApi as FeedGridApi | null;
		api?.removeFeedByUrl(firstFeed.normalizedUrl);
		api?.fetchReplacementFeed();

		await settle(150);
		// Must not issue a second concurrent fetch on cursor-2 while replacement is in flight.
		expect(fetchFn).toHaveBeenCalledTimes(2);
		expect(cursors).toEqual([undefined, "cursor-2"]);

		replacementDeferred.resolve({
			data: [makeFeed(21)],
			next_cursor: "cursor-3",
			has_more: false,
		});
		await settle(150);
	});

	it("computes removeFeedByUrl nextFeedUrl from the rows on screen, in the server's order", async () => {
		const [first, hidden, third] = [
			makeFeed(1),
			makeFeed(2, { isRead: true }),
			makeFeed(3),
		] as const;
		const fetchFn = vi.fn().mockResolvedValueOnce({
			data: [first, hidden, third],
			next_cursor: "",
			has_more: false,
		});

		let gridApi: FeedGridApi | null = null;
		await render(FeedGrid, {
			props: {
				unreadOnly: true,
				fetchFn,
				onSelectFeed: vi.fn(),
				onReady: (api: FeedGridApi) => {
					gridApi = api;
				},
			},
		});
		await vi.waitFor(() => expect(gridApi).not.toBeNull());

		const result = (gridApi as FeedGridApi | null)?.removeFeedByUrl(
			first.normalizedUrl,
		);
		expect(result).toEqual({
			nextFeedUrl: third.normalizedUrl,
			totalCount: 1,
		});
	});
});

function titlesOnScreen(): string[] {
	return Array.from(document.querySelectorAll(".dispatch-title")).map(
		(el) => el.textContent?.trim() ?? "",
	);
}

describe("FeedGrid when a page does not arrive", () => {
	const okPage = (data: RenderFeed[], next_cursor = "") => ({
		data,
		next_cursor,
		has_more: next_cursor !== "",
	});

	beforeEach(async () => {
		readTodayQueue.reset();
		await page.viewport(1280, 800);
	});

	it("keeps the rows already read, asks once, and goes on from the same cursor on Retry", async () => {
		const fetchFn = vi
			.fn()
			.mockResolvedValueOnce(okPage([makeFeed(1), makeFeed(2)], "cursor-2"))
			.mockRejectedValueOnce(new Error("connection lost"))
			.mockResolvedValueOnce(okPage([makeFeed(3)]));
		await render(FeedGrid, { props: { fetchFn, onSelectFeed: vi.fn() } });

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Could not load more.");
		expect(titlesOnScreen()).toEqual(["Dispatch 1", "Dispatch 2"]);
		await settle(500);
		expect(fetchFn).toHaveBeenCalledTimes(2);

		await page.getByRole("button", { name: "Retry" }).click();
		await expect
			.element(page.getByText("Dispatch 3", { exact: true }))
			.toBeInTheDocument();
		expect(fetchFn.mock.calls.map(([cursor]) => cursor)).toEqual([
			undefined,
			"cursor-2",
			"cursor-2",
		]);
		expect(titlesOnScreen()).toEqual([
			"Dispatch 1",
			"Dispatch 2",
			"Dispatch 3",
		]);
		expect(page.getByRole("alert").query()).toBeNull();
	});

	it("shows the server's sentence without the code in front", async () => {
		const fetchFn = vi
			.fn()
			.mockRejectedValue(
				new ConnectError(
					"Please try again. (Error ID: abc123)",
					Code.Unavailable,
				),
			);
		await render(FeedGrid, { props: { fetchFn, onSelectFeed: vi.fn() } });

		await expect
			.element(
				page.getByText("Please try again. (Error ID: abc123)", { exact: true }),
			)
			.toBeInTheDocument();
	});

	it("keeps server-rendered rows when page one fails, and loads page one on Retry", async () => {
		const fetchFn = vi
			.fn()
			.mockRejectedValueOnce(new Error("connection lost"))
			.mockResolvedValueOnce(okPage([makeFeed(1), makeFeed(2)]));
		await render(FeedGrid, {
			props: { fetchFn, onSelectFeed: vi.fn(), initialFeeds: [makeFeed(1)] },
		});

		await expect.element(page.getByRole("alert")).toBeInTheDocument();
		expect(titlesOnScreen()).toEqual(["Dispatch 1"]);

		await page.getByRole("button", { name: "Retry" }).click();
		await expect
			.element(page.getByText("Dispatch 2", { exact: true }))
			.toBeInTheDocument();
		expect(fetchFn.mock.calls.map(([cursor]) => cursor)).toEqual([
			undefined,
			undefined,
		]);
	});

	it("stops offering more once a replacement request finds the wire is finished", async () => {
		const fetchFn = vi
			.fn()
			.mockResolvedValueOnce(
				okPage(
					Array.from({ length: 20 }, (_, i) => makeFeed(i + 1)),
					"cursor-2",
				),
			)
			.mockResolvedValue(okPage([]));
		let gridApi: FeedGridApi | null = null;
		await page.viewport(1280, 400);
		await render(FeedGrid, {
			props: {
				fetchFn,
				onSelectFeed: vi.fn(),
				onReady: (api: FeedGridApi) => {
					gridApi = api;
				},
			},
		});
		await vi.waitFor(() => expect(gridApi).not.toBeNull());

		(gridApi as FeedGridApi | null)?.fetchReplacementFeed();

		await expect
			.element(page.getByText("No more articles"))
			.toBeInTheDocument();
		expect(fetchFn).toHaveBeenCalledTimes(2);
	});
});

describe("FeedGrid order", () => {
	beforeEach(() => readTodayQueue.reset());

	it("shows the rows in the order the server sent them", async () => {
		const fetchFn = vi.fn().mockResolvedValueOnce({
			data: [makeFeed(2), makeFeed(9), makeFeed(5)],
			next_cursor: "",
			has_more: false,
		});
		await render(FeedGrid, { props: { fetchFn, onSelectFeed: vi.fn() } });

		await expect
			.element(page.getByText("Dispatch 5", { exact: true }))
			.toBeInTheDocument();
		expect(titlesOnScreen()).toEqual([
			"Dispatch 2",
			"Dispatch 9",
			"Dispatch 5",
		]);
	});

	it("puts a row that arrived after the server render at the top", async () => {
		const fetchFn = vi.fn().mockResolvedValueOnce({
			data: [makeFeed(9), makeFeed(5)],
			next_cursor: "",
			has_more: false,
		});
		await render(FeedGrid, {
			props: {
				fetchFn,
				onSelectFeed: vi.fn(),
				initialFeeds: [makeFeed(5), makeFeed(2)],
			},
		});

		await expect
			.element(page.getByText("Dispatch 9", { exact: true }))
			.toBeInTheDocument();
		expect(titlesOnScreen()).toEqual([
			"Dispatch 9",
			"Dispatch 5",
			"Dispatch 2",
		]);
	});
});
