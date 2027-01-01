import { describe, expect, it } from "vitest";
import {
	listRecapSources,
	readRecapTopic,
	splitCitations,
} from "./recap-topic.js";

const POINTS = [
	"燃料と期限を切り替えられる。[1]",
	"使い分けが一致した。[2][1]",
];
const SUMMARY = ["止め方を切り替えられる実行環境", ...POINTS].join("\n");

describe("readRecapTopic", () => {
	it("reads the headline off the summary and the points off the bullets", () => {
		expect(readRecapTopic({ summary: SUMMARY, bullets: POINTS })).toEqual({
			headline: "止め方を切り替えられる実行環境",
			points: POINTS,
		});
	});

	it("takes the lines under the headline when there are no bullets", () => {
		expect(readRecapTopic({ summary: SUMMARY, bullets: [] }).points).toEqual(
			POINTS,
		);
	});

	it("reads a lone line that is not one of the points as the headline", () => {
		expect(
			readRecapTopic({ summary: "One line.", bullets: ["A point."] }),
		).toEqual({ headline: "One line.", points: ["A point."] });
	});

	it("has no headline when the first line is already the first point", () => {
		expect(
			readRecapTopic({ summary: POINTS.join("\n"), bullets: POINTS }),
		).toEqual({ headline: null, points: POINTS });
		expect(readRecapTopic({ summary: "One line.", bullets: [] })).toEqual({
			headline: null,
			points: ["One line."],
		});
	});
});

describe("splitCitations", () => {
	it("keeps the text and gives each marker as a number", () => {
		expect(splitCitations(POINTS[1] ?? "")).toEqual([
			"使い分けが一致した。",
			2,
			"",
			1,
			"",
		]);
	});
});

describe("listRecapSources", () => {
	const link = (n: number) => ({
		articleId: `art-${n}`,
		title: `Article ${n}`,
		sourceUrl: `https://blog.example.com/${n}`,
		publishedAt: "2020-01-02T10:00:00Z",
		lang: n === 3 ? "unknown" : "ja",
	});

	it("puts the cited articles first, in the order of their numbers", () => {
		const { sources, numberOf } = listRecapSources({
			evidenceLinks: [link(1), link(2), link(3)],
			references: [
				{
					id: 2,
					url: "https://other.example.org/x",
					domain: "other.example.org",
				},
				{ id: 1, url: "", domain: "blog.example.com", articleId: "art-2" },
			],
		});

		expect(sources).toEqual([
			{
				title: "Article 2",
				detail: "blog.example.com · Jan 2, 2020 · ja",
				href: "https://blog.example.com/2",
			},
			{
				title: "other.example.org",
				detail: "other.example.org",
				href: "https://other.example.org/x",
			},
			expect.objectContaining({ title: "Article 1" }),
			{
				title: "Article 3",
				detail: "blog.example.com · Jan 2, 2020",
				href: "https://blog.example.com/3",
			},
		]);
		expect([...numberOf]).toEqual([
			[1, 1],
			[2, 2],
		]);
	});

	it("gives no address to a link that is not safe to follow", () => {
		const { sources } = listRecapSources({
			evidenceLinks: [{ ...link(1), sourceUrl: "javascript:alert(1)" }],
		});

		expect(sources[0]?.href).toBeUndefined();
	});
});
