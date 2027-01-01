import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { getFavoriteFeedsWithCursorClient } from "#lib/api/client/feeds.js";
import {
	registerFavoriteFeedClient,
	removeFavoriteFeedClient,
} from "#lib/api/client/index.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import { assertDefined } from "#lib/test-utils/assert.js";

// Spy-mode automocks keep every export bound and let each test override only
// the network calls.
vi.mock("#lib/api/client/feeds.js", { spy: true });
vi.mock("#lib/api/client/index.js", { spy: true });
vi.mock("#lib/api/client/articles.js", { spy: true });
vi.mock("#lib/reader/reader-overlay.svelte.js", () => ({
	openReaderOverlay: vi.fn(),
	replaceReaderOverlayItems: vi.fn(),
	closeReaderOverlay: vi.fn(),
	updateReaderOverlayArticleId: vi.fn(),
	navigateReaderOverlay: vi.fn(),
	getReaderOverlaySession: vi.fn(),
	resetReaderOverlaySessions: vi.fn(),
}));

import Page from "./+page.svelte";
import "../../../layout.css";

const PORTRAIT = { width: 820, height: 1180 };
const LANDSCAPE = { width: 1180, height: 820 };

const clipping: RenderFeed = {
	id: "feed-1",
	title: "A Clipped Dispatch",
	description: "kept for later",
	link: "https://example.com/clipped",
	published: "2026-08-01T00:00:00Z",
	mergedTagsLabel: "",
	normalizedUrl: "https://example.com/clipped",
	excerpt: "kept for later",
};

/** The media query listener fires off a browser event, so yield a frame. */
async function settle(ms = 80) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

describe("Clippings File page", () => {
	beforeEach(() => {
		vi.mocked(openReaderOverlay).mockReset();
		vi.mocked(getFavoriteFeedsWithCursorClient).mockReset();
		vi.mocked(getFavoriteFeedsWithCursorClient).mockResolvedValue({
			data: [clipping],
			next_cursor: undefined,
			has_more: false,
		} as unknown as Awaited<
			ReturnType<typeof getFavoriteFeedsWithCursorClient>
		>);
	});

	it("lists the clippings when the app opens on a phone", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);

		await expect
			.element(page.getByText("A Clipped Dispatch"))
			.toBeInTheDocument();
	});

	it("lists the clippings after a landscape start is rotated upright", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await settle();

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle();

		// The phone list was fetched in `onMount` behind an `isMobile()` guard,
		// so a session that started in landscape never fetched it — and
		// `mobileIsLoading` starts as `true`, leaving "Retrieving your
		// clippings…" on screen with nothing on its way.
		await expect
			.element(page.getByText("A Clipped Dispatch"))
			.toBeInTheDocument();
	});

	it("keeps the phone list across a round trip instead of dropping back to loading", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await expect
			.element(page.getByText("A Clipped Dispatch"))
			.toBeInTheDocument();

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle();
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle();

		// Rotating away and back must not reset the list to its loading state:
		// the fetch is a once-per-side job, not a once-per-rotation one.
		await expect
			.element(page.getByText("A Clipped Dispatch"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText(/Loading favorites/))
			.not.toBeInTheDocument();
	});
});

/**
 * The clippings file across a rotation.
 *
 * The desktop arm of this page rendered a `<FeedGrid>`; the phone arm rendered
 * a second, hand-rolled copy of the same thing directly in the page —
 * `mobileFeeds` / `mobileNextCursor` / `mobileHasMore` plus its own
 * `infiniteScroll`. Flipping the `{#if}` destroyed whichever one was live, so a
 * rotation re-fetched page one and dropped every page the reader had scrolled
 * to, and a clipping they had just removed came back.
 *
 * Node identity is the only way to tell those apart: both arms render "a list
 * of clippings" and the markup looks the same either way.
 */
function gridRoot(): HTMLElement | null {
	return document.querySelector<HTMLElement>(".wire-container");
}

function cardCount(): number {
	return (
		gridRoot()?.querySelector('[data-testid="favorites-list"]')?.children
			.length ?? 0
	);
}

const MANY: RenderFeed[] = Array.from({ length: 4 }, (_, i) => ({
	...clipping,
	id: `clip-${i + 1}`,
	title: `Clipping ${i + 1}`,
	link: `https://example.com/clip-${i + 1}`,
	normalizedUrl: `https://example.com/clip-${i + 1}`,
}));

