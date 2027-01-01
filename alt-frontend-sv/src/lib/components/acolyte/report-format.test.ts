import { describe, expect, it } from "vitest";
import {
	changeLines,
	humanize,
	linkMarkers,
	reasonLabel,
	reportSources,
	splitFooter,
} from "./report-format.js";

const ARTICLE = "01938e82-7c00-7a7b-9b10-200000000001";

const cite = (over: Record<string, unknown>) => ({
	claim_id: "analysis-1",
	source_id: ARTICLE,
	source_type: "article",
	quote: "",
	offset_start: 0,
	offset_end: 0,
	...over,
});

const FOOTER =
	"\n\n---\nSources:\n- [S2] Fuel \\[and\\] deadlines — Low Layer (https://a.example/x)\n- [S5] Old notes (https://b.example/y)";

describe("humanize", () => {
	it("writes an internal key as words", () => {
		expect(humanize("executive_summary")).toBe("Executive summary");
		expect(humanize("weekly_briefing")).toBe("Weekly briefing");
	});
});

describe("splitFooter", () => {
	const cites = [cite({ short_id: "S2" }), cite({ short_id: "S5" })];

	it("takes the appended source list off and keeps its publishers", () => {
		const { prose, publishers } = splitFooter(`Text [S2].${FOOTER}`, cites);
		expect(prose).toBe("Text [S2].");
		expect([...publishers]).toEqual([["S2", "Low Layer"]]);
	});

	it("leaves the list in the text when a citation does not cover it", () => {
		const body = `Text [S2].${FOOTER}`;
		expect(splitFooter(body, [cite({ short_id: "S2" })]).prose).toBe(body);
		expect(splitFooter(body, []).prose).toBe(body);
	});
});

describe("reportSources", () => {
	it("lists each source once, numbered as the text marks it, with its quotes", () => {
		const sources = reportSources(
			[
				cite({ short_id: "S5", title: "Old notes", quote: "One." }),
				cite({ short_id: "S5", title: "Old notes", quote: "Two." }),
				cite({
					source_type: "memo",
					source_id: "m-1",
					url: "javascript:alert(1)",
				}),
			],
			new Map([["S5", "Low Layer"]]),
		);

		expect(sources).toHaveLength(2);
		expect(sources[0]).toMatchObject({
			n: 2,
			title: "memo:m-1",
			href: undefined,
			original: undefined,
		});
		expect(sources[1]).toMatchObject({
			n: 5,
			title: "Old notes",
			publisher: "Low Layer",
			href: `/articles/${ARTICLE}`,
			quotes: ["One.", "Two."],
		});
	});
});

describe("linkMarkers", () => {
	const ids = new Map([
		["S1", 1],
		["S3", 3],
	]);

	it("turns known markers into numbers that point at their source", () => {
		expect(linkMarkers("<p>A [S1, S3].</p>", ids)).toBe(
			'<p>A <a class="a-cite" href="#source-1" aria-label="Source 1">1</a><a class="a-cite" href="#source-3" aria-label="Source 3">3</a>.</p>',
		);
	});

	it("leaves a marker with no source as it was written", () => {
		expect(linkMarkers("<p>B [S1, S9] [note].</p>", ids)).toBe(
			"<p>B [S1, S9] [note].</p>",
		);
	});
});

describe("edition history wording", () => {
	it("does not show the pipeline's own names", () => {
		expect(reasonLabel("LangGraph pipeline generation")).toBe(
			"Full generation",
		);
		expect(
			reasonLabel(
				"LangGraph pipeline generation [forced-accept-after-2-revisions]",
			),
		).toBe("Full generation, accepted after 2 revisions");
		expect(reasonLabel("Section rerun: analysis")).toBe("Section rerun");
		expect(reasonLabel("Initial generation")).toBe("Initial generation");
	});

	it("says what changed, by section name", () => {
		const item = (fieldName: string, changeKind: string) => ({
			fieldName,
			changeKind,
			oldFingerprint: "",
			newFingerprint: "",
		});
		expect(
			changeLines([
				item("section:executive_summary", "regenerated"),
				item("section:analysis", "regenerated"),
				item("title", "updated"),
			]),
		).toEqual(["Rewrote Executive summary, Analysis", "Updated Title"]);
	});
});
