import { afterEach, describe, expect, it, vi } from "vitest";
import * as morningLetterDoc from "./morning-letter-document";
import {
	civilDate,
	deriveWithinHours,
	getSectionDisplayTitle,
	linkMarkers,
	orderSections,
	stripMarkers,
} from "./morning-letter-document";

describe("orderSections", () => {
	it("orders top3 first, then what_changed, then by_genre", () => {
		const sections = [
			{ key: "by_genre:tech", title: "Tech", bullets: [] },
			{ key: "what_changed", title: "What Changed", bullets: [] },
			{ key: "top3", title: "Top Stories", bullets: [] },
			{ key: "by_genre:finance", title: "Finance", bullets: [] },
		];

		const ordered = orderSections(sections);

		expect(ordered.map((s) => s.key)).toEqual([
			"top3",
			"what_changed",
			"by_genre:tech",
			"by_genre:finance",
		]);
	});

	it("handles missing sections gracefully", () => {
		const sections = [{ key: "by_genre:ai", title: "AI", bullets: [] }];

		const ordered = orderSections(sections);

		expect(ordered).toHaveLength(1);
		const firstOrdered = ordered[0];
		if (!firstOrdered) throw new Error("expected ordered section");
		expect(firstOrdered.key).toBe("by_genre:ai");
	});

	it("returns empty array for empty input", () => {
		expect(orderSections([])).toEqual([]);
	});
});

describe("civilDate", () => {
	it("is that calendar day wherever the reader is", () => {
		const day = civilDate("2026-04-07");

		expect([day?.getFullYear(), day?.getMonth(), day?.getDate()]).toEqual([
			2026, 3, 7,
		]);
	});

	it("is nothing for a date that is not one", () => {
		expect(civilDate("soon")).toBeUndefined();
		expect(civilDate(undefined)).toBeUndefined();
	});
});

describe("getSectionDisplayTitle", () => {
	it("prefers section.title over key mapping", () => {
		const section = { key: "top3", title: "Breaking News", bullets: [] };

		expect(getSectionDisplayTitle(section)).toBe("Breaking News");
	});

	it("falls back to key mapping when title is empty", () => {
		const section = { key: "top3", title: "", bullets: [] };

		expect(getSectionDisplayTitle(section)).toBe("Top Stories");
	});

	it("maps what_changed key", () => {
		const section = { key: "what_changed", title: "", bullets: [] };

		expect(getSectionDisplayTitle(section)).toBe("What Changed");
	});

	it("extracts and capitalizes genre from by_genre key", () => {
		const section = { key: "by_genre:technology", title: "", bullets: [] };

		expect(getSectionDisplayTitle(section)).toBe("Technology");
	});

	it("uses key as-is for unknown keys", () => {
		const section = { key: "unknown_key", title: "", bullets: [] };

		expect(getSectionDisplayTitle(section)).toBe("unknown_key");
	});

	it("shadows generic LLM titles (Need to Know) with mapped title", () => {
		const section = { key: "top3", title: "Need to Know", bullets: [] };

		expect(getSectionDisplayTitle(section)).toBe("Top Stories");
	});

	it("shadows 'Today's Headlines' with genre-derived title", () => {
		const section = {
			key: "by_genre:ai",
			title: "Today's Headlines",
			bullets: [],
		};

		expect(getSectionDisplayTitle(section)).toBe("AI");
	});

	it("derives title from by_theme:slug keys with hyphen/underscore splitting", () => {
		const section = {
			key: "by_theme:data-pipelines-etl",
			title: "",
			bullets: [],
		};

		expect(getSectionDisplayTitle(section)).toBe("Data Pipelines Etl");
	});

	it("keeps a non-generic LLM title when no mapping exists", () => {
		const section = {
			key: "by_theme:ai_regulation",
			title: "AI regulation debate heats up",
			bullets: [],
		};

		expect(getSectionDisplayTitle(section)).toBe(
			"AI regulation debate heats up",
		);
	});
});

describe("isLetterStale removal", () => {
	it("does not export local isLetterStale helper", () => {
		expect("isLetterStale" in morningLetterDoc).toBe(false);
	});
});

describe("deriveWithinHours", () => {
	afterEach(() => {
		vi.useRealTimers();
		vi.unstubAllEnvs();
	});

	it("counts from the reader's day, not from the UTC day", () => {
		vi.stubEnv("TZ", "Asia/Tokyo");
		vi.useFakeTimers({ now: new Date("2026-12-26T08:00:00+09:00") });

		expect(deriveWithinHours("2026-12-26")).toBe(24);
		expect(deriveWithinHours("2026-12-25")).toBe(26);
	});

	it("returns 24 for undefined", () => {
		expect(deriveWithinHours(undefined)).toBe(24);
	});

	it("returns hours since the target date morning for past dates", () => {
		// A date from 2 days ago
		const twoDaysAgo = new Date(Date.now() - 2 * 24 * 60 * 60 * 1000)
			.toISOString()
			.split("T")[0];

		const hours = deriveWithinHours(twoDaysAgo);

		// Should be roughly 48 + some hours, capped at 168 (7 days max)
		expect(hours).toBeGreaterThanOrEqual(24);
		expect(hours).toBeLessThanOrEqual(168);
	});

	it("caps at 168 hours (7 days)", () => {
		expect(deriveWithinHours("2020-01-01")).toBe(168);
	});
});

describe("getSectionDisplayTitle and identifiers", () => {
	it("reads a genre identifier as words", () => {
		expect(
			getSectionDisplayTitle({ key: "by_genre:software_dev", title: "" }),
		).toBe("Software dev");
	});
});

describe("stripMarkers", () => {
	it.each([
		"配列 [1, 2, 3] を返す関数",
		"tensor[0] を返す",
		"int[10] の長さ",
		"[2026] 年度版を公開",
		"ISO [9001] を取得",
	])("leaves %s as it is", (text) => {
		expect(stripMarkers(text)).toBe(text);
	});

	it("takes the markers out and nothing else", () => {
		expect(stripMarkers("…と報じた[1][3]。")).toBe("…と報じた。");
		expect(stripMarkers("Ships return [2].")).toBe("Ships return.");
	});
});

describe("linkMarkers", () => {
	it("leaves code as it was written", () => {
		const html = "<p><code>arr[1]</code></p><pre>x[2]</pre>";

		expect(linkMarkers(html, [1, 2], "a")).toBe(html);
	});

	it("reads a list of numbers in one pair of brackets", () => {
		const linked = linkMarkers("<p>Both [1, 2].</p>", [1, 2], "a");

		expect(linked).toContain('href="#a-1"');
		expect(linked).toContain('href="#a-2"');
		expect(linked).not.toContain("[1, 2]");
	});
});