describe("Clippings File continuity across a rotation", () => {
	beforeEach(() => {
		vi.mocked(openReaderOverlay).mockReset();
		vi.mocked(getFavoriteFeedsWithCursorClient).mockReset();
		vi.mocked(getFavoriteFeedsWithCursorClient).mockResolvedValue({
			data: MANY,
			next_cursor: undefined,
			has_more: false,
		} as unknown as Awaited<
			ReturnType<typeof getFavoriteFeedsWithCursorClient>
		>);
		vi.mocked(registerFavoriteFeedClient).mockReset();
		vi.mocked(registerFavoriteFeedClient).mockResolvedValue({ message: "ok" });
		vi.mocked(removeFavoriteFeedClient).mockReset();
		vi.mocked(removeFavoriteFeedClient).mockResolvedValue(
			undefined as unknown as Awaited<
				ReturnType<typeof removeFavoriteFeedClient>
			>,
		);
	});

	it("keeps the same list element across a 1180 -> 820 -> 1180 round trip", async () => {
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

		expect(gridRoot()).toBe(before);
		expect(gridRoot()?.dataset.identityProbe).toBe("landscape");
	});

	it("does not re-fetch the clippings, or lose any, when the tablet is rotated", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		const fetchesBefore = vi.mocked(getFavoriteFeedsWithCursorClient).mock.calls
			.length;
		expect(cardCount()).toBe(MANY.length);

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(400);
		expect(cardCount()).toBe(MANY.length);
		expect(vi.mocked(getFavoriteFeedsWithCursorClient).mock.calls.length).toBe(
			fetchesBefore,
		);

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle(400);
		expect(cardCount()).toBe(MANY.length);
		expect(vi.mocked(getFavoriteFeedsWithCursorClient).mock.calls.length).toBe(
			fetchesBefore,
		);
	});

	it("keeps a removed clipping out of the list after a rotation", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);
		expect(cardCount()).toBe(MANY.length);

		await page
			.getByRole("button", { name: /^Remove from Favorites/ })
			.first()
			.click();
		await settle(400);
		expect(cardCount()).toBe(MANY.length - 1);

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(400);
		expect(cardCount()).toBe(MANY.length - 1);

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle(400);
		expect(cardCount()).toBe(MANY.length - 1);
	});

	it("removes one clipping when Remove is pressed twice", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		const box = page
			.getByRole("button", { name: /^Remove from Favorites/ })
			.first()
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

		expect(vi.mocked(removeFavoriteFeedClient).mock.calls).toEqual([
			["https://example.com/clip-1"],
		]);
	});

	it("says so when the server refuses to remove a clipping", async () => {
		vi.mocked(removeFavoriteFeedClient).mockRejectedValue(new Error("boom"));
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		await page
			.getByRole("button", { name: /^Remove from Favorites/ })
			.first()
			.click();

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent(
				"Could not confirm the removal. Reload to see if it is still in Favorites.",
			);
		expect(cardCount()).toBe(MANY.length);
		// The offer to undo must not go on saying it was done.
		expect(page.getByRole("button", { name: "Undo" }).query()).toBeNull();

		vi.mocked(removeFavoriteFeedClient).mockResolvedValue({ message: "ok" });
		await settle(600);
		await page.getByRole("button", { name: "Retry" }).click();
		await settle(100);
		expect(cardCount()).toBe(MANY.length - 1);
		expect(page.getByRole("alert").query()).toBeNull();
	});

	it("takes a removal the server has no record of as done", async () => {
		vi.mocked(removeFavoriteFeedClient).mockRejectedValue(
			new ConnectError("favorite feed not found", Code.NotFound),
		);
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		await page
			.getByRole("button", { name: /^Remove from Favorites/ })
			.first()
			.click();
		await settle(100);

		expect(cardCount()).toBe(MANY.length - 1);
		expect(page.getByRole("alert").query()).toBeNull();
	});

	it("adds the article back when the removal is undone", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		await page
			.getByRole("button", { name: /^Remove from Favorites/ })
			.first()
			.click();
		await page.getByRole("button", { name: "Undo" }).click();

		await expect.poll(cardCount).toBe(MANY.length);
		await expect
			.poll(() => vi.mocked(registerFavoriteFeedClient).mock.calls)
			.toEqual([["https://example.com/clip-1"]]);
	});

	it("says so when an undone removal cannot be saved", async () => {
		vi.mocked(registerFavoriteFeedClient).mockRejectedValue(new Error("boom"));
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		await page
			.getByRole("button", { name: /^Remove from Favorites/ })
			.first()
			.click();
		await page.getByRole("button", { name: "Undo" }).click();

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Could not put “Clipping 1” back.");
		expect(cardCount()).toBe(MANY.length - 1);

		vi.mocked(registerFavoriteFeedClient).mockResolvedValue({ message: "ok" });
		await settle(600);
		await page.getByRole("button", { name: "Retry" }).click();
		await expect.poll(cardCount).toBe(MANY.length);
	});

	const remove = (n: number) =>
		page.getByRole("button", {
			name: `Remove from Favorites: Clipping ${n}`,
		});

	it("waits for the add back before removing the same article again", async () => {
		const adding = Promise.withResolvers<{ message: string }>();
		vi.mocked(registerFavoriteFeedClient).mockReturnValue(adding.promise);
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		await remove(1).click();
		await page.getByRole("button", { name: "Undo" }).click();
		await settle(600);
		await remove(1).click();
		await settle(100);
		expect(removeFavoriteFeedClient).toHaveBeenCalledTimes(1);

		adding.resolve({ message: "ok" });
		await expect
			.poll(() => vi.mocked(removeFavoriteFeedClient).mock.calls.length)
			.toBe(2);
		expect(cardCount()).toBe(MANY.length - 1);
		expect(page.getByRole("alert").query()).toBeNull();
	});

	it("names every article that could not be put back", async () => {
		vi.mocked(registerFavoriteFeedClient).mockRejectedValue(new Error("boom"));
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		for (const n of [1, 2]) {
			await remove(n).click();
			await page.getByRole("button", { name: "Undo" }).click();
			await settle(600);
		}

		expect(
			page
				.getByRole("alert")
				.elements()
				.map((el) => el.textContent),
		).toEqual([
			expect.stringContaining("Could not put “Clipping 1” back."),
			expect.stringContaining("Could not put “Clipping 2” back."),
		]);
	});

	it("keeps the source close under the title, with a row's worth to press", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		const box = (el: Element) => el.getBoundingClientRect();
		const row = document.querySelector(".entry");
		const title = row?.querySelector(".t-row");
		const source = row?.querySelector(".from");
		if (!row || !title || !source) throw new Error("no row");

		expect(box(source).top - box(title).bottom).toBeLessThanOrEqual(12);
		expect(box(remove(1).element()).height).toBeGreaterThanOrEqual(44);
		expect(box(row).height).toBeGreaterThanOrEqual(48);
		// Pressing the source line opens the article too.
		const at = box(source);
		expect(
			document
				.elementFromPoint(at.left + 4, at.top + at.height / 2)
				?.getAttribute("aria-label"),
		).toBe("Open Clipping 1");
	});

	it("moves focus to the next row when the removed one had it", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		const first = page
			.getByRole("button", { name: /^Remove from Favorites/ })
			.first()
			.element() as HTMLElement;
		first.focus();
		first.click();

		await expect
			.poll(() => document.activeElement?.getAttribute("aria-label"))
			.toBe("Open Clipping 2");
	});

	it("is called Favorites", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);

		await expect
			.element(page.getByRole("heading", { level: 1, name: "Favorites" }))
			.toBeInTheDocument();
		expect(document.title).toBe("Favorites - Alt");
	});

	it("opens the unified reader overlay on mobile Details and desktop card click", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		const firstFeed = assertDefined(MANY[0]);
		const secondFeed = assertDefined(MANY[1]);

		await page.getByRole("button", { name: `Open ${firstFeed.title}` }).click();

		expect(openReaderOverlay).toHaveBeenCalledTimes(1);
		const mobileCtx = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		expect(mobileCtx?.surface).toBe(ReadingSurface.OTHER);
		expect(mobileCtx?.currentIndex).toBe(0);
		expect(mobileCtx?.items).toHaveLength(MANY.length);
		expect(document.querySelector('[role="dialog"]')).toBeNull();

		vi.mocked(openReaderOverlay).mockReset();
		await page.viewport(1280, 800);
		await settle(400);

		await page
			.getByRole("button", { name: `Open ${secondFeed.title}` })
			.click();

		expect(openReaderOverlay).toHaveBeenCalledTimes(1);
		const desktopCtx = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		expect(desktopCtx?.surface).toBe(ReadingSurface.OTHER);
		expect(desktopCtx?.currentIndex).toBe(1);
		expect(desktopCtx?.items?.[1]?.url).toBe(secondFeed.normalizedUrl);
		expect(document.querySelector('[role="dialog"]')).toBeNull();
	});
});
