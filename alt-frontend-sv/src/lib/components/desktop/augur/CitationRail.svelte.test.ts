import { describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import CitationChip from "./CitationChip.svelte";
import CitationRail from "./CitationRail.svelte";
import type { Citation } from "./sources";

const entries = () =>
	document.querySelectorAll<HTMLElement>(
		'section[aria-labelledby="rail-citations-heading"] li',
	);

describe("CitationRail", () => {
	// Two entries with an empty RefID used to share a key and abort the chat's mount.
	it("renders WEB and legacy citations when both have empty RefID", async () => {
		const citations: Citation[] = [
			{ URL: "", Title: "summary", Kind: "SUMMARY", RefID: "2222" },
			{ URL: "", Title: "article", Kind: "ARTICLE", RefID: "3333" },
			{
				URL: "https://example.test/p",
				Title: "Reference",
				Kind: "WEB",
				RefID: "",
			},
			{ URL: "4444", Title: "legacy", Kind: "UNSPECIFIED", RefID: "" },
		];

		await render(CitationRail, { props: { citations } });

		await expect
			.element(page.getByRole("heading", { name: "Sources" }))
			.toBeInTheDocument();
		expect(entries()).toHaveLength(4);
		await expect
			.element(page.getByRole("link", { name: "summary" }))
			.toHaveAttribute("href", "/articles/2222");
		await expect
			.element(page.getByRole("link", { name: "article" }))
			.toHaveAttribute("href", "/articles/3333");
		await expect
			.element(page.getByRole("link", { name: "Reference" }))
			.toHaveAttribute("target", "_blank");
		expect(entries()[3]?.querySelector("a")).toBeNull();
		expect(entries()[3]?.textContent).toContain("legacy");
	});

	it("lists several chunks of one article as one numbered source", async () => {
		const citations: Citation[] = Array.from({ length: 9 }, () => ({
			URL: "",
			Title: "Synthetic Nine-Chunk Article",
			Kind: "ARTICLE" as const,
			RefID: "5555",
		}));

		await render(CitationRail, { props: { citations } });

		expect(entries()).toHaveLength(1);
		expect(entries()[0]?.id).toBe("rail-1");
		expect(entries()[0]?.querySelector("a")?.getAttribute("href")).toBe(
			"/articles/5555",
		);
	});

	it("shows what else was read on this beside the sources", async () => {
		const citations: Citation[] = [
			{ URL: "", Title: "Direct", Kind: "ARTICLE", RefID: "6666" },
		];
		const relatedCitations: Citation[] = [
			{ URL: "", Title: "Neighbor A", Kind: "ARTICLE", RefID: "7777" },
			{ URL: "", Title: "Neighbor B", Kind: "ARTICLE", RefID: "" },
		];

		await render(CitationRail, { props: { citations, relatedCitations } });

		await expect
			.element(page.getByRole("heading", { name: "Also read on this" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Neighbor A" }))
			.toHaveAttribute("href", "/articles/7777");
		await expect.element(page.getByText("Neighbor B")).toBeInTheDocument();
	});

	it("says nothing before an answer, and that none were cited after one", async () => {
		const view = await render(CitationRail, { props: { citations: [] } });
		expect(document.querySelector(".citation-rail")?.textContent?.trim()).toBe(
			"",
		);

		await view.rerender({ citations: [], answered: true });

		await expect
			.element(page.getByText("This answer cites no sources."))
			.toBeInTheDocument();
	});

	it("keeps a chip's number its own", async () => {
		let selected = -1;
		await render(CitationChip, {
			props: { index: 3, onSelect: (index: number) => (selected = index) },
		});

		await page.getByRole("button", { name: "Citation 4", exact: true }).click();

		expect(selected).toBe(3);
	});
});
