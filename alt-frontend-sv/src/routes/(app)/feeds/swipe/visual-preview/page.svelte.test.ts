import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { getFeedContentOnTheFlyClient } from "#lib/api/client/index.js";
import { recordReadingEvents } from "#lib/connect/reading.js";
import {
	flushReadingEvents,
	ReadingSurface,
} from "#lib/reading/instrumentation.js";
import type { RenderFeed } from "#lib/schema/feed.js";

const { loadProxyImageDefault, resolveOgImage } = vi.hoisted(() => ({
	loadProxyImageDefault: vi.fn(),
	resolveOgImage: vi.fn(),
}));

vi.mock("#lib/connect/reading.js", { spy: true });
vi.mock("#lib/utils/loadProxyImage.js", () => ({ loadProxyImageDefault }));
vi.mock("#lib/utils/ogImageResolver.js", () => ({
	ogImageResolver: () => ({ resolve: resolveOgImage }),
}));
vi.mock("#lib/api/client/index.js", async (importOriginal) => {
	const actual =
		await importOriginal<typeof import("#lib/api/client/index.js")>();
	return {
		...actual,
		batchPrefetchImagesClient: vi.fn().mockResolvedValue([]),
		getFeedContentOnTheFlyClient: vi
			.fn()
			.mockResolvedValue({ content: "", article_id: "" }),
		getFeedsWithCursorClient: vi
			.fn()
			.mockResolvedValue({ data: [], next_cursor: null }),
		getReadFeedsWithCursorClient: vi
			.fn()
			.mockResolvedValue({ data: [], next_cursor: null }),
		listSubscriptionsClient: vi.fn().mockResolvedValue([]),
		updateFeedReadStatusClient: vi.fn().mockResolvedValue(undefined),
	};
});

import Page from "./+page.svelte";

describe("Swipe visual preview page reading telemetry", () => {
	beforeEach(async () => {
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
	});

	it("enqueues one swipe surface_viewed event on mount", async () => {
		await page.viewport(393, 851);
		await render(Page, {
			props: {
				data: {
					initialFeeds: [],
					nextCursor: null,
				},
			},
		});

		expect(recordReadingEvents).not.toHaveBeenCalled();

		await flushReadingEvents();

		expect(recordReadingEvents).toHaveBeenCalledTimes(1);
		const events = vi.mocked(recordReadingEvents).mock.calls[0]?.[1] ?? [];
		expect(events).toHaveLength(1);
		expect(events[0]?.event).toMatchObject({
			case: "surfaceViewed",
			value: { surface: ReadingSurface.SWIPE },
		});
	});
});

describe("Swipe visual preview page first card", () => {
	const ROW_IMAGE = "/v1/images/proxy/testsig/cm93";
	const TEXT_IMAGE = "/v1/images/proxy/testsig/dGV4dA";
	const getText = vi.mocked(getFeedContentOnTheFlyClient);
	type TextResponse = Awaited<ReturnType<typeof getFeedContentOnTheFlyClient>>;

	function makeFeed(slug: string, ogImageProxyUrl: string): RenderFeed {
		const url = `https://example.com/${slug}`;
		return {
			id: slug,
			feedId: `row-${slug}`,
			title: "First Card",
			description: "Shown without its text.",
			link: url,
			normalizedUrl: url,
			published: "2026-04-01T12:00:00Z",
			created_at: "2026-04-01T12:00:00Z",
			publishedAtFormatted: "Apr 1, 2026",
			mergedTagsLabel: "",
			excerpt: "Shown without its text.",
			ogImageProxyUrl,
		};
	}

	async function openPage(feed: RenderFeed) {
		const text = Promise.withResolvers<TextResponse>();
		getText.mockReturnValue(text.promise);
		await page.viewport(393, 851);
		await render(Page, {
			props: { data: { initialFeeds: [feed], nextCursor: null } },
		});
		await expect
			.element(page.getByRole("heading", { name: "First Card" }))
			.toBeVisible();
		return text;
	}

	const settle = () => new Promise((resolve) => setTimeout(resolve, 100));

	beforeEach(() => {
		getText.mockReset();
		resolveOgImage.mockReset();
		resolveOgImage.mockResolvedValue({ status: "absent" });
		loadProxyImageDefault.mockReset();
		loadProxyImageDefault.mockResolvedValue({ status: "loaded" });
	});

	it("is shown while its text is still on the way, and asks for the text once", async () => {
		const text = await openPage(makeFeed("pending", ROW_IMAGE));

		expect(getText.mock.calls.map(([url]) => url)).toEqual([
			"https://example.com/pending",
		]);

		text.resolve({ content: "<p>Body.</p>", article_id: "article-1" });
		await settle();
		expect(getText).toHaveBeenCalledTimes(1);
	});

	it("stays as it is when its text fails", async () => {
		const warned = vi.spyOn(console, "warn").mockImplementation(() => {});
		const text = await openPage(makeFeed("failed", ROW_IMAGE));

		text.reject(new Error("publisher unreachable"));
		await settle();

		await expect
			.element(page.getByRole("heading", { name: "First Card" }))
			.toBeVisible();
		await expect
			.element(page.getByTestId("thumbnail-image"))
			.toHaveAttribute("src", ROW_IMAGE);
		expect(getText).toHaveBeenCalledTimes(1);
		warned.mockRestore();
	});

	it("keeps the picture it opened with when the text names another one", async () => {
		const text = await openPage(makeFeed("both-images", ROW_IMAGE));
		await expect
			.element(page.getByTestId("thumbnail-image"))
			.toHaveAttribute("src", ROW_IMAGE);

		text.resolve({
			content: "<p>Body.</p>",
			article_id: "article-1",
			og_image_proxy_url: TEXT_IMAGE,
		});
		await settle();

		expect(loadProxyImageDefault.mock.calls.map(([url]) => url)).toEqual([
			ROW_IMAGE,
		]);
		await expect
			.element(page.getByTestId("thumbnail-image"))
			.toHaveAttribute("src", ROW_IMAGE);
	});

	it("takes a missing picture from the text instead of asking for it separately", async () => {
		const text = await openPage(makeFeed("image-from-text", ""));
		await settle();
		expect(resolveOgImage).not.toHaveBeenCalled();

		text.resolve({
			content: "<p>Body.</p>",
			article_id: "article-1",
			og_image_proxy_url: TEXT_IMAGE,
		});

		await expect
			.element(page.getByTestId("thumbnail-image"))
			.toHaveAttribute("src", TEXT_IMAGE);
		expect(resolveOgImage).not.toHaveBeenCalled();
	});

	it("asks for a missing picture once the text turns out not to name one", async () => {
		resolveOgImage.mockResolvedValue({ status: "resolved", url: ROW_IMAGE });
		const text = await openPage(makeFeed("image-resolved", ""));

		text.resolve({ content: "<p>Body.</p>", article_id: "article-1" });

		await expect
			.element(page.getByTestId("thumbnail-image"))
			.toHaveAttribute("src", ROW_IMAGE);
		expect(resolveOgImage).toHaveBeenCalledExactlyOnceWith(
			"row-image-resolved",
		);
	});
});
