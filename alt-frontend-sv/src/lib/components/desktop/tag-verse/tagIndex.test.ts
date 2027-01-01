import { describe, expect, it } from "vitest";
import type { TagCloudItem } from "#lib/connect/index.js";
import {
	filterTagsForIndex,
	sortTagsForIndex,
	tagCountLabel,
} from "./tagIndex.js";

const SAMPLE_TAGS: TagCloudItem[] = [
	{
		tagName: "svelte",
		articleCount: 12,
		positionX: 1,
		positionY: 2,
		positionZ: 3,
		clusterId: 1,
	},
	{
		tagName: "rust",
		articleCount: 45,
		positionX: -1,
		positionY: 0,
		positionZ: 2,
		clusterId: 1,
	},
	{
		tagName: "ai",
		articleCount: 45,
		positionX: 0,
		positionY: 1,
		positionZ: -1,
		clusterId: 2,
	},
	{
		tagName: "GoLang",
		articleCount: 20,
		positionX: 2,
		positionY: -2,
		positionZ: 0,
		clusterId: 0,
	},
];

describe("tagIndex pure helpers", () => {
	it("sorts tags by articleCount descending with tagName ascending tiebreak without mutating input", () => {
		const copy = [...SAMPLE_TAGS];
		const sorted = sortTagsForIndex(SAMPLE_TAGS);

		expect(SAMPLE_TAGS).toEqual(copy);
		expect(sorted.map((t) => t.tagName)).toEqual([
			"ai",
			"rust",
			"GoLang",
			"svelte",
		]);
	});

	it("filters tags by case-insensitive substring and preserves sort order", () => {
		expect(filterTagsForIndex(SAMPLE_TAGS, "").map((t) => t.tagName)).toEqual([
			"ai",
			"rust",
			"GoLang",
			"svelte",
		]);

		expect(
			filterTagsForIndex(SAMPLE_TAGS, "  gol ").map((t) => t.tagName),
		).toEqual(["GoLang"]);

		expect(filterTagsForIndex(SAMPLE_TAGS, "S").map((t) => t.tagName)).toEqual([
			"rust",
			"svelte",
		]);

		expect(filterTagsForIndex(SAMPLE_TAGS, "nonexistent")).toEqual([]);
	});

	it("says how many tags there are, or that only the most used are here", () => {
		expect(tagCountLabel(1)).toBe("1 tag");
		expect(tagCountLabel(299)).toBe("299 tags");
		expect(tagCountLabel(300)).toBe("The 300 most used tags");
	});
});
