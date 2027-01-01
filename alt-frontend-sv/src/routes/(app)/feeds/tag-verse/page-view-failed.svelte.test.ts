import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
	afterNavigate: vi.fn(),
	snapshot: vi.fn(),
}));

// What a tab left open across a deploy sees: the chunk it asks for is gone.
vi.mock("#lib/components/desktop/tag-verse/TagVerseScreen.svelte", () => {
	throw new TypeError("Failed to fetch dynamically imported module");
});

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	fetchTagCloud: vi.fn().mockResolvedValue({ tags: [], edges: [] }),
}));

import Page from "./+page.svelte";

describe("Tag Verse page when the 3D view cannot be fetched", () => {
	it("asks for a reload", async () => {
		await page.viewport(1280, 800);
		await render(Page);

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Could not load the 3D view.");
		await expect
			.element(page.getByRole("button", { name: "Retry" }))
			.toBeVisible();
		await expect
			.element(page.getByRole("heading", { level: 1, name: "Tag Verse" }))
			.toBeVisible();
	});
});
