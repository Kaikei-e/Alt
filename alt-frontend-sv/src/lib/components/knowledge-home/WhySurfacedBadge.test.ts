import { describe, expect, it } from "vitest";
import { resolveWhyReason } from "./why-reason-map";

describe("WhySurfacedBadge reason mapping", () => {
	it("maps new_unread to 'New'", () => {
		const result = resolveWhyReason("new_unread");
		expect(result.label).toBe("New");
	});

	it("maps in_weekly_recap to 'In Recap'", () => {
		const result = resolveWhyReason("in_weekly_recap");
		expect(result.label).toBe("In Recap");
	});

	it("maps tag_hotspot with tag to 'Trending: {tag}'", () => {
		const result = resolveWhyReason("tag_hotspot", "AI");
		expect(result.label).toBe("Trending: AI");
	});

	it("maps tag_hotspot without tag to 'Trending'", () => {
		const result = resolveWhyReason("tag_hotspot");
		expect(result.label).toBe("Trending");
	});

	it("maps summary_completed to 'Summarized'", () => {
		const result = resolveWhyReason("summary_completed");
		expect(result.label).toBe("Summarized");
	});

	it("maps pulse_need_to_know to 'Need to Know'", () => {
		const result = resolveWhyReason("pulse_need_to_know");
		expect(result.label).toBe("Need to Know");
	});

	it("returns fallback for unknown code", () => {
		const result = resolveWhyReason("unknown_reason");
		expect(result.label).toBe("Info");
	});
});
