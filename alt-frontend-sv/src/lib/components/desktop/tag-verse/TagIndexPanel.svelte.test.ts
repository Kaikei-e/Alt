import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { TagCloudItem } from "#lib/connect/index.js";
import TagIndexPanel from "./TagIndexPanel.svelte";

const TAGS: TagCloudItem[] = [
	{
		tagName: "svelte",
		articleCount: 1,
		positionX: 0,
		positionY: 0,
		positionZ: 0,
		clusterId: 1,
	},
	{
		tagName: "rust",
		articleCount: 45,
		positionX: 1,
		positionY: 1,
		positionZ: 1,
		clusterId: 2,
	},
	{
		tagName: "golang",
		articleCount: 28,
		positionX: -1,
		positionY: 2,
		positionZ: 0,
		clusterId: 0,
	},
];

describe("TagIndexPanel", () => {
	it("renders tag buttons inside ul/li with accessible names including article count and filters via search box", async () => {
		const onSelectTag = vi.fn();
		const { container } = await render(TagIndexPanel, {
			props: {
				tags: TAGS,
				selectedTag: "rust",
				onSelectTag,
			},
		});

		await page.getByRole("button", { name: "Show as a list" }).click();

		const searchInput = page.getByLabelText("Find a tag");
		await expect.element(searchInput).toBeInTheDocument();

		expect(container.querySelectorAll("ul > li").length).toBe(3);

		const rustButton = page.getByRole("button", { name: "rust, 45 articles" });
		await expect
			.element(rustButton, { timeout: 1000 })
			.toHaveAttribute("aria-current", "true");

		const svelteButton = page.getByRole("button", {
			name: "svelte, 1 article",
		});
		await expect.element(svelteButton, { timeout: 1000 }).toBeInTheDocument();

		await searchInput.fill("SVE");
		await expect.element(svelteButton, { timeout: 1000 }).toBeInTheDocument();
		await expect.element(rustButton, { timeout: 1000 }).not.toBeInTheDocument();

		await svelteButton.click();
		expect(onSelectTag).toHaveBeenCalledWith("svelte");
	});

	it("shows 'No matching tags.' only when a non-empty search filters everything out, not when tags list is empty", async () => {
		const { container, rerender } = await render(TagIndexPanel, {
			props: {
				tags: [],
				selectedTag: null,
				onSelectTag: vi.fn(),
			},
		});

		expect(container.textContent).not.toContain("No matching tags.");
		await page.getByRole("button", { name: "Show as a list" }).click();

		await rerender({
			tags: TAGS,
			selectedTag: null,
			onSelectTag: vi.fn(),
		});

		const searchInput = page.getByLabelText("Find a tag");
		await searchInput.fill("nonexistent-tag");
		expect(container.textContent).toContain("No matching tags.");
	});

	it("keeps the list closed until asked, and says what the button controls", async () => {
		const { container } = await render(TagIndexPanel, {
			props: {
				tags: TAGS,
				selectedTag: null,
				onSelectTag: vi.fn(),
			},
		});

		const show = page.getByRole("button", { name: "Show as a list" });
		await expect.element(show).toHaveAttribute("aria-expanded", "false");
		await expect.element(page.getByLabelText("Find a tag")).not.toBeVisible();
		await show.click();

		const hide = page.getByRole("button", { name: "Hide the list" });
		await expect.element(hide).toHaveAttribute("aria-expanded", "true");
		const controlsId = hide.element().getAttribute("aria-controls");
		expect(container.querySelector(`#${controlsId}`)).not.toBeNull();
		await expect.element(page.getByLabelText("Find a tag")).toBeVisible();
	});
});
