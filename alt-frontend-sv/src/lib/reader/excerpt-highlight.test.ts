import { describe, expect, it } from "vitest";
import { locateExcerpt } from "./excerpt-highlight.js";

describe("locateExcerpt", () => {
	it("finds an excerpt inside one text", () => {
		expect(locateExcerpt(["alpha beta gamma"], "beta")).toEqual({
			start: { chunk: 0, offset: 6 },
			end: { chunk: 0, offset: 10 },
		});
	});

	it("spans texts split by markup", () => {
		expect(
			locateExcerpt(["燃料は実行した", "命令を数え", "る。"], "実行した命令"),
		).toEqual({
			start: { chunk: 0, offset: 3 },
			end: { chunk: 1, offset: 2 },
		});
	});

	it("ignores differences in white space", () => {
		expect(
			locateExcerpt(["one\n   two", "three"], " one two\n\nthree "),
		).toEqual({
			start: { chunk: 0, offset: 0 },
			end: { chunk: 1, offset: 5 },
		});
	});

	it("prefers a place where the words are spaced as in the excerpt", () => {
		expect(locateExcerpt(["thecat sat. The ", "the cat"], "the\n cat")).toEqual(
			{
				start: { chunk: 1, offset: 0 },
				end: { chunk: 1, offset: 7 },
			},
		);
	});

	it("returns nothing for a passage that is not there, or an empty one", () => {
		expect(locateExcerpt(["alpha"], "omega")).toBeNull();
		expect(locateExcerpt(["alpha"], "  \n ")).toBeNull();
	});
});
