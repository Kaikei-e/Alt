import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../../routes/layout.css";
import {
	MorningLetterBulletEnrichmentSchema,
	MorningLetterDocumentSchema,
	MorningLetterSourceProtoSchema,
} from "#lib/gen/alt/morning_letter/v2/morning_letter_pb.js";
import MorningLetterDocumentCore from "./MorningLetterDocumentCore.svelte";

const letter = create(MorningLetterDocumentSchema, {
	id: "letter-1",
	targetDate: "2026-04-07",
	body: {
		lead: "The morning in brief.",
		sections: [
			{ key: "top3", title: "Harbour reopens", bullets: ["Ships return."] },
			{ key: "what_changed", title: "What Changed", bullets: ["Fog lifted."] },
		],
	},
});

function source(articleId: string, position: number) {
	return create(MorningLetterSourceProtoSchema, {
		letterId: "letter-1",
		sectionKey: "overnight",
		articleId,
		sourceType: 2,
		position,
	});
}

function article(articleId: string, articleTitle: string, feedTitle: string) {
	return create(MorningLetterBulletEnrichmentSchema, {
		sectionKey: "overnight",
		articleId,
		articleTitle,
		articleAltHref: `/articles/${articleId}`,
		feedTitle,
	});
}

const sourcesBlock = () => page.getByRole("region", { name: "Sources" });

describe("MorningLetterDocumentCore sources", () => {
	it("lists the articles the letter was written from, once for the whole letter", async () => {
		await render(MorningLetterDocumentCore, {
			letter,
			sources: [source("a1", 0), source("a2", 1), source("a3", 2)],
			sourcesLoading: false,
			enrichments: [
				article("a1", "Harbour gates open", "Example Gazette"),
				article("a2", "", ""),
			],
		});

		await expect.element(sourcesBlock()).toBeInTheDocument();
		const link = sourcesBlock().getByRole("link", {
			name: "Harbour gates open",
		});
		await expect.element(link).toHaveAttribute("href", "/articles/a1");
		await expect
			.element(sourcesBlock().getByText("Example Gazette"))
			.toBeInTheDocument();
		await expect
			.element(sourcesBlock().getByText("and 2 more"))
			.toBeInTheDocument();
	});

	it("lists an article cited in two sections once", async () => {
		const cited = article("a1", "Harbour gates open", "Example Gazette");
		await render(MorningLetterDocumentCore, {
			letter,
			sources: [
				source("a1", 0),
				{ ...source("a1", 1), sectionKey: "top3" },
				source("a2", 2),
			],
			sourcesLoading: false,
			enrichments: [cited, { ...cited, sectionKey: "top3" }],
		});

		await expect
			.element(sourcesBlock().getByText("and 1 more", { exact: true }))
			.toBeInTheDocument();
		expect(sourcesBlock().getByRole("link").elements()).toHaveLength(1);
	});

	it("counts the sources while their titles are unknown", async () => {
		await render(MorningLetterDocumentCore, {
			letter,
			sources: [source("a1", 0)],
			sourcesLoading: false,
			enrichments: [],
		});

		await expect
			.element(sourcesBlock().getByText("1 article", { exact: true }))
			.toBeInTheDocument();
	});

	it("shows no sources block for a letter without sources", async () => {
		await render(MorningLetterDocumentCore, {
			letter,
			sources: [],
			sourcesLoading: false,
		});

		await expect
			.element(page.getByText("The morning in brief."))
			.toBeInTheDocument();
		await expect.element(sourcesBlock()).not.toBeInTheDocument();
	});

	it("says once that the sources are loading", async () => {
		await render(MorningLetterDocumentCore, {
			letter,
			sources: [],
			sourcesLoading: true,
		});

		await expect
			.element(page.getByText("Loading sources…"))
			.toBeInTheDocument();
	});

	it("numbers the sources and cites them under the section that used them", async () => {
		await render(MorningLetterDocumentCore, {
			letter,
			sources: [
				{ ...source("a1", 0), sectionKey: "what_changed" },
				{ ...source("a2", 1), sectionKey: "top3" },
			],
			sourcesLoading: false,
			enrichments: [
				article("a1", "Harbour gates open", "Example Gazette"),
				article("a2", "Fog over the bay", "Example Gazette"),
			],
		});

		await expect
			.element(
				page
					.getByRole("region", { name: "Harbour reopens" })
					.getByRole("link", { name: "Source 2" }),
			)
			.toBeVisible();
		await page.getByRole("link", { name: "Source 1" }).click();
		await expect
			.poll(() => document.activeElement?.textContent)
			.toBe("Harbour gates open");
		expect(location.hash).toBe("");
	});

	it("names nothing that has no role to be named", async () => {
		const { container } = await render(MorningLetterDocumentCore, {
			letter,
			sources: [],
			sourcesLoading: false,
		});

		expect(container.querySelector("footer[aria-label]")).toBeNull();
	});
});
