import { describe, expect, it } from "vitest";
import { CITE_GAP } from "#lib/ui/format.js";
import { type Citation, groupSources, linkCitations } from "./sources";

const article = (refId: string, title: string): Citation => ({
	URL: "",
	Title: title,
	Kind: "ARTICLE",
	RefID: refId,
});

describe("groupSources", () => {
	it("lists an article once and gives each of its chunks the same number", () => {
		const { sources, numberOf } = groupSources([
			article("a", "Alpha"),
			article("b", "Beta"),
			article("a", ""),
		]);

		expect(sources.map((s) => [s.title, s.href])).toEqual([
			["Alpha", "/articles/a"],
			["Beta", "/articles/b"],
		]);
		expect(numberOf).toEqual([1, 2, 1]);
	});

	it("keeps citations without an id or address apart", () => {
		const { sources } = groupSources([
			{ URL: "", Title: "One" },
			{ URL: "", Title: "Two" },
		]);

		expect(sources.map((s) => s.title)).toEqual(["One", "Two"]);
		expect(sources[0]?.href).toBeUndefined();
	});

	it("names a web source by its site and date, and an unnamed one by its site", () => {
		const { sources } = groupSources([
			{
				URL: "https://www.example.test/posts/a",
				Title: "",
				Kind: "WEB",
				PublishedAt: "2020-03-05T10:00:00Z",
			},
			{ URL: "", Title: "", Kind: "ARTICLE", RefID: "x" },
		]);

		expect(sources[0]).toEqual({
			title: "example.test",
			href: "https://www.example.test/posts/a",
			detail: "example.test · Mar 5, 2020",
		});
		expect(sources[1]?.title).toBe("Untitled source");
	});

	it("never links an address that is not http", () => {
		const { sources } = groupSources([
			{ URL: "javascript:alert(1)", Title: "bad" },
			{ URL: "44444444-4444-4444-8444-444444444444", Title: "legacy" },
			{ URL: "https://example.test/old", Title: "old" },
		]);

		expect(sources.map((s) => s.href)).toEqual([
			undefined,
			undefined,
			"https://example.test/old",
		]);
	});
});

describe("linkCitations", () => {
	const numbers = (html: string) =>
		[...html.matchAll(/data-cite="(\d+)"/g)].map((m) => m[1]);

	it("turns each marker into the number of its source", () => {
		const html = linkCitations("<p>A [1] B [2] C [3]</p>", [1, 1, 2], "t0");

		expect(numbers(html)).toEqual(["1", "1", "2"]);
		expect(html).toContain('href="#t0-2"');
		expect(html).toContain('aria-label="Source 2"');
		expect(html).not.toContain("[1]");
	});

	it("keeps a number on the line of the words before it", () => {
		const html = linkCitations("<p>A [1][2].</p>", [1, 2], "t");
		expect(html.replace(/<a [^>]*>/g, "<a>")).toBe(
			`<p>A${CITE_GAP}<a>1</a>${CITE_GAP}<a>2</a>.</p>`,
		);
	});

	it("names one source once where its chunks are cited side by side", () => {
		expect(
			numbers(linkCitations("<p>A [1, 2] B [1][2]</p>", [1, 1], "t")),
		).toEqual(["1", "1"]);
	});

	it("keeps the numbers that have a source when some have none", () => {
		const linked = linkCitations("<p>A [5, 2] B</p>", [1, 2], "t");

		expect(numbers(linked)).toEqual(["2"]);
		expect(linked).not.toContain("[5, 2]");
	});

	it("leaves code and numbers without a source as written", () => {
		const html =
			'<p>list[1] is <code class="x">a[1]</code> and [7]</p><pre><code>b[1]</code></pre>';

		const linked = linkCitations(html, [1], "t");

		expect(linked).toContain('<code class="x">a[1]</code>');
		expect(linked).toContain("<code>b[1]</code>");
		expect(linked).toContain("[7]");
		expect(numbers(linked)).toEqual(["1"]);
	});
});
