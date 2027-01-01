import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { TagSectionData } from "#lib/connect/global_search.js";
import TagSearchSection from "./TagSearchSection.svelte";

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
}));

const sectionFixture: TagSectionData = {
	hits: [
		{ tagName: "artificial intelligence", articleCount: 1280 },
		{ tagName: "svelte", articleCount: 1 },
	],
	total: 2,
};

const show = (section: TagSectionData) =>
	render(TagSearchSection, { props: { section, query: "AI" } });

describe("TagSearchSection", () => {
	it("is a section headed Tags", async () => {
		await show(sectionFixture);

		await expect
			.element(page.getByRole("heading", { name: "Tags" }))
			.toBeInTheDocument();
		expect(
			document.querySelector("[data-role='reference-tags-section']"),
		).not.toBeNull();
	});

	it("links each tag to its articles, with the count in words", async () => {
		await show(sectionFixture);

		await expect
			.element(page.getByRole("link", { name: /artificial intelligence/ }))
			.toHaveAttribute(
				"href",
				"/articles/by-tag?tag=artificial%20intelligence",
			);
		await expect.element(page.getByText("1,280 articles")).toBeInTheDocument();
		await expect
			.element(page.getByText("1 article", { exact: true }))
			.toBeInTheDocument();
	});

	it("says so when no tag matches", async () => {
		await show({ hits: [], total: 0 });

		await expect
			.element(page.getByText("No matching tags."))
			.toBeInTheDocument();
	});
});
