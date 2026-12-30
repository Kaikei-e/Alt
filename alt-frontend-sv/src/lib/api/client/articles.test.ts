import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("$app/paths", () => ({
	resolve: (path: string) => `/sv/${path.replace(/^\//, "")}`,
}));
vi.mock("@connectrpc/connect-web", () => ({
	createConnectTransport: vi.fn(() => ({ __transport: true })),
}));

const fetchArticleContent = vi.fn();
const batchPrefetchArticleContent = vi.fn();
vi.mock("#lib/connect/articles.js", () => ({
	fetchArticleContent: (...args: unknown[]) => fetchArticleContent(...args),
	batchPrefetchArticleContent: (...args: unknown[]) =>
		batchPrefetchArticleContent(...args),
}));

import { FETCH_PRIORITY_HEADER } from "#lib/connect/transport-client.js";
import {
	adoptFeedContent,
	batchPrefetchArticleContentClient,
	getFeedContentOnTheFlyClient,
} from "./articles";

describe("getFeedContentOnTheFlyClient", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		fetchArticleContent.mockResolvedValue({
			url: "https://a.example/1",
			content: "<p>body</p>",
			articleId: "art-1",
			ogImageUrl: "",
			ogImageProxyUrl: "",
		});
	});

	it("passes the caller's priority down as the transport sentinel", async () => {
		await getFeedContentOnTheFlyClient("https://a.example/1", {
			priority: "high",
		});

		const headers = fetchArticleContent.mock.calls[0]?.[4] as Record<
			string,
			string
		>;
		expect(headers[FETCH_PRIORITY_HEADER]).toBe("high");
	});

	it("defaults to no priority hint when the caller does not ask", async () => {
		await getFeedContentOnTheFlyClient("https://a.example/1");

		expect(fetchArticleContent.mock.calls[0]?.[4]).toBeUndefined();
	});

	it("maps summaryUnavailable to summary_unavailable", async () => {
		fetchArticleContent.mockResolvedValueOnce({
			url: "https://a.example/1",
			content: "<p>body</p>",
			articleId: "art-1",
			ogImageUrl: "",
			ogImageProxyUrl: "",
			summaryUnavailable: true,
		});

		const res = await getFeedContentOnTheFlyClient("https://a.example/1");
		expect(res.summary_unavailable).toBe(true);
	});

	describe("while a request for the same URL is in flight", () => {
		const body = (content: string) => ({
			url: "https://a.example/1",
			content,
			articleId: "art-1",
			ogImageUrl: "",
			ogImageProxyUrl: "",
		});

		it("joins it instead of sending a second one", async () => {
			const first = Promise.withResolvers<ReturnType<typeof body>>();
			fetchArticleContent.mockReturnValueOnce(first.promise);

			const both = [
				getFeedContentOnTheFlyClient("https://a.example/1", {
					priority: "high",
				}),
				getFeedContentOnTheFlyClient("https://a.example/1"),
			];
			first.resolve(body("<p>shared</p>"));
			const [a, b] = await Promise.all(both);

			expect(fetchArticleContent).toHaveBeenCalledTimes(1);
			expect(a?.content).toBe("<p>shared</p>");
			expect(b?.content).toBe("<p>shared</p>");
		});

		it("shares its failure, and lets the next call try again", async () => {
			const first = Promise.withResolvers<ReturnType<typeof body>>();
			fetchArticleContent.mockReturnValueOnce(first.promise);

			const both = [
				getFeedContentOnTheFlyClient("https://a.example/1"),
				getFeedContentOnTheFlyClient("https://a.example/1"),
			];
			first.reject(new Error("publisher unreachable"));
			const settled = await Promise.allSettled(both);
			const retried = await getFeedContentOnTheFlyClient("https://a.example/1");

			expect(settled.map((result) => result.status)).toEqual([
				"rejected",
				"rejected",
			]);
			expect(retried.content).toBe("<p>body</p>");
			expect(fetchArticleContent).toHaveBeenCalledTimes(2);
		});

		it("still sends a forced refresh and other URLs", async () => {
			const first = Promise.withResolvers<ReturnType<typeof body>>();
			fetchArticleContent.mockReturnValueOnce(first.promise);

			const pending = getFeedContentOnTheFlyClient("https://a.example/1");
			await getFeedContentOnTheFlyClient("https://a.example/1", {
				forceRefresh: true,
			});
			await getFeedContentOnTheFlyClient("https://a.example/2");
			first.resolve(body("<p>slow</p>"));
			await pending;

			expect(fetchArticleContent).toHaveBeenCalledTimes(3);
		});
	});
});

describe("adoptFeedContent", () => {
	const url = "https://a.example/on-its-way";
	const own = {
		content: "<p>own</p>",
		article_id: "art-own",
		og_image_url: "",
		og_image_proxy_url: "",
		summary_unavailable: false,
	};

	beforeEach(() => {
		vi.clearAllMocks();
		fetchArticleContent.mockResolvedValue({
			url,
			content: own.content,
			articleId: own.article_id,
			ogImageUrl: "",
			ogImageProxyUrl: "",
		});
	});

	it("gives callers the text that is already on its way", async () => {
		const streamed = { ...own, content: "<p>streamed</p>" };
		adoptFeedContent(url, Promise.resolve(streamed));

		expect(await getFeedContentOnTheFlyClient(url)).toEqual(streamed);
		expect(fetchArticleContent).not.toHaveBeenCalled();

		expect(await getFeedContentOnTheFlyClient(url)).toEqual(own);
	});

	it("asks for the text itself when none came", async () => {
		adoptFeedContent(url, Promise.resolve(null));

		expect(await getFeedContentOnTheFlyClient(url)).toEqual(own);
		expect(fetchArticleContent).toHaveBeenCalledOnce();
	});

	it("asks for the text itself when the connection was cut before it came", async () => {
		vi.useFakeTimers();
		try {
			adoptFeedContent(url, new Promise(() => {}));
			const text = getFeedContentOnTheFlyClient(url);

			await vi.advanceTimersByTimeAsync(10_000);

			expect(await text).toEqual(own);
		} finally {
			vi.useRealTimers();
		}
	});
});

describe("batchPrefetchArticleContentClient", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		batchPrefetchArticleContent.mockResolvedValue({
			acceptedCount: 1,
			shedCount: 0,
			rejectedCount: 0,
			skippedSameHostCount: 0,
		});
	});

	// A warm is never on a path anybody waits on, so it takes the low lane.
	it("warms at low fetch priority", async () => {
		await batchPrefetchArticleContentClient(["https://a.example/1"]);

		expect(batchPrefetchArticleContent).toHaveBeenCalledWith(
			expect.anything(),
			["https://a.example/1"],
			expect.objectContaining({ [FETCH_PRIORITY_HEADER]: "low" }),
		);
	});
});
