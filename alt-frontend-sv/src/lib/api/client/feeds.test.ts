import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ConnectFeedItem } from "#lib/connect/feeds.js";

const getUnreadFeedsMock = vi.fn();
const searchFeedsMock = vi.fn();
const getUnreadCountMock = vi.fn();

vi.mock("#lib/connect/transport-client.js", () => ({
	createClientTransport: () => ({}),
}));

vi.mock("#lib/connect/reading-transport.js", () => ({
	createKeepaliveTransport: () => ({}),
}));

vi.mock("#lib/connect/feeds.js", () => ({
	getAllFeeds: vi.fn(),
	getFavoriteFeeds: vi.fn(),
	getFeedInflowStats: vi.fn(),
	getReadFeeds: vi.fn(),
	getUnreadCount: (...args: unknown[]) => getUnreadCountMock(...args),
	getUnreadFeeds: (...args: unknown[]) => getUnreadFeedsMock(...args),
	listSubscriptions: vi.fn(),
	markAsRead: vi.fn(),
	searchFeeds: (...args: unknown[]) => searchFeedsMock(...args),
	setSubscriptionDailyCap: vi.fn(),
}));

import {
	getFeedsWithCursorClient,
	getUnreadCountClient,
	searchFeedsClient,
} from "./feeds";

function makeFeedItem(link: string): ConnectFeedItem {
	return {
		id: "item-1",
		title: "Test Feed",
		description: "Description",
		link,
		published: "2026-12-19T00:00:00Z",
		createdAt: "2026-12-19T00:00:00Z",
		author: "Author",
		isRead: false,
	};
}

describe("client feed URL sanitization", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it("strips non-http(s) schemes from feed links in getFeedsWithCursorClient", async () => {
		getUnreadFeedsMock.mockResolvedValue({
			data: [
				makeFeedItem("javascript:alert(1)"),
				makeFeedItem("data:text/html,<script>alert(1)</script>"),
				makeFeedItem("https://example.com/safe-post"),
			],
			nextCursor: null,
			hasMore: false,
		});

		const result = await getFeedsWithCursorClient();

		expect(result.data[0]?.link).toBe("");
		expect(result.data[0]?.normalizedUrl).toBe("");
		expect(result.data[1]?.link).toBe("");
		expect(result.data[1]?.normalizedUrl).toBe("");
		expect(result.data[2]?.link).toBe("https://example.com/safe-post");
	});

	it("strips non-http(s) schemes from feed links in searchFeedsClient", async () => {
		searchFeedsMock.mockResolvedValue({
			data: [
				makeFeedItem("javascript:alert(1)"),
				makeFeedItem("https://example.com/search-hit"),
			],
			nextCursor: null,
			hasMore: false,
		});

		const result = await searchFeedsClient("security");

		expect(result.results[0]?.link).toBe("");
		expect(result.results[1]?.link).toBe("https://example.com/search-hit");
	});

	it("carries the tags of a search hit", async () => {
		searchFeedsMock.mockResolvedValue({
			data: [
				{
					...makeFeedItem("https://example.com/tagged"),
					tags: ["go", "search"],
				},
			],
			nextCursor: null,
			hasMore: false,
		});

		const [hit] = (await searchFeedsClient("tagged")).results;

		expect(hit?.tags).toEqual(["go", "search"]);
	});
});

describe("a search that fails", () => {
	it("passes on the server's sentence without the code in front", async () => {
		searchFeedsMock.mockRejectedValue(
			new ConnectError(
				"Please try again. (Error ID: abc123)",
				Code.Unavailable,
			),
		);

		const result = await searchFeedsClient("security");

		expect(result.error).toBe("Please try again. (Error ID: abc123)");
	});
});

describe("feed list text", () => {
	it("shows the title and the summary as the article wrote them", async () => {
		getUnreadFeedsMock.mockResolvedValue({
			data: [
				{
					...makeFeedItem("https://example.com/post"),
					title: "Vec<T> &amp; friends: it&#8217;s fine",
					description: "Unstyled <img> tags &#8230; and Arc<Mutex<State>>",
				},
			],
			nextCursor: null,
			hasMore: false,
		});

		const [feed] = (await getFeedsWithCursorClient()).data;

		expect(feed?.title).toBe("Vec<T> & friends: it\u2019s fine");
		expect(feed?.description).toBe(
			"Unstyled <img> tags \u2026 and Arc<Mutex<State>>",
		);
		expect(feed?.excerpt).toBe(feed?.description);
	});
});

describe("today's unread count", () => {
	beforeEach(() => {
		vi.useFakeTimers({ toFake: ["Date"] });
		getUnreadCountMock.mockResolvedValue({ count: 5 });
	});

	afterEach(() => {
		vi.useRealTimers();
		vi.unstubAllEnvs();
	});

	it.each([
		{ zone: "Asia/Tokyo", now: "2026-12-25T15:30:00Z", since: "2026-12-25T15" },
		{ zone: "Asia/Tokyo", now: "2026-12-26T00:30:00Z", since: "2026-12-25T15" },
		{
			zone: "America/Los_Angeles",
			now: "2026-12-26T00:30:00Z",
			since: "2026-12-25T08",
		},
		{ zone: "UTC", now: "2026-12-26T00:30:00Z", since: "2026-12-26T00" },
	])("starts at the reader's midnight in $zone at $now", async (reader) => {
		vi.stubEnv("TZ", reader.zone);
		vi.setSystemTime(new Date(reader.now));

		await expect(getUnreadCountClient()).resolves.toEqual({ count: 5 });

		expect(getUnreadCountMock).toHaveBeenLastCalledWith(
			expect.anything(),
			new Date(`${reader.since}:00:00Z`),
		);
	});

	it("carries the publication date of a search hit", async () => {
		searchFeedsMock.mockResolvedValue({
			data: [
				{
					...makeFeedItem("https://example.com/dated"),
					published: "8 days ago",
					createdAt: "2026-12-19T00:00:00Z",
				},
			],
			nextCursor: null,
			hasMore: false,
		});

		const [hit] = (await searchFeedsClient("dated")).results;

		expect(hit?.created_at).toBe("2026-12-19T00:00:00Z");
	});
});
