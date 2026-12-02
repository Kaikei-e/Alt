import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { KnowledgeHomeItemData } from "#lib/connect/knowledge_home.js";
import KnowledgeCard from "./KnowledgeCard.svelte";

function makeItem(
	overrides: Partial<KnowledgeHomeItemData> = {},
): KnowledgeHomeItemData {
	return {
		itemKey: "article:test-123",
		itemType: "article",
		articleId: "test-123",
		title: "Test Article Title",
		publishedAt: "2026-03-17T10:00:00Z",
		summaryExcerpt: "This is a test summary excerpt.",
		summaryState: "ready",
		tags: ["AI", "ML", "Go", "Rust", "Python"],
		why: [{ code: "new_unread" }, { code: "tag_hotspot", tag: "AI" }],
		score: 0.85,
		...overrides,
	};
}

// The skeleton is scoped-CSS (`.skeleton-line` + a component-local
// `@keyframes pulse`), not the Tailwind `animate-pulse` utility, so assert on
// the rendered element plus its computed animation rather than a class name.
// Svelte prefixes component-scoped keyframes, so the animation name is
// `svelte-<hash>-pulse`.
function expectPulsingSkeleton(container: HTMLElement): void {
	const skeletonLines = container.querySelectorAll(".skeleton-line");
	expect(skeletonLines.length).toBeGreaterThan(0);
	for (const line of skeletonLines) {
		expect(getComputedStyle(line).animationName).toMatch(/pulse$/);
	}
}

describe("KnowledgeCard", () => {
	it("labels overflow tags explicitly", async () => {
		await render(KnowledgeCard, {
			props: {
				item: makeItem(),
				onAction: vi.fn(),
			},
		});

		await expect.element(page.getByText("+2 tags")).toBeInTheDocument();
	});

	it("renders title and summary when ready", async () => {
		await render(KnowledgeCard, {
			props: {
				item: makeItem({
					title: "My Article",
					summaryExcerpt: "Summary text here",
					summaryState: "ready",
				}),
				onAction: vi.fn(),
			},
		});

		await expect.element(page.getByText("My Article")).toBeInTheDocument();
		await expect
			.element(page.getByText("Summary text here"))
			.toBeInTheDocument();
	});

	it("shows skeleton lines when summary_state is pending", async () => {
		const { container } = await render(KnowledgeCard, {
			props: {
				item: makeItem({
					summaryState: "pending",
					summaryExcerpt: undefined,
				}),
				onAction: vi.fn(),
			},
		});

		// Should show Summarizing chip
		await expect.element(page.getByText("Summarizing")).toBeInTheDocument();

		// Should show pulse skeleton, not text
		expectPulsingSkeleton(container);
		expect(container.querySelector(".card-summary")).toBeNull();
	});

	it("shows skeleton lines when summary_state is missing", async () => {
		const { container } = await render(KnowledgeCard, {
			props: {
				item: makeItem({
					summaryState: "missing",
					summaryExcerpt: undefined,
				}),
				onAction: vi.fn(),
			},
		});

		expectPulsingSkeleton(container);
		expect(container.querySelector(".card-summary")).toBeNull();
	});

	it("renders supersede badge when supersedeInfo is present", async () => {
		await render(KnowledgeCard, {
			props: {
				item: makeItem({
					supersedeInfo: {
						state: "summary_updated",
						supersededAt: "2026-03-17T14:00:00Z",
						previousSummaryExcerpt: "Old summary",
						previousTags: ["OldTag"],
						previousWhyCodes: ["new_unread"],
					},
				}),
				onAction: vi.fn(),
			},
		});

		await expect.element(page.getByText("Summary updated")).toBeInTheDocument();
	});

	it("renders high-signal why badges and suppresses zero-entropy new_unread / summary_completed", async () => {
		const { container } = await render(KnowledgeCard, {
			props: {
				item: makeItem({
					why: [
						{ code: "new_unread" },
						{ code: "summary_completed" },
						{ code: "tag_hotspot", tag: "Rust" },
					],
				}),
				onAction: vi.fn(),
			},
		});

		await expect.element(page.getByText("Trending: Rust")).toBeInTheDocument();
		expect(container.textContent).not.toContain("New");
	});

	it("calls onAction('open', item) when clicking the title and renders source hostname", async () => {
		const onAction = vi.fn();
		const item = makeItem({
			title: "Clickable Headline",
			url: "https://www.example.com/posts/123",
		});
		await render(KnowledgeCard, {
			props: {
				item,
				onAction,
			},
		});

		await expect
			.element(page.getByTestId("card-source"))
			.toHaveTextContent("example.com");
		await page.getByRole("button", { name: "Clickable Headline" }).click();
		expect(onAction).toHaveBeenCalledWith("open", item);
	});

	it("marks the card link-unavailable when item.url is empty", async () => {
		await render(KnowledgeCard, {
			props: {
				item: makeItem({ url: undefined }),
				onAction: vi.fn(),
			},
		});

		await expect
			.element(page.getByTestId("kh-card-link-unavailable"))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("kh-card-link-unavailable"))
			.toHaveAttribute("aria-disabled", "true");
	});

	it("does not mark the card link-unavailable when item.url is present", async () => {
		const { container } = await render(KnowledgeCard, {
			props: {
				item: makeItem({ url: "https://example.com/article" }),
				onAction: vi.fn(),
			},
		});

		const flag = container.querySelector(
			"[data-testid='kh-card-link-unavailable']",
		);
		expect(flag).toBeNull();
	});
});
