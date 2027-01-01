import { describe, expect, it } from "vitest";
import {
	genreLabel,
	readRecapSummary,
	recapHeadline,
} from "./recap-summary.js";

describe("readRecapSummary", () => {
	it("reads the first line as the headline and the next as the first point", () => {
		expect(readRecapSummary("Title\n\n  First point \nSecond point")).toEqual({
			headline: "Title",
			point: "First point",
		});
	});

	it("finds no headline in a summary of one line", () => {
		expect(readRecapSummary("Only a sentence.\n")).toBeNull();
		expect(readRecapSummary("")).toBeNull();
	});
});

describe("recapHeadline", () => {
	it("is the first line with words in it", () => {
		expect(recapHeadline("\nTitle\nPoint")).toBe("Title");
		expect(recapHeadline("Only a sentence.")).toBe("Only a sentence.");
		expect(recapHeadline("")).toBe("");
	});
});

describe("genreLabel", () => {
	it("turns the worker's identifier into words", () => {
		expect(genreLabel("software_dev")).toBe("Software dev");
		expect(genreLabel("software_dev_001")).toBe("Software dev");
		expect(genreLabel("ai_data")).toBe("AI data");
		expect(genreLabel("Research")).toBe("Research");
	});
});
