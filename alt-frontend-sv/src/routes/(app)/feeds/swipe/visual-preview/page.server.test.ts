import { beforeEach, describe, expect, it, vi } from "vitest";

const { getFeedsWithCursor, fetchArticleContent, batchPrefetchImages } =
	vi.hoisted(() => ({
		getFeedsWithCursor: vi.fn(),
		fetchArticleContent: vi.fn(),
		batchPrefetchImages: vi.fn(),
	}));

vi.mock("#lib/server/feed-api.js", () => ({ getFeedsWithCursor }));
vi.mock("#lib/connect/articles.js", () => ({
	fetchArticleContent,
	batchPrefetchImages,
}));
vi.mock("#lib/connect/transport-server.js", () => ({
	createServerTransport: vi.fn(async () => ({})),
	createServerTransportWithToken: vi.fn(() => ({})),
}));

import { load } from "./+page.server";

const RAW_OG_IMAGE = "https://cdn.example.com/hero.jpg";
const FEED_PROXY_URL = "/v1/images/proxy/testsig/ZmVlZC1sZXZlbA";

function feedRow(overrides: Record<string, unknown> = {}) {
	return {
		title: "AI Trends",
		description: "Deep dive into the ecosystem.",
		link: "https://example.com/ai-trends",
		published: "2025-01-15T10:00:00Z",
		created_at: "2025-01-15T09:00:00Z",
		article_id: "article-1",
		feed_id: "feeds-row-uuid-1",
		og_image_proxy_url: "",
		...overrides,
	};
}

const loadEvent = ({ isDataRequest = false, headers = {} } = {}) =>
	({
		request: new Request("http://localhost/feeds/swipe/visual-preview", {
			headers,
		}),
		locals: { backendToken: "token" },
		fetch: globalThis.fetch,
		isDataRequest,
	}) as unknown as Parameters<typeof load>[0];

type Loaded = { initialFeeds: unknown[]; firstText?: Promise<unknown> };

describe("swipe page server load", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		getFeedsWithCursor.mockResolvedValue({
			data: [feedRow()],
			next_cursor: "cursor-2",
		});
		batchPrefetchImages.mockResolvedValue([]);
		fetchArticleContent.mockResolvedValue({
			url: "https://example.com/ai-trends",
			content: "<p>Body.</p>",
			articleId: "article-1",
			ogImageUrl: RAW_OG_IMAGE,
			ogImageProxyUrl: "",
		});
	});

	it("answers with the feed list alone, without asking for the article text", async () => {
		const result = await load(loadEvent());

		expect(fetchArticleContent).not.toHaveBeenCalled();
		expect(batchPrefetchImages).not.toHaveBeenCalled();
		expect(result).toEqual({
			initialFeeds: [
				expect.objectContaining({
					title: "AI Trends",
					normalizedUrl: "https://example.com/ai-trends",
				}),
			],
			nextCursor: "cursor-2",
		});
	});

	it("hands over the row's signed image path and never the publisher's URL", async () => {
		getFeedsWithCursor.mockResolvedValue({
			data: [
				feedRow({
					og_image_proxy_url: FEED_PROXY_URL,
					og_image_url: RAW_OG_IMAGE,
				}),
			],
			next_cursor: null,
		});

		const result = await load(loadEvent());

		expect(result).toMatchObject({
			initialFeeds: [{ ogImageProxyUrl: FEED_PROXY_URL }],
		});
		expect(JSON.stringify(result)).not.toContain(RAW_OG_IMAGE);
	});

	it("returns an empty deck when the feed list cannot be loaded", async () => {
		const logged = vi.spyOn(console, "error").mockImplementation(() => {});
		getFeedsWithCursor.mockRejectedValue(new Error("upstream unavailable"));

		expect(await load(loadEvent())).toEqual({
			initialFeeds: [],
			nextCursor: null,
		});
		logged.mockRestore();
	});

	describe("when the reader comes from another screen", () => {
		const open = async (headers = {}) =>
			(await load(loadEvent({ isDataRequest: true, headers }))) as Loaded;

		it("answers with the list at once and lets the text of a card without a picture follow", async () => {
			const text =
				Promise.withResolvers<
					Awaited<ReturnType<typeof fetchArticleContent>>
				>();
			fetchArticleContent.mockReturnValue(text.promise);

			const { initialFeeds, firstText } = await open();
			expect(initialFeeds).toHaveLength(1);

			text.resolve({
				url: "https://example.com/ai-trends",
				content: "<p>Body.</p>",
				articleId: "article-1",
				ogImageUrl: RAW_OG_IMAGE,
				ogImageProxyUrl: FEED_PROXY_URL,
				summaryUnavailable: true,
			});
			expect(await firstText).toEqual({
				content: "<p>Body.</p>",
				article_id: "article-1",
				og_image_url: "",
				og_image_proxy_url: FEED_PROXY_URL,
				summary_unavailable: true,
			});
		});

		it("lets nothing follow when the text cannot be fetched", async () => {
			fetchArticleContent.mockRejectedValue(new Error("upstream unavailable"));

			expect(await (await open()).firstText).toBeNull();
		});

		it("leaves the text to the browser when the row has a picture", async () => {
			getFeedsWithCursor.mockResolvedValue({
				data: [feedRow({ og_image_proxy_url: FEED_PROXY_URL })],
				next_cursor: null,
			});

			expect((await open()).firstText).toBeUndefined();
			expect(fetchArticleContent).not.toHaveBeenCalled();
		});

		it("leaves the text alone for a desktop browser, which is shown no card", async () => {
			expect(
				(await open({ "sec-ch-ua-mobile": "?0" })).firstText,
			).toBeUndefined();
			expect(fetchArticleContent).not.toHaveBeenCalled();
		});
	});
});
