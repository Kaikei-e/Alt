import { describe, expect, it } from "vitest";
import { CITE_GAP } from "#lib/ui/format.js";
import {
	changeLines,
	humanize,
	linkMarkers,
	reasonLabel,
	reportSources,
	stripFooter,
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

// Written by running acolyte-orchestrator's render_sources_footer; it never fills in a publisher.
const FOOTER =
	"\n\n---\nSources:\n- [S1] Fuel \\[and\\] deadlines — what \\(really\\) stops a plugin (https://a.example/x_\\(y\\))\n- [S2] Old notes — part 2 (https://b.example/y)\n- [S3] No address";

describe("humanize", () => {
	it("writes an internal key as words", () => {
		expect(humanize("executive_summary")).toBe("Executive summary");
		expect(humanize("weekly_briefing")).toBe("Weekly briefing");
	});
});

describe("stripFooter", () => {
	const cites = ["S1", "S2", "S3"].map((id) => cite({ short_id: id }));

	it("takes the appended source list off when the citations cover it", () => {
		expect(stripFooter(`Text [S1].${FOOTER}`, cites)).toBe("Text [S1].");
	});

	it("leaves the list in the text when a citation does not cover it", () => {
		const body = `Text [S1].${FOOTER}`;
		expect(stripFooter(body, cites.slice(1))).toBe(body);
		expect(stripFooter(body, [])).toBe(body);
	});
});

describe("reportSources", () => {
	it("lists each source once, numbered as the text marks it, with each quote once", () => {
		const sources = reportSources([
			cite({
				short_id: "S5",
				title: "Old notes — part 2",
				url: "https://b.example/y",
				quote: "One.",
			}),
			cite({ short_id: "S5", quote: "One." }),
			cite({ short_id: "S5", quote: "Two." }),
			cite({
				short_id: "S2",
				source_type: "memo",
				source_id: "m-1",
				url: "javascript:alert(1)",
			}),
		]);

		expect(sources).toHaveLength(2);
		expect(sources[0]).toMatchObject({
			n: 2,
			title: "memo:m-1",
			host: "",
			href: undefined,
			original: undefined,
		});
		expect(sources[1]).toMatchObject({
			n: 5,
			title: "Old notes — part 2",
			host: "b.example",
			href: `/articles/${ARTICLE}`,
			quotes: ["One.", "Two."],
		});
	});

	it("gives no number to a source the text cannot be matched to", () => {
		const sources = reportSources([
			cite({ claim_id: "overview-1", source_id: "old", source_type: "memo" }),
			cite({ short_id: "S1" }),
		]);

		expect(sources.map((s) => s.n)).toEqual([1, undefined]);
		expect(sources[1]?.named).toBe(false);
	});
});

describe("linkMarkers", () => {
	const ids = new Map([
		["S1", 1],
		["S3", 3],
	]);

	it("turns known markers into numbers that point at their source", () => {
		expect(linkMarkers("<p>A [S1, S3].</p>", ids)).toBe(
			`<p>A${CITE_GAP}<a class="a-cite" href="#source-1" aria-label="Source 1">1</a>${CITE_GAP}<a class="a-cite" href="#source-3" aria-label="Source 3">3</a>.</p>`,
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
