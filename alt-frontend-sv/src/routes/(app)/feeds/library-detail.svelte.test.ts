/** The desk's Library: the list on the left, the selected article on the right. */
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page, userEvent } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { registerFavoriteFeedClient } from "#lib/api/client/articles.js";
import {
	getAllFeedsWithCursorClient,
	getFeedsWithCursorClient,
	listSubscriptionsClient,
	updateFeedReadStatusClient,
} from "#lib/api/client/feeds.js";
import { getArticleTagsClient } from "#lib/api/client/tagTrail.js";
import { streamSummarizeWithAbortAdapter } from "#lib/connect/index.js";
import {
	getReadTodayQueue,
	QueueArticleOutcome,
	queueArticle,
	unqueueArticle,
} from "#lib/connect/reading.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import type { ReaderOverlayRouteState } from "#lib/reader/types.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import { CONNECTION_RECOVERY_KEY } from "#lib/stores/connection-recovery.svelte.js";
import { createRenderFeed } from "../../../../tests/fixtures/feeds";

let appState = $state<{ reader?: ReaderOverlayRouteState }>({});
vi.mock("$app/state", () => ({
	page: {
		data: {},
		params: {},
		url: new URL("http://localhost/feeds"),
		get state() {
			return appState;
		},
	},
}));

vi.mock("#lib/api/client/feeds.js", { spy: true });
vi.mock("#lib/api/client/articles.js", { spy: true });
vi.mock("#lib/api/client/tagTrail.js", { spy: true });
vi.mock("#lib/connect/index.js", { spy: true });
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

import { afterNavigate, snapshot } from "$app/navigation";
import Page from "./+page.svelte";
import "../../layout.css";

const [ONE, TWO, THREE] = [1, 2, 3].map(
	(n): RenderFeed => ({
		...createRenderFeed(`wire-${n}`, `https://example.com/wire-${n}`),
		articleId: `article-${n}`,
	}),
) as [RenderFeed, RenderFeed, RenderFeed];

const pause = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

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

let recover: () => void = () => {};
const recovery = {
	subscribe(callback: (info: { reason: string }) => void) {
		recover = () => callback({ reason: "test" });
		return () => {};
	},
};

async function desk(data: RenderFeed[] = [ONE, TWO, THREE]) {
	serve(data);
	await page.viewport(1280, 800);
	const view = await render(Page, {
		props: { data: { initialFeeds: [] } },
		context: new Map([[CONNECTION_RECOVERY_KEY, recovery]]),
	});
	await expect.element(panel()).toBeInTheDocument();
	return view;
}

const panel = () => page.getByRole("region", { name: "Selected article" });
const shown = () => panel().getByRole("heading", { level: 2 });
const row = (feed: RenderFeed) =>
	page.getByRole("button", { name: `Open ${feed.title}` });
const button = (name: string) =>
	panel().getByRole("button", { name, exact: true });
const markButton = (feed: RenderFeed) => button(`Mark as read: ${feed.title}`);

