/**
 * `/feeds/viewed` (The Morgue Desk) across a rotation.
 *
 * The two viewports used to be two entirely separate readers of the same
 * endpoint: a `<FeedGrid>` in the desktop arm and a 356-line `ViewedFeedsClient`
 * in the phone arm, each with its own `feeds` / `cursor` / `hasMore`. Flipping
 * the `{#if}` destroyed one and mounted the other, so a rotation re-fetched the
 * first page from scratch and threw away every page infinite scroll had added.
 *
 * These follow the live nodes rather than the markup: both arms render "a list
 * of filed clippings", so only node identity can tell a preserved list from a
 * rebuilt one.
 */
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { getReadFeedsWithCursorClient } from "#lib/api/client/feeds.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import { assertDefined } from "#lib/test-utils/assert.js";
import { formatDate } from "#lib/ui/format.js";
import { createRenderFeed } from "../../../../../tests/fixtures/feeds";

vi.mock("#lib/api/client/feeds.js", { spy: true });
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

const FILED: RenderFeed[] = Array.from({ length: 4 }, (_, i) =>
	createRenderFeed(`filed-${i + 1}`, `https://example.com/filed-${i + 1}`),
);

async function settle(ms = 250) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

function gridRoot(): HTMLElement | null {
	return document.querySelector<HTMLElement>(".wire-container");
}

function cardCount(): number {
	return (
		gridRoot()?.querySelector('[data-testid="viewed-list"]')?.children.length ??
		0
	);
}

function fetches(): number {
	return vi.mocked(getReadFeedsWithCursorClient).mock.calls.length;
}

describe("Morgue Desk page continuity across a rotation", () => {
	beforeEach(() => {
		vi.mocked(openReaderOverlay).mockReset();
		vi.mocked(getReadFeedsWithCursorClient).mockReset();
		vi.mocked(getReadFeedsWithCursorClient).mockResolvedValue({
			data: FILED,
			next_cursor: undefined,
			has_more: false,
		} as unknown as Awaited<ReturnType<typeof getReadFeedsWithCursorClient>>);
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

	it("does not re-fetch the filings, or lose clippings, when the tablet is rotated", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		const fetchesBefore = fetches();
		expect(cardCount()).toBe(FILED.length);

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(400);
		expect(cardCount()).toBe(FILED.length);
		expect(fetches()).toBe(fetchesBefore);

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle(400);
		expect(cardCount()).toBe(FILED.length);
		expect(fetches()).toBe(fetchesBefore);
	});

	it("keeps the labelled empty region at both widths", async () => {
		vi.mocked(getReadFeedsWithCursorClient).mockResolvedValue({
			data: [],
			next_cursor: undefined,
			has_more: false,
		} as unknown as Awaited<ReturnType<typeof getReadFeedsWithCursorClient>>);

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		// The phone list shipped a labelled region with a heading and a sentence
		// saying what will appear here; the desktop grid had a bare line of text.
		// Folding the two lists together must keep the better of the two, not
		// whichever one the desktop happened to have.
		await expect
			.element(page.getByRole("region", { name: /empty viewed state/i }))
			.toBeInTheDocument();

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(400);

		await expect
			.element(page.getByRole("region", { name: /empty viewed state/i }))
			.toBeInTheDocument();
	});

	it("is called Viewed and dates each row", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		await expect
			.element(page.getByRole("heading", { level: 1, name: "Viewed" }))
			.toBeInTheDocument();
		expect(document.title).toBe("Viewed - Alt");
		const filed = assertDefined(FILED[0]);
		expect(
			page.getByRole("button", { name: `Open ${filed.title}` }).element()
				.textContent,
		).toContain(formatDate(filed.created_at || filed.published));
	});

	it("rules one row off from the next", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		const [first] = [...document.querySelectorAll(".a-row")];
		expect(
			Number.parseFloat(
				getComputedStyle(assertDefined(first)).borderBottomWidth,
			),
		).toBeGreaterThan(0);
	});

	it("opens the unified reader overlay on mobile Details and desktop card click", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(400);

		const firstFiled = assertDefined(FILED[0]);
		const secondFiled = assertDefined(FILED[1]);

		await page
			.getByRole("button", { name: `Open ${firstFiled.title}` })
			.click();

		expect(openReaderOverlay).toHaveBeenCalledTimes(1);
		const mobileCtx = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		expect(mobileCtx?.surface).toBe(ReadingSurface.OTHER);
		expect(mobileCtx?.currentIndex).toBe(0);
		expect(mobileCtx?.items).toHaveLength(FILED.length);
		expect(document.querySelector('[role="dialog"]')).toBeNull();

		vi.mocked(openReaderOverlay).mockReset();
		await page.viewport(1280, 800);
		await settle(400);

		await page
			.getByRole("button", { name: `Open ${secondFiled.title}` })
			.click();

		expect(openReaderOverlay).toHaveBeenCalledTimes(1);
		const desktopCtx = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		expect(desktopCtx?.surface).toBe(ReadingSurface.OTHER);
		expect(desktopCtx?.currentIndex).toBe(1);
		expect(desktopCtx?.items?.[1]?.url).toBe(secondFiled.normalizedUrl);
		expect(document.querySelector('[role="dialog"]')).toBeNull();
	});
});
