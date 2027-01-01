import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../../../routes/layout.css";

const { fetchTagCloud } = vi.hoisted(() => ({ fetchTagCloud: vi.fn() }));

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	fetchTagCloud,
}));

import TagList from "./TagList.svelte";

const item = (tagName: string, articleCount: number, clusterId: number) => ({
	tagName,
	articleCount,
	clusterId,
	positionX: 0,
	positionY: 0,
	positionZ: 0,
});

const TAGS = [
	item("wasm", 24, 1),
	item("postgres", 31, 2),
	item("kernel", 17, 1),
	item("loose ends", 1, 0),
	item("C# & .NET", 2, 0),
];

describe("TagList", () => {
	beforeEach(async () => {
		fetchTagCloud.mockReset().mockResolvedValue({ tags: TAGS, edges: [] });
		await page.viewport(390, 844);
	});

	const headings = () =>
		page
			.getByRole("heading", { level: 2 })
			.elements()
			.map((el) => el.textContent);

	it("groups the tags by topic and leads each to its articles", async () => {
		await render(TagList);

		await expect
			.element(page.getByRole("heading", { level: 1, name: "Tag Verse" }))
			.toBeVisible();
		await expect.element(page.getByText("5 tags")).toBeVisible();
		await expect
			.element(page.getByRole("link", { name: "C# & .NET, 2 articles" }))
			.toHaveAttribute("href", "/articles/by-tag?tag=C%23%20%26%20.NET");
		expect(headings()).toEqual(["wasm · kernel", "postgres", "Other tags"]);
		expect(
			page
				.getByRole("link", { name: "wasm, 24 articles" })
				.element()
				.getBoundingClientRect().height,
		).toBeGreaterThanOrEqual(44);
	});

	it("narrows the list to the tags whose names match", async () => {
		await render(TagList);
		await page.getByLabelText("Find a tag").fill("ker");

		await expect
			.element(page.getByRole("link", { name: "kernel, 17 articles" }))
			.toBeVisible();
		expect(headings()).toEqual(["wasm · kernel"]);

		await page.getByLabelText("Find a tag").fill("zzz");
		await expect.element(page.getByText("No matching tags.")).toBeVisible();
	});

	it("does not call a capped list all of the tags", async () => {
		fetchTagCloud.mockResolvedValue({
			tags: Array.from({ length: 300 }, (_, n) => item(`tag ${n}`, 1, 0)),
			edges: [],
		});
		await render(TagList);

		await expect
			.element(page.getByText("The 300 most used tags"))
			.toBeVisible();
	});

	it("says so when the tags cannot be loaded, and loads them again", async () => {
		fetchTagCloud.mockRejectedValueOnce(new Error("upstream"));
		await render(TagList);

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Could not load tags.");
		await page.getByRole("button", { name: "Retry" }).click();
		await expect
			.element(page.getByRole("link", { name: "wasm, 24 articles" }))
			.toBeVisible();
	});

	it("says when there are no tags yet", async () => {
		fetchTagCloud.mockResolvedValue({ tags: [], edges: [] });
		await render(TagList);

		await expect.element(page.getByText("No tags yet.")).toBeVisible();
	});
});
