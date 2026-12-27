import { afterEach, describe, expect, it, vi } from "vitest";
import type { KnowledgeHomeItemData } from "#lib/connect/knowledge_home.js";
import { renderFeedFixture } from "../../../tests/fixtures/feeds";
import {
	knowledgeHomeItemToReaderItem,
	renderFeedToReaderItem,
	searchFeedItemToReaderItem,
} from "./mappers.js";

function makeHomeItem(
	overrides: Partial<KnowledgeHomeItemData> = {},
): KnowledgeHomeItemData {
	return {
		itemKey: "article:art-100",
		itemType: "article",
		articleId: "art-100",
		title: "Rust Async Patterns",
		url: "https://example.com/rust-async",
		publishedAt: "2026-11-28T01:00:00Z",
		summaryExcerpt: "Rust の非同期処理における構造化並行性の解説。",
		summaryState: "ready",
		tags: ["rust", "async"],
		why: [],
		score: 0.9,
		...overrides,
	};
}

describe("renderFeedToReaderItem", () => {
	afterEach(() => {
		vi.unstubAllEnvs();
	});

	it.each([
		{ zone: "Asia/Tokyo", shown: "Dec 26, 2026, 1:30 AM" },
		{ zone: "America/Los_Angeles", shown: "Dec 25, 2026, 8:30 AM" },
		{ zone: "UTC", shown: "Dec 25, 2026, 4:30 PM" },
	])("shows the arrival time of the reader in $zone", ({ zone, shown }) => {
		vi.stubEnv("TZ", zone);
		const feed = { ...renderFeedFixture, created_at: "2026-12-25T16:30:00Z" };

		expect(renderFeedToReaderItem(feed).publishedAt).toBe(shown);
	});
});

describe("searchFeedItemToReaderItem", () => {
	afterEach(() => {
		vi.unstubAllEnvs();
	});

	const hit = {
		title: "Hit",
		description: "Found",
		link: "https://example.com/hit",
		published: "2 days ago",
	};

	it("shows when the article arrived, not how long ago that was", () => {
		vi.stubEnv("TZ", "UTC");
		const item = searchFeedItemToReaderItem({
			...hit,
			created_at: "2026-12-25T16:30:00Z",
		});
		expect(item.publishedAt).toBe("Dec 25, 2026, 4:30 PM");
	});

	it("keeps the server's words when it sent no time", () => {
		expect(searchFeedItemToReaderItem(hit).publishedAt).toBe("2 days ago");
	});
});

describe("knowledgeHomeItemToReaderItem", () => {
	it("maps a ready Japanese summary to initialSummary and leaves excerpt/fallbackDescription null", () => {
		const readerItem = knowledgeHomeItemToReaderItem(makeHomeItem());

		expect(readerItem.articleId).toBe("art-100");
		expect(readerItem.url).toBe("https://example.com/rust-async");
		expect(readerItem.title).toBe("Rust Async Patterns");
		expect(readerItem.tagsLabel).toBe("rust · async");
		expect(readerItem.excerpt).toBeNull();
		expect(readerItem.fallbackDescription).toBeNull();
		expect(readerItem.initialSummary).toBe(
			"Rust の非同期処理における構造化並行性の解説。",
		);
	});

	it("omits initialSummary when summaryState is pending or missing", () => {
		const pending = knowledgeHomeItemToReaderItem(
			makeHomeItem({
				summaryState: "pending",
				summaryExcerpt: "stale text that must not render before ready",
			}),
		);
		const missing = knowledgeHomeItemToReaderItem(
			makeHomeItem({
				summaryState: "missing",
				summaryExcerpt: undefined,
			}),
		);

		expect(pending.initialSummary).toBeNull();
		expect(pending.excerpt).toBeNull();
		expect(pending.fallbackDescription).toBeNull();
		expect(missing.initialSummary).toBeNull();
		expect(missing.excerpt).toBeNull();
		expect(missing.fallbackDescription).toBeNull();
	});

	it("trims whitespace and treats blank summaryExcerpt as null", () => {
		const trimmed = knowledgeHomeItemToReaderItem(
			makeHomeItem({
				summaryState: "ready",
				summaryExcerpt: "  日本語要約テキスト  \n",
			}),
		);
		const blank = knowledgeHomeItemToReaderItem(
			makeHomeItem({
				summaryState: "ready",
				summaryExcerpt: "   \n\t  ",
			}),
		);

		expect(trimmed.initialSummary).toBe("日本語要約テキスト");
		expect(blank.initialSummary).toBeNull();
	});
});