describe("Library on a desk", () => {
	beforeEach(() => {
		readTodayQueue.reset();
		vi.mocked(getReadTodayQueue).mockReset();
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 0,
		});
		vi.mocked(listSubscriptionsClient).mockReset();
		vi.mocked(listSubscriptionsClient).mockResolvedValue([]);
		vi.mocked(updateFeedReadStatusClient).mockReset();
		vi.mocked(updateFeedReadStatusClient).mockResolvedValue(
			undefined as unknown as Awaited<
				ReturnType<typeof updateFeedReadStatusClient>
			>,
		);
		vi.mocked(getArticleTagsClient).mockReset();
		vi.mocked(getArticleTagsClient).mockImplementation(async (id) => [
			{ id, name: `tag-of-${id}` },
		]);
		vi.mocked(registerFavoriteFeedClient).mockReset();
		vi.mocked(registerFavoriteFeedClient).mockResolvedValue({ message: "ok" });
		vi.mocked(openReaderOverlay).mockReset();
		vi.mocked(snapshot).mockClear();
		vi.mocked(afterNavigate).mockClear();
		appState = {};
	});

	it("starts on the first row and changes with a press, opening nothing", async () => {
		await desk();
		await expect.element(shown()).toHaveTextContent(ONE.title);
		// The panel stands clear of the rule that parts it from the list.
		const edge = document.querySelector(".list")?.getBoundingClientRect().right;
		expect(
			shown().element().getBoundingClientRect().left - (edge ?? 0),
		).toBeGreaterThanOrEqual(24);
		await expect.element(row(ONE)).toHaveAttribute("aria-current", "true");

		await row(TWO).click();

		await expect.element(shown()).toHaveTextContent(TWO.title);
		await expect.element(row(TWO)).toHaveAttribute("aria-current", "true");
		expect(row(ONE).element().getAttribute("aria-current")).toBeNull();
		await expect.element(panel()).toMatchTextContent(TWO.excerpt ?? "");
		await expect
			.element(panel().getByRole("link", { name: "tag-of-article-2" }))
			.toHaveAttribute("href", "/articles/by-tag?tag=tag-of-article-2");
		expect(openReaderOverlay).not.toHaveBeenCalled();
		// The list keeps to titles; its actions are on the right.
		expect(document.querySelector("article .excerpt")).toBeNull();
		expect(document.querySelector("article .a-btn")).toBeNull();
	});

	it("opens the reader at the selected article from Read", async () => {
		await desk();
		await row(TWO).click();

		await button("Read").click();

		expect(openReaderOverlay).toHaveBeenCalledTimes(1);
		expect(vi.mocked(openReaderOverlay).mock.calls[0]?.[0].currentIndex).toBe(
			1,
		);
	});

	it("keeps the selection and asks for tags once across a rotation", async () => {
		await desk();
		await row(TWO).click();
		await expect
			.poll(() => vi.mocked(getArticleTagsClient).mock.calls.length)
			.toBe(2);

		await page.viewport(820, 1180);
		await pause(200);
		await expect.element(panel()).not.toBeInTheDocument();
		await page.viewport(1280, 800);

		await expect.element(shown()).toHaveTextContent(TWO.title);
		expect(getArticleTagsClient).toHaveBeenCalledTimes(2);
	});

	it("moves to the next row when the selected one is marked read, once per press", async () => {
		await desk();

		(markButton(ONE).element() as HTMLElement).focus();
		(markButton(ONE).element() as HTMLElement).click();

		await expect.element(shown()).toHaveFocus();
		await expect.element(shown()).toHaveTextContent(TWO.title);
		// The second half of a double click lands on the next article's button.
		(markButton(TWO).element() as HTMLElement).click();
		await pause(100);
		await expect.element(shown()).toHaveTextContent(TWO.title);
		await pause(500);
		await markButton(TWO).click();
		await expect.element(shown()).toHaveTextContent(THREE.title);
		await pause(600);
		await markButton(THREE).click();
		await expect.element(panel()).not.toBeInTheDocument();
	});

	it("never shows the tags of the article before", async () => {
		const slow = Promise.withResolvers<{ id: string; name: string }[]>();
		vi.mocked(getArticleTagsClient).mockImplementationOnce(() => slow.promise);
		await desk();

		await row(TWO).click();
		slow.resolve([{ id: "1", name: "stale" }]);

		await expect
			.element(panel().getByRole("link", { name: "tag-of-article-2" }))
			.toBeInTheDocument();
		expect(page.getByRole("link", { name: "stale" }).query()).toBeNull();
	});

	it("leaves the tags out when they cannot be had", async () => {
		vi.mocked(getArticleTagsClient).mockRejectedValue(new Error("boom"));
		await desk();
		await pause(100);

		expect(panel().getByRole("heading", { name: "Tags" }).query()).toBeNull();
		expect(page.getByRole("alert").query()).toBeNull();
	});

	it("adds to Favorites once and remembers it", async () => {
		await desk();

		await button("Add to Favorites").click();
		await expect.element(panel()).toMatchTextContent("Added to Favorites");
		await row(TWO).click();
		await row(ONE).click();

		await expect.element(panel()).toMatchTextContent("Added to Favorites");
		expect(button("Add to Favorites").query()).toBeNull();
		expect(vi.mocked(registerFavoriteFeedClient).mock.calls).toEqual([
			[ONE.normalizedUrl],
		]);
	});

	it("says so when Favorites cannot be saved", async () => {
		vi.mocked(registerFavoriteFeedClient).mockRejectedValueOnce(
			new Error("boom"),
		);
		await desk();

		await button("Add to Favorites").click();
		await expect
			.element(panel().getByRole("alert"))
			.toMatchTextContent(
				"Could not add to Favorites. The article is still here.",
			);
		await button("Retry").click();

		await expect.element(panel()).toMatchTextContent("Added to Favorites");
	});

	it("summarizes in the panel and stops when another row is chosen", async () => {
		const controller = new AbortController();
		vi.mocked(streamSummarizeWithAbortAdapter).mockImplementation(
			(_transport, _options, onChunk) => {
				onChunk("Short version.");
				return controller;
			},
		);
		await desk();

		await button("Summarize").click();
		await expect.element(panel()).toMatchTextContent("Short version.");
		expect(
			vi.mocked(streamSummarizeWithAbortAdapter).mock.calls[0]?.[1],
		).toMatchObject({ feedUrl: ONE.normalizedUrl, articleId: "article-1" });
		await row(TWO).click();

		expect(controller.signal.aborted).toBe(true);
		await expect.element(panel()).not.toMatchTextContent("Short version.");
	});

	it("queues for Read today and offers Undo once the row has left", async () => {
		vi.mocked(queueArticle).mockResolvedValue({
			outcome: QueueArticleOutcome.QUEUED,
			items: [],
			cap: 7,
		} as unknown as Awaited<ReturnType<typeof queueArticle>>);
		vi.mocked(unqueueArticle).mockResolvedValue(undefined as never);
		await desk();
		await page.getByRole("button", { name: "Unread", exact: true }).click();

		await button("Read today").click();

		await expect.element(shown()).toHaveTextContent(TWO.title);
		await expect
			.element(
				page.getByRole("status").filter({ hasText: "Added to Read today" }),
			)
			.toBeInTheDocument();
		await page.getByRole("button", { name: "Undo" }).click();
		await expect.element(row(ONE)).toBeInTheDocument();
		expect(vi.mocked(unqueueArticle).mock.calls[0]?.[1]).toEqual({
			articleId: "article-1",
		});
	});

	it("says so when Read today cannot take the article", async () => {
		vi.mocked(queueArticle).mockRejectedValue(new Error("boom"));
		await desk();

		await button("Read today").click();

		await expect
			.element(panel().getByRole("alert"))
			.toMatchTextContent("Could not add to Read today.");
		await expect.element(shown()).toHaveTextContent(ONE.title);
	});

	it("offers no Read today without an article ID, and links the original", async () => {
		await desk([{ ...ONE, articleId: undefined }]);

		expect(button("Read today").query()).toBeNull();
		expect(getArticleTagsClient).not.toHaveBeenCalled();
		await expect
			.element(panel().getByRole("link", { name: "Open original" }))
			.toHaveAttribute("rel", "noopener noreferrer");
	});

	it("is reached from a row by keyboard and left by Escape", async () => {
		await desk();
		(row(TWO).element() as HTMLElement).focus();

		await userEvent.keyboard("{Enter}");
		await expect.element(shown()).toHaveFocus();
		await userEvent.tab();
		await expect.element(button("Read")).toHaveFocus();
		await userEvent.keyboard("{Escape}");

		await expect.element(row(TWO)).toHaveFocus();
	});

	const saved = () => {
		const calls = vi.mocked(snapshot).mock.calls;
		return calls.find(([o]) => o.id === "library-selection")?.[0];
	};

	it("comes back to the selected article after a tag's page", async () => {
		const view = await desk();
		await row(TWO).click();
		const kept = saved()?.capture();
		expect(kept).toBe(TWO.normalizedUrl);
		await view.unmount();
		vi.mocked(snapshot).mockClear();
		vi.mocked(afterNavigate).mockClear();

		await desk();
		for (const [after] of vi.mocked(afterNavigate).mock.calls) {
			after({ type: "popstate" } as Parameters<typeof after>[0]);
		}
		saved()?.restore(kept as never);

		await expect.element(shown()).toHaveTextContent(TWO.title);
	});

	const summarizes = () =>
		vi
			.mocked(streamSummarizeWithAbortAdapter)
			.mockImplementation((_transport, _options, onChunk) => {
				setTimeout(() => onChunk("Short version."), 50);
				return new AbortController();
			});

	it("hands the focus on when the pressed button goes", async () => {
		summarizes();
		await desk();
		const said = panel().getByRole("status");
		await expect.element(said).toBeInTheDocument();

		(button("Summarize").element() as HTMLElement).focus();
		await userEvent.keyboard("{Enter}");
		await expect
			.element(panel().getByRole("heading", { name: "Summary by Alt" }))
			.toHaveFocus();

		(button("Add to Favorites").element() as HTMLElement).focus();
		await userEvent.keyboard("{Enter}");
		await expect.element(said).toHaveTextContent("Added to Favorites");
		await expect.element(said).toHaveFocus();
	});

	it("leaves the focus alone when the reader has moved it", async () => {
		const saving = Promise.withResolvers<{ message: string }>();
		vi.mocked(registerFavoriteFeedClient).mockReturnValue(saving.promise);
		await desk();

		await button("Add to Favorites").click();
		(button("Read").element() as HTMLElement).focus();
		saving.resolve({ message: "ok" });

		await expect.element(panel()).toMatchTextContent("Added to Favorites");
		await expect.element(button("Read")).toHaveFocus();
	});

	it("names the article when a save fails after its panel has gone", async () => {
		const favorite = Promise.withResolvers<{ message: string }>();
		vi.mocked(registerFavoriteFeedClient).mockReturnValue(favorite.promise);
		const queue = Promise.withResolvers<never>();
		vi.mocked(queueArticle).mockReturnValue(queue.promise);
		await desk();

		await button("Add to Favorites").click();
		await row(TWO).click();
		favorite.reject(new Error("boom"));
		await expect
			.element(page.getByText(`${ONE.title}: Could not add to Favorites.`))
			.toBeInTheDocument();

		await pause(600);
		await button("Read today").click();
		await row(ONE).click();
		queue.reject(new Error("boom"));
		await expect
			.element(page.getByText(`${TWO.title}: Could not add to Read today.`))
			.toBeInTheDocument();
	});

	const reading = () => {
		appState = { reader: {} as ReaderOverlayRouteState };
	};

	it("leaves Escape to the reader open over it", async () => {
		await desk();
		(button("Read").element() as HTMLElement).focus();
		reading();

		await userEvent.keyboard("{Escape}");

		await expect.element(button("Read")).toHaveFocus();
	});

	it("goes to the next title when the reader closes on a marked article", async () => {
		await desk();
		await button("Read").click();
		const context = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		reading();
		const item = context?.items?.[0];
		if (item) await context?.onMarkAsRead?.(item);
		await expect.element(shown()).toHaveTextContent(TWO.title);
		(document.activeElement as HTMLElement | null)?.blur();

		appState = {};

		await expect.element(shown()).toHaveFocus();
	});

	it("puts the focus on the row when the window narrows", async () => {
		await desk();
		(button("Read").element() as HTMLElement).focus();

		await page.viewport(820, 1180);

		await expect.element(row(ONE)).toHaveFocus();
	});

	it("asks for no tags while the panel is hidden", async () => {
		await desk();
		await page.viewport(820, 1180);
		await pause(200);

		await page
			.getByRole("button", { name: `Mark as read: ${ONE.title}` })
			.click();
		await pause(200);
		expect(getArticleTagsClient).toHaveBeenCalledTimes(1);

		await page.viewport(1280, 800);
		await expect
			.element(panel().getByRole("link", { name: "tag-of-article-2" }))
			.toBeInTheDocument();
		expect(getArticleTagsClient).toHaveBeenCalledTimes(2);
	});

	it("keeps the summary when a recovered connection reloads the list", async () => {
		summarizes();
		await desk();
		await button("Summarize").click();
		await expect.element(panel()).toMatchTextContent("Short version.");

		recover();
		await pause(300);

		await expect.element(panel()).toMatchTextContent("Short version.");
		expect(streamSummarizeWithAbortAdapter).toHaveBeenCalledTimes(1);
		expect(getArticleTagsClient).toHaveBeenCalledTimes(1);
	});

	const slowReload = () => {
		const page1 =
			Promise.withResolvers<
				Awaited<ReturnType<typeof getFeedsWithCursorClient>>
			>();
		for (const fn of [getFeedsWithCursorClient, getAllFeedsWithCursorClient]) {
			vi.mocked(fn).mockReturnValue(page1.promise);
		}
		return page1;
	};

	it("keeps the article through two recoveries in a row", async () => {
		await desk();
		await row(TWO).click();
		slowReload();

		recover();
		await pause(50);
		recover();
		await pause(200);

		await expect.element(shown()).toHaveTextContent(TWO.title);
	});

	it("drops the kept article as soon as the filter changes", async () => {
		await desk();
		slowReload();
		recover();
		await pause(100);

		await page.getByRole("button", { name: "Unread", exact: true }).click();

		await expect.element(panel()).not.toBeInTheDocument();
	});

	it("opens the article itself from Read while the list is reloading", async () => {
		await desk();
		await row(TWO).click();
		slowReload();
		recover();
		await pause(100);

		await button("Read").click();

		const context = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		expect(context?.items?.map((item) => item.url)).toEqual([
			TWO.normalizedUrl,
		]);
		expect(context?.currentIndex).toBe(0);
	});

	const MANY = Array.from(
		{ length: 40 },
		(_, i): RenderFeed => ({
			...createRenderFeed(`long-${i}`, `https://example.com/long-${i}`),
		}),
	);

	it("keeps the list where it was when a touched panel is hidden", async () => {
		await desk(MANY);
		await page.viewport(1180, 820);
		(button("Read").element() as HTMLElement).focus();
		window.scrollTo(0, 1500);

		await page.viewport(820, 1180);
		await pause(200);

		expect(window.scrollY).toBeGreaterThan(1000);
	});

	it("takes no focus once it has left the panel", async () => {
		await desk();
		(button("Read").element() as HTMLElement).focus();
		(document.activeElement as HTMLElement).blur();

		await page.viewport(820, 1180);
		await pause(200);

		expect(document.activeElement).toBe(document.body);
	});

	it("keeps the focus in the panel when Retry goes", async () => {
		vi.mocked(registerFavoriteFeedClient).mockRejectedValueOnce(
			new Error("boom"),
		);
		let streams = 0;
		vi.mocked(streamSummarizeWithAbortAdapter).mockImplementation(
			(_transport, _options, _chunk, _meta, _done, onError) => {
				// The hook tries a transient failure once more by itself.
				if (++streams <= 2) setTimeout(() => onError?.(new Error("boom")), 20);
				return new AbortController();
			},
		);
		await desk();

		await button("Add to Favorites").click();
		await expect.element(button("Retry")).toBeInTheDocument();
		(button("Retry").element() as HTMLElement).focus();
		await userEvent.keyboard("{Enter}");
		await expect.element(panel().getByRole("status")).toHaveFocus();

		await button("Summarize").click();
		await expect.element(button("Retry")).toBeInTheDocument();
		(button("Retry").element() as HTMLElement).focus();
		await userEvent.keyboard("{Enter}");
		await pause(50);
		expect(document.activeElement?.textContent).toContain("Summar");
	});
});
