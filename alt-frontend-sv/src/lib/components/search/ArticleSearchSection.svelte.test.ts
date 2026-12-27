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
			tags: ["AI", "ML"],
			matchedFields: ["title", "content"],
			publishedAt: "2026-04-18T12:00:00Z",
		},
		{
			id: "a2",
			title: "Web Development Trends",
			snippet: "SvelteKit and modern frameworks",
			link: "https://example.com/web-dev",
			tags: ["web"],
			matchedFields: ["title"],
		},
	],
	estimatedTotal: 42,
	hasMore: true,
};

describe("ArticleSearchSection Alt-Paper compliance", () => {
	it("renders section with data-role attribute", async () => {
		await render(ArticleSearchSection, {
			props: { section: sectionFixture, query: "AI" },
		});

		const section = document.querySelector(
			"[data-role='reference-articles-section']",
		);
		expect(section).not.toBeNull();
	});

	it("renders ARTICLES section label in uppercase", async () => {
		await render(ArticleSearchSection, {
			props: { section: sectionFixture, query: "AI" },
		});

		await expect.element(page.getByText(/ARTICLES/)).toBeInTheDocument();
		await expect.element(page.getByText("(42)")).toBeInTheDocument();
	});

	it("renders see all button with text character instead of icon", async () => {
		await render(ArticleSearchSection, {
			props: { section: sectionFixture, query: "AI" },
		});

		await expect.element(page.getByText(/See all/)).toBeInTheDocument();
	});

	it("renders article hit cards", async () => {
		await render(ArticleSearchSection, {
			props: { section: sectionFixture, query: "AI" },
		});

		await expect
			.element(page.getByText("AI Research Breakthrough"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Web Development Trends"))
			.toBeInTheDocument();
	});

	it("shows the date of a hit like the list search does, and nothing for a hit without one", async () => {
		const { container } = await render(ArticleSearchSection, {
			props: { section: sectionFixture, query: "AI" },
		});

		const hits = [...container.querySelectorAll("[data-role='article-hit']")];
		expect(
			hits.map((hit) => hit.querySelector(".ref-hit-date")?.textContent),
		).toEqual(["Apr 18, 2026", undefined]);
	});

	it("renders field badges and tag tokens", async () => {
		await render(ArticleSearchSection, {
			props: { section: sectionFixture, query: "AI" },
		});

		// "content" badge appears only in the first hit's matchedFields
		await expect.element(page.getByText("content")).toBeInTheDocument();
		// "ML" tag appears only in the first hit
		await expect.element(page.getByText("ML")).toBeInTheDocument();
	});

	it("renders the snippet as plain escaped text instead of HTML (XSS regression guard)", async () => {
		const maliciousSection: ArticleSectionData = {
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
		};

		await render(ArticleSearchSection, {
			props: { section: maliciousSection, query: "AI" },
		});

		// The snippet text must show up verbatim as text content...
		await expect
			.element(page.getByText(/<img src=x onerror=/))
			.toBeInTheDocument();
		// ...and must never be parsed into a real <img> element.
		expect(document.querySelector(".ref-hit-snippet img")).toBeNull();
	});

	it("shows empty state with italic text", async () => {
		const emptySection: ArticleSectionData = {
			hits: [],
			estimatedTotal: 0,
			hasMore: false,
		};

		await render(ArticleSearchSection, {
			props: { section: emptySection, query: "AI" },
		});

		await expect
			.element(page.getByText(/No matching articles/))
			.toBeInTheDocument();
	});
});
