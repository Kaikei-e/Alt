/**
 * `/feeds/search` (Archive Desk) across a rotation.
 *
 * Search is the one feed route that is not a `FeedGrid` page: the desk and the
 * phone read a different RPC shape (offset cursors, `SearchFeedItem`) through a
 * different pipeline, so there is no shared grid to hoist. What they *did*
 * share was the bug — the phone's whole session (the query, the results, the
 * offset) lived inside `SearchFeedsClient`, inside the `{#if isDesktop()}`, so
 * turning the phone threw it away and left an empty search box.
 *
 * The fix is the same idea applied to state rather than to markup: the page
 * owns the session, the branch owns only the rendering.
 */
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { searchFeedsClient } from "#lib/api/client/feeds.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import { assertDefined } from "#lib/test-utils/assert.js";

// Only the leaf module is mocked: `#lib/api/client/index.js` re-exports from it, so
// mocking both would give the two import paths two different spies and the
// component under test would call the one the assertions do not watch.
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

vi.mock("$app/state", () => ({
	page: mockPageState,
}));

const { gotoMock } = vi.hoisted(() => ({ gotoMock: vi.fn() }));
vi.mock("$app/navigation", () => ({
	afterNavigate: vi.fn(),
	goto: gotoMock,
	snapshot: vi.fn(),
}));

import Page from "./+page.svelte";

const PORTRAIT = { width: 393, height: 851 };
const LANDSCAPE = { width: 851, height: 393 };

const HIT = {
	title: "Svelte 5 runes in anger",
	description: "What changed and what it costs.",
	link: "https://example.com/runes",
	published: "2026-08-01T00:00:00Z",
	article_id: "art-1",
};

async function settle(ms = 250) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

describe("Archive Desk search continuity across a rotation", () => {
	beforeEach(() => {
		mockPageState.url = new URL("http://localhost/feeds/search");
		vi.mocked(openReaderOverlay).mockReset();
		vi.mocked(searchFeedsClient).mockReset();
		vi.mocked(searchFeedsClient).mockResolvedValue({
			results: [HIT],
			error: null,
			next_cursor: null,
			has_more: false,
		} as unknown as Awaited<ReturnType<typeof searchFeedsClient>>);
	});

	it("keeps the phone's results and its query across a rotation round trip", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(300);

		await page.getByTestId("search-input").fill("runes");
		await settle(200);
		await page.getByRole("button", { name: "SEARCH" }).click();
		await settle(500);

		await expect.element(page.getByText(HIT.title)).toBeInTheDocument();
		const searches = vi.mocked(searchFeedsClient).mock.calls.length;

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(400);
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle(400);

		// The results survived the trip, and nothing was re-requested to make
		// that true.
		await expect.element(page.getByText(HIT.title)).toBeInTheDocument();
		expect(vi.mocked(searchFeedsClient).mock.calls.length).toBe(searches);
		await expect.element(page.getByTestId("search-input")).toHaveValue("runes");
	});

	it("carries a query typed on the phone into the desk's search box", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(300);

		await page.getByTestId("search-input").fill("runes");
		await settle(200);

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(400);

		// Two boxes over one query. Rotating mid-search used to hand the reader
		// an empty field and no way to tell what they had been looking for.
		await expect.element(page.getByRole("searchbox")).toHaveValue("runes");
	});

	it("names only the fields that the search looks at", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);

		await expect
			.element(page.getByRole("searchbox"))
			.toHaveAttribute("placeholder", "Search by title or content...");
	});

	it("opens the unified reader overlay on desktop search result click", async () => {
		await page.viewport(1280, 800);
		await render(Page);
		await settle(300);

		await page.getByRole("searchbox").fill("runes");
		await page.getByRole("button", { name: "SEARCH" }).click();
		await settle(500);

		await page.getByRole("button", { name: `Open ${HIT.title}` }).click();

		expect(openReaderOverlay).toHaveBeenCalledTimes(1);
		const ctx = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		expect(ctx?.surface).toBe(ReadingSurface.OTHER);
		expect(ctx?.currentIndex).toBe(0);
		expect(ctx?.items?.[0]?.url).toBe(HIT.link);
		expect(document.querySelector('[role="dialog"]')).toBeNull();
	});
});

describe("/feeds/search?q= initial search request count", () => {
	const DESKTOP = { width: 1280, height: 800 };

	beforeEach(() => {
		mockPageState.url = new URL("http://localhost/feeds/search?q=runes");
		vi.mocked(searchFeedsClient).mockReset();
		vi.mocked(searchFeedsClient).mockResolvedValue({
			results: [HIT],
			error: null,
			next_cursor: null,
			has_more: false,
		} as unknown as Awaited<ReturnType<typeof searchFeedsClient>>);
	});

	it("sends the search once when opened on desktop with ?q=", async () => {
		await page.viewport(DESKTOP.width, DESKTOP.height);
		await render(Page);
		await settle(400);

		await expect.element(page.getByText(HIT.title)).toBeInTheDocument();
		expect(vi.mocked(searchFeedsClient)).toHaveBeenCalledTimes(1);
	});

	it("shows the desk's results when a phone opened with ?q= is turned", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(400);
		await expect.element(page.getByRole("searchbox")).toHaveValue("runes");
		await expect.element(page.getByText(HIT.title)).toBeInTheDocument();
		expect(vi.mocked(searchFeedsClient)).toHaveBeenCalledTimes(2);

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle(400);
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(400);
		expect(vi.mocked(searchFeedsClient)).toHaveBeenCalledTimes(2);
	});

	it("sends the search once when opened on mobile with ?q=", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		await expect.element(page.getByText(HIT.title)).toBeInTheDocument();
		expect(vi.mocked(searchFeedsClient)).toHaveBeenCalledTimes(1);
	});
});

