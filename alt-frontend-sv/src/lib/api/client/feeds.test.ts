import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ConnectFeedItem } from "#lib/connect/feeds.js";

const getUnreadFeedsMock = vi.fn();
const searchFeedsMock = vi.fn();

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
	getUnreadFeeds: (...args: unknown[]) => getUnreadFeedsMock(...args),
	listSubscriptions: vi.fn(),
	markAsRead: vi.fn(),
	searchFeeds: (...args: unknown[]) => searchFeedsMock(...args),
	setSubscriptionDailyCap: vi.fn(),
}));

import { getFeedsWithCursorClient, searchFeedsClient } from "./feeds";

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
});
