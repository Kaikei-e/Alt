import { describe, expect, it } from "vitest";
import { resolveWhyReason } from "./why-reason-map";

describe("why-reason-map", () => {
	describe("urgent reasons", () => {
		it("pulse_need_to_know has its label", () => {
			const result = resolveWhyReason("pulse_need_to_know");
			expect(result.label).toBe("Need to Know");
		});
	});

	describe("fresh reasons", () => {
		it("new_unread has its label", () => {
			const result = resolveWhyReason("new_unread");
			expect(result.label).toBe("New");
		});

		it("summary_completed has its label", () => {
			const result = resolveWhyReason("summary_completed");
			expect(result.label).toBe("Summarized");
		});
	});

	describe("contextual reasons", () => {
		it("in_weekly_recap has its label", () => {
			const result = resolveWhyReason("in_weekly_recap");
			expect(result.label).toBe("In Recap");
		});

		it("tag_hotspot has its label", () => {
			const result = resolveWhyReason("tag_hotspot");
			expect(result.label).toBe("Trending");
		});

		it("tag_hotspot with tag produces 'Trending: <tag>' label", () => {
			const result = resolveWhyReason("tag_hotspot", "rust");
			expect(result.label).toBe("Trending: rust");
		});

		it("recent_interest_match has its label", () => {
			const result = resolveWhyReason("recent_interest_match");
			expect(result.label).toBe("Interest");
		});

		it("related_to_recent_search has its label", () => {
			const result = resolveWhyReason("related_to_recent_search");
			expect(result.label).toBe("Search related");
		});
	});

	describe("fallback", () => {
		it("unknown code falls back to 'Info'", () => {
			const result = resolveWhyReason("unknown_code");
			expect(result.label).toBe("Info");
		});
	});

	it("gives a label and nothing about how to draw it", () => {
		expect(Object.keys(resolveWhyReason("new_unread"))).toEqual(["label"]);
	});
});
