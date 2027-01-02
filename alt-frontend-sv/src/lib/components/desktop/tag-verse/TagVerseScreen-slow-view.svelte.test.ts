import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../../../routes/layout.css";
import { TagCloud } from "#lib/tag-verse/tag-cloud.svelte.js";

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	fetchTagCloud: vi.fn().mockResolvedValue({
		tags: [
			{
				tagName: "svelte",
				articleCount: 1,
				positionX: 0,
				positionY: 0,
				positionZ: 0,
				clusterId: 0,
			},
		],
		edges: [],
	}),
	fetchArticlesByTag: vi.fn().mockResolvedValue({
		articles: [],
		nextCursor: null,
		hasMore: false,
	}),
	searchRecapsByTag: vi.fn().mockResolvedValue([]),
}));
vi.mock("#lib/utils/gpuCapability.js", () => ({
	isWebGL2Available: () => true,
}));
// The 3D view is large, and the tags can be here long before it.
vi.mock("./TagVerseScene.svelte", () => new Promise(() => {}));

import TagVerseScreen from "./TagVerseScreen.svelte";

describe("TagVerseScreen before the 3D view is here", () => {
	it("says so instead of inviting the reader to orbit an empty space", async () => {
		await page.viewport(1280, 800);
		await render(TagVerseScreen);

		await expect
			.element(page.getByText("Loading the 3D view…"))
			.toBeInTheDocument();
		expect(page.getByText(/Drag to orbit/).elements()).toHaveLength(0);
	});

	it("hands the focus to the heading when a panel nobody opened is closed", async () => {
		await page.viewport(1280, 800);
		const cloud = new TagCloud();
		cloud.selectedTag = "svelte";
		await render(TagVerseScreen, { props: { cloud } });
		await page.getByRole("button", { name: "Close" }).click();

		await expect
			.element(page.getByRole("heading", { level: 1, name: "Tag Verse" }))
			.toHaveFocus();
	});
});
