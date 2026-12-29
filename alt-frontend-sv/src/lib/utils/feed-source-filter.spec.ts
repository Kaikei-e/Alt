import { describe, expect, it } from "vitest";
import {
	collectFeedLinkIdsByDomain,
	extractDomain,
	filterSources,
	getEffectiveDomain,
	groupSourcesByDomain,
} from "./feed-source-filter";

interface MockFeedSource {
	id: string;
	url: string;
	title: string;
	isSubscribed: boolean;
	createdAt: string;
}

const mockSources: MockFeedSource[] = [
	{
		id: "uuid-1",
		url: "https://feeds.theguardian.com/theguardian/rss",
		title: "",
		isSubscribed: true,
		createdAt: "2025-01-01T00:00:00Z",
	},
	{
		id: "uuid-2",
		url: "https://news.ycombinator.com/rss",
		title: "",
		isSubscribed: true,
		createdAt: "2025-01-02T00:00:00Z",
	},
	{
		id: "uuid-3",
		url: "https://rss.nytimes.com/services/xml/rss/nyt/World.xml",
		title: "",
		isSubscribed: true,
		createdAt: "2025-01-03T00:00:00Z",
	},
	{
		id: "uuid-4",
		url: "https://www.theguardian.com/world/rss",
		title: "",
		isSubscribed: true,
		createdAt: "2025-01-04T00:00:00Z",
	},
];

describe("feed-source-filter", () => {
	describe("filterSources", () => {
		it("returns empty array for empty query", () => {
			expect(filterSources(mockSources, "")).toEqual([]);
			expect(filterSources(mockSources, "  ")).toEqual([]);
		});

		it("filters by URL substring case-insensitively", () => {
			const result = filterSources(mockSources, "guardian");
			expect(result).toHaveLength(2);
			const [first, second] = result;
			if (!first || !second) throw new Error("expected 2 results");
			expect(first.id).toBe("uuid-1");
			expect(second.id).toBe("uuid-4");
		});

		it("matches partial URL", () => {
			const result = filterSources(mockSources, "ycombinator");
			expect(result).toHaveLength(1);
			const [first] = result;
			if (!first) throw new Error("expected 1 result");
			expect(first.id).toBe("uuid-2");
		});

		it("returns no results for non-matching query", () => {
			const result = filterSources(mockSources, "nonexistent");
			expect(result).toHaveLength(0);
		});

		it("limits results to 10", () => {
			const manySources = Array.from({ length: 20 }, (_, i) => ({
				id: `uuid-${i}`,
				url: `https://example${i}.com/rss`,
				title: "",
				isSubscribed: true,
				createdAt: "2025-01-01T00:00:00Z",
			}));
			const result = filterSources(manySources, "example");
			expect(result).toHaveLength(10);
		});

		it("is case-insensitive", () => {
			const result = filterSources(mockSources, "GUARDIAN");
			expect(result).toHaveLength(2);
		});
	});

	describe("getEffectiveDomain", () => {
		it("returns hostname for 2-part domains", () => {
			expect(getEffectiveDomain("https://dev.to/feed/tag/go")).toBe("dev.to");
		});

		it("strips subdomains for 3+ part domains", () => {
			expect(
				getEffectiveDomain("https://feeds.theguardian.com/theguardian/rss"),
			).toBe("theguardian.com");
			expect(
				getEffectiveDomain(
					"https://rss.nytimes.com/services/xml/rss/nyt/World.xml",
				),
			).toBe("nytimes.com");
			expect(getEffectiveDomain("https://www.theguardian.com/world/rss")).toBe(
				"theguardian.com",
			);
		});

		it.each([
			["https://feeds.example.co.uk/rss.xml", "example.co.uk"],
			["https://example.co.jp/feed", "example.co.jp"],
			["https://www3.example.or.jp/rss/news.xml", "example.or.jp"],
			["https://news.example.com.au/rss", "example.com.au"],
			["https://blog.example.jp/feed", "example.jp"],
			["https://co.jp/feed", "co.jp"],
		])("keeps the name of the publisher under a country: %s", (url, domain) => {
			expect(getEffectiveDomain(url)).toBe(domain);
		});

		it("returns input for invalid URLs", () => {
			expect(getEffectiveDomain("not-a-url")).toBe("not-a-url");
		});
	});

	describe("groupSourcesByDomain", () => {
		it("groups multiple URLs from the same domain", () => {
			const devToSources = [
				{ ...mockSources[0], url: "https://dev.to/feed/tag/go", id: "a" },
				{
					...mockSources[0],
					url: "https://dev.to/feed/tag/rust",
					id: "b",
				},
				{
					...mockSources[0],
					url: "https://dev.to/feed/tag/typescript",
					id: "c",
				},
			];
			const grouped = groupSourcesByDomain(devToSources);
			expect(grouped.size).toBe(1);
			expect(grouped.get("dev.to")).toHaveLength(3);
		});

		it("groups by effective domain (strips subdomains)", () => {
			const grouped = groupSourcesByDomain(mockSources);
			// theguardian.com should be grouped (feeds. and www.)
			const guardian = grouped.get("theguardian.com");
			expect(guardian).toHaveLength(2);
		});
	});

	describe("collectFeedLinkIdsByDomain", () => {
		it("collects all IDs for a matching domain", () => {
			const sources = [
				{
					id: "a",
					url: "https://dev.to/feed/tag/go",
					title: "",
					isSubscribed: true,
					createdAt: "",
				},
				{
					id: "b",
					url: "https://dev.to/feed/tag/rust",
					title: "",
					isSubscribed: true,
					createdAt: "",
				},
				{
					id: "c",
					url: "https://example.com/rss",
					title: "",
					isSubscribed: true,
					createdAt: "",
				},
			];
			const ids = collectFeedLinkIdsByDomain(sources, "dev.to");
			expect(ids).toEqual(["a", "b"]);
		});

		it("returns empty for non-matching domain", () => {
			const ids = collectFeedLinkIdsByDomain(mockSources, "nonexistent.com");
			expect(ids).toEqual([]);
		});
	});

	describe("extractDomain", () => {
		it("extracts hostname from URL", () => {
			expect(
				extractDomain("https://feeds.theguardian.com/theguardian/rss"),
			).toBe("feeds.theguardian.com");
		});

		it("returns the input for invalid URLs", () => {
			expect(extractDomain("not-a-url")).toBe("not-a-url");
		});

		it("extracts hostname from URL with path", () => {
			expect(
				extractDomain("https://rss.nytimes.com/services/xml/rss/nyt/World.xml"),
			).toBe("rss.nytimes.com");
		});
	});
});
