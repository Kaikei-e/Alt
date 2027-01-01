import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import {
	batchPrefetchImagesClient,
	getFeedContentOnTheFlyClient,
} from "#lib/api/client/index.js";
import { recordReadingEvents } from "#lib/connect/reading.js";
import {
	flushReadingEvents,
	ReadingSurface,
} from "#lib/reading/instrumentation.js";
import { type RenderFeed, toRenderFeed } from "#lib/schema/feed.js";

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
import "../../../../layout.css";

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
	const getPictures = vi.mocked(batchPrefetchImagesClient);
	type TextResponse = Awaited<ReturnType<typeof getFeedContentOnTheFlyClient>>;

	function makeFeed(
		slug: string,
		ogImageProxyUrl: string,
		title = "First Card",
	): RenderFeed {
		return {
			...toRenderFeed({
				id: slug,
				feedId: `row-${slug}`,
				title,
				description: "Shown without its text.",
				link: `https://example.com/${slug}`,
				published: "2026-04-01T12:00:00Z",
			}),
			ogImageProxyUrl,
		};
	}

	const body = (ogImageProxyUrl = ""): TextResponse => ({
		content: "<p>Body.</p>",
		article_id: "article-1",
		og_image_url: "",
		og_image_proxy_url: ogImageProxyUrl,
	});

	async function openPage(...feeds: RenderFeed[]) {
		const text = Promise.withResolvers<TextResponse>();
		getText.mockReturnValue(text.promise);
		await page.viewport(393, 851);
		await render(Page, {
			props: { data: { initialFeeds: feeds, nextCursor: null } },
		});
		await expect
			.element(page.getByRole("heading", { name: "First Card" }))
			.toBeVisible();
		return text;
	}

	const settle = () => new Promise((resolve) => setTimeout(resolve, 100));

	beforeEach(() => {
		getText.mockReset();
		getPictures.mockReset();
		getPictures.mockResolvedValue([]);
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

		text.resolve(body());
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

		text.resolve(body(TEXT_IMAGE));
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

		text.resolve(body(TEXT_IMAGE));

		await expect
			.element(page.getByTestId("thumbnail-image"))
			.toHaveAttribute("src", TEXT_IMAGE);
		expect(resolveOgImage).not.toHaveBeenCalled();
	});

	it("asks for a missing picture once the text turns out not to name one", async () => {
		resolveOgImage.mockResolvedValue({ status: "resolved", url: ROW_IMAGE });
		const text = await openPage(makeFeed("image-resolved", ""));

		text.resolve(body());

		await expect
			.element(page.getByTestId("thumbnail-image"))
			.toHaveAttribute("src", ROW_IMAGE);
		expect(resolveOgImage).toHaveBeenCalledExactlyOnceWith(
			"row-image-resolved",
			"https://example.com/image-resolved",
		);
	});

	it.each([
		{ slug: "known-from-row", rowImage: ROW_IMAGE, textImage: "" },
		{ slug: "known-from-text", rowImage: "", textImage: TEXT_IMAGE },
	])(
		"does not look up a picture that is $slug",
		async ({ slug, rowImage, textImage }) => {
			const text = await openPage(makeFeed(slug, rowImage));

			text.resolve(body(textImage));

			await expect
				.element(page.getByTestId("thumbnail-image"))
				.toHaveAttribute("src", rowImage || textImage);
			await settle();
			expect(getPictures).not.toHaveBeenCalled();
		},
	);

	it("looks up the picture by article when neither the row nor the text names one", async () => {
		const text = await openPage(makeFeed("unknown-image", ""));

		text.resolve(body());

		await expect.poll(() => getPictures.mock.calls).toEqual([[["article-1"]]]);
	});

	it("does not ask for its picture any more once it was swiped away", async () => {
		const text = await openPage(
			makeFeed("swiped-away", ""),
			makeFeed("after-swiped-away", ROW_IMAGE, "Second Card"),
		);
		await settle();

		await page.getByTestId("swipe-pass-button").click();
		await expect
			.element(page.getByRole("heading", { name: "Second Card" }))
			.toBeVisible();
		text.resolve(body());
		await settle();

		expect(resolveOgImage).not.toHaveBeenCalled();
		expect(getPictures).not.toHaveBeenCalled();
	});

	it("leaves its text alone on a wide screen until the deck is shown", async () => {
		getText.mockResolvedValue(body());
		await page.viewport(1280, 720);
		await render(Page, {
			props: {
				data: {
					initialFeeds: [makeFeed("wide-screen", ROW_IMAGE)],
					nextCursor: null,
				},
			},
		});
		await expect
			.element(page.getByText("Swipe works on a phone."))
			.toBeVisible();
		await settle();
		expect(getText).not.toHaveBeenCalled();

		await page.viewport(393, 851);

		await expect
			.poll(() => getText.mock.calls.map(([url]) => url))
			.toEqual(["https://example.com/wide-screen"]);
	});

	it("keeps the pile, the place in it and the undo when the phone is turned on its side and back", async () => {
		await openPage(
			makeFeed("turned-1", ROW_IMAGE),
			makeFeed("turned-2", ROW_IMAGE, "Second Card"),
			makeFeed("turned-3", ROW_IMAGE, "Third Card"),
		);
		await page.getByTestId("swipe-pass-button").click();
		const second = page.getByRole("heading", { name: "Second Card" });
		await expect.element(second).toBeVisible();

		await page.viewport(1180, 820);
		await settle();
		await expect.element(second).toBeVisible();
		await expect.element(page.getByTestId("dispatch-undo")).toBeEnabled();

		await page.viewport(393, 851);
		await settle();
		await expect.element(second).toBeVisible();
		await page.getByTestId("dispatch-undo").click();
		await expect
			.element(page.getByRole("heading", { name: "First Card" }))
			.toBeVisible();
	});
});

describe("Swipe opened on a wide screen", () => {
	it("keeps its words off the edge", async () => {
		await page.viewport(1280, 800);
		await render(Page, {
			props: { data: { initialFeeds: [], nextCursor: null } },
		});

		const heading = page.getByRole("heading", { level: 1 });
		await expect.element(heading).toBeVisible();
		expect(heading.element().getBoundingClientRect().x).toBeGreaterThanOrEqual(
			32,
		);
	});
});