describe("/feeds/search next pages", () => {
	const DESK = { width: 1280, height: 800 };
	type Answer = Awaited<ReturnType<typeof searchFeedsClient>>;

	const answer = (title: string, next: number | null = null): Answer => ({
		results: [
			{
				...HIT,
				title,
				article_id: title,
				link: `https://example.com/${title}`,
			},
		],
		error: null,
		next_cursor: next,
		has_more: next !== null,
	});
	const failure: Answer = {
		results: [],
		error: "The line dropped",
		next_cursor: null,
		has_more: false,
	};
	const box = () =>
		page.elementLocator(assertDefined(document.querySelector("input")));

	beforeEach(() => {
		mockPageState.url = new URL("http://localhost/feeds/search?q=runes");
		gotoMock.mockReset();
		vi.mocked(searchFeedsClient).mockReset();
	});

	for (const viewport of [PORTRAIT, DESK]) {
		it(`asks once when the next page fails and again on Retry, at ${viewport.width}px`, async () => {
			vi.mocked(searchFeedsClient)
				.mockResolvedValueOnce(answer("First", 20))
				.mockResolvedValue(failure);
			await page.viewport(viewport.width, viewport.height);
			await render(Page);

			await expect
				.element(page.getByRole("alert"))
				.toMatchTextContent("Could not load more.");
			await settle(1000);
			expect(searchFeedsClient).toHaveBeenCalledTimes(2);
			await expect.element(page.getByText("First")).toBeVisible();
			await expect
				.element(page.getByText(/No more results/))
				.not.toBeInTheDocument();

			vi.mocked(searchFeedsClient).mockResolvedValue(answer("Second"));
			await page.getByRole("button", { name: "Retry" }).click();
			await expect.element(page.getByText("Second")).toBeVisible();
			expect(vi.mocked(searchFeedsClient).mock.calls.at(-1)).toEqual([
				"runes",
				20,
				20,
			]);
		});

		it(`pages through the words searched, not the words being typed, at ${viewport.width}px`, async () => {
			const second = Promise.withResolvers<Answer>();
			vi.mocked(searchFeedsClient)
				.mockResolvedValueOnce(answer("First", 20))
				.mockReturnValueOnce(second.promise)
				.mockResolvedValueOnce(answer("Third"));
			await page.viewport(viewport.width, viewport.height);
			await render(Page);
			await expect
				.poll(() => vi.mocked(searchFeedsClient).mock.calls.length)
				.toBe(2);

			await box().fill("signals");
			second.resolve(answer("Second", 40));
			await expect.element(page.getByText("Third")).toBeVisible();

			expect(
				vi.mocked(searchFeedsClient).mock.calls.map(([words]) => words),
			).toEqual(["runes", "runes", "runes"]);
		});

		it(`drops a page of the search before, at ${viewport.width}px`, async () => {
			const late = Promise.withResolvers<Answer>();
			vi.mocked(searchFeedsClient)
				.mockResolvedValueOnce(answer("First", 20))
				.mockReturnValueOnce(late.promise)
				.mockResolvedValueOnce(answer("About signals"));
			await page.viewport(viewport.width, viewport.height);
			await render(Page);
			await expect
				.poll(() => vi.mocked(searchFeedsClient).mock.calls.length)
				.toBe(2);

			await box().fill("signals");
			await page.getByRole("button", { name: "SEARCH" }).click();
			await expect.element(page.getByText("About signals")).toBeVisible();
			late.resolve(answer("Late runes"));
			await settle();

			await expect.element(page.getByText("About signals")).toBeVisible();
			await expect
				.element(page.getByText("Late runes"))
				.not.toBeInTheDocument();
		});

		it(`puts the words of a new search in the address, at ${viewport.width}px`, async () => {
			vi.mocked(searchFeedsClient).mockResolvedValue(answer("First"));
			await page.viewport(viewport.width, viewport.height);
			await render(Page);
			await expect.element(page.getByText("First")).toBeVisible();
			expect(gotoMock).not.toHaveBeenCalled();

			await box().fill("signals? runes");
			await page.getByRole("button", { name: "SEARCH" }).click();

			await expect
				.poll(() => gotoMock.mock.calls)
				.toEqual([
					[
						"/feeds/search?q=signals%3F%20runes",
						{ replace: true, reset: false },
					],
				]);
		});
	}
});
