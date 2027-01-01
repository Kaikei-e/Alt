import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { ArticleSectionData } from "#lib/connect/global_search.js";
import ArticleSearchSection from "./ArticleSearchSection.svelte";

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
}));

const sectionFixture: ArticleSectionData = {
	hits: [
		{
			id: "a1",
			title: "AI Research Breakthrough",
			snippet: "New model achieves <em>state-of-the-art</em> results",
			link: "https://example.com/ai-research",
			tags: ["AI", "ML", "agents", "dropped"],
			matchedFields: ["title", "content"],
			publishedAt: "2020-03-04T00:00:00Z",
		},
		{
			id: "a2",
			title: "Web Development Trends",
			snippet: "SvelteKit and modern frameworks",
			link: "https://example.com/web-dev",
			tags: [],
			matchedFields: [],
		},
	],
	estimatedTotal: 1420,
	hasMore: true,
};

const show = (section: ArticleSectionData, query = "model") =>
	render(ArticleSearchSection, { props: { section, query } });

describe("ArticleSearchSection", () => {
	it("is a section headed Articles", async () => {
		await show(sectionFixture);

		await expect
			.element(page.getByRole("heading", { name: "Articles" }))
			.toBeInTheDocument();
		expect(
			document.querySelector("[data-role='reference-articles-section']"),
		).not.toBeNull();
	});

	it("links the whole count to the full results", async () => {
		await show(sectionFixture, "distributed systems");

		await expect
			.element(page.getByRole("link", { name: "All 1,420 articles" }))
			.toHaveAttribute("href", "/feeds/search?q=distributed%20systems");
	});

	it("offers no All link when everything is already here", async () => {
		await show({ ...sectionFixture, estimatedTotal: 2, hasMore: false });

		await expect
			.element(page.getByRole("link", { name: /^All/ }))
			.not.toBeInTheDocument();
	});

	it("links each row to the article, with its address and title", async () => {
		await show(sectionFixture);

		await expect
			.element(page.getByRole("link", { name: /AI Research Breakthrough/ }))
			.toHaveAttribute(
				"href",
				"/articles/a1?url=https%3A%2F%2Fexample.com%2Fai-research&title=AI+Research+Breakthrough",
			);
	});

	it("shows the date, up to three tags and what matched", async () => {
		await show(sectionFixture);

		const row = document.querySelectorAll("[data-role='article-hit']")[0];
		const text = row?.textContent ?? "";
		expect(text).toContain("Mar 4, 2020");
		expect(text).toContain("AI, ML, agents");
		expect(text).not.toContain("dropped");
		expect(text).toContain("matched in title, content");
	});

	it("sets the words searched in bold", async () => {
		await show(sectionFixture, "frameworks");

		await expect
			.poll(() =>
				Array.from(
					document.querySelectorAll("[data-role='article-hit'] b"),
				).map((b) => b.textContent),
			)
			.toEqual(["frameworks"]);
	});

	it("renders the snippet as plain escaped text instead of HTML (XSS regression guard)", async () => {
		await show(
			{
				hits: [
					{
						id: "a3",
						title: "Malicious Feed Article",
						snippet: '<img src=x onerror="window.__xss = true">',
						link: "https://example.com/malicious",
						tags: [],
						matchedFields: ["content"],
					},
				],
				estimatedTotal: 1,
				hasMore: false,
			},
			"img",
		);

		await expect
			.element(page.getByText(/<img src=x onerror=/))
			.toBeInTheDocument();
		expect(document.querySelector("[data-role='article-hit'] img")).toBeNull();
	});

	it("says so when no article matches", async () => {
		await show({ hits: [], estimatedTotal: 0, hasMore: false });

		await expect
			.element(page.getByText("No matching articles."))
			.toBeInTheDocument();
	});
});
