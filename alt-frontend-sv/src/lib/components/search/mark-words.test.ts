import { describe, expect, it } from "vitest";
import { markWords } from "./mark-words";

const marked = (text: string, query: string) =>
	markWords(text, query)
		.filter((part) => part.hit)
		.map((part) => part.text);

describe("markWords", () => {
	it("marks each word of the query, ignoring case", () => {
		expect(marked("Rust and rust in production", "RUST production")).toEqual([
			"Rust",
			"rust",
			"production",
		]);
	});

	it("takes a full-width space as a break between words", () => {
		expect(marked("燃料は命令を数え、期限は時計を見る", "燃料　期限")).toEqual([
			"燃料",
			"期限",
		]);
	});

	it("reads the characters of the query literally", () => {
		expect(marked("C++ (2026) and C", "c++ (2026)")).toEqual(["C++", "(2026)"]);
	});

	it("prefers the longer word when one holds another", () => {
		expect(marked("runtime", "run runtime")).toEqual(["runtime"]);
	});

	it("keeps the whole text in order and marks nothing for an empty query", () => {
		const parts = markWords("alpha beta", "   ");
		expect(parts).toEqual([{ text: "alpha beta", hit: false }]);
		expect(
			markWords("alpha beta", "beta")
				.map((part) => part.text)
				.join(""),
		).toBe("alpha beta");
	});
});
