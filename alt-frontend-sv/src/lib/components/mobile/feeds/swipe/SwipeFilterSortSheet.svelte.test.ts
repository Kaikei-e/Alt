/** The filter sheet of Swipe: one source at a time can be hidden from the pile. */

import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

import SwipeFilterSortSheet from "./SwipeFilterSortSheet.svelte";

// The sheet takes a history entry, and there is no router here.
vi.mock("$app/navigation", () => ({ goto: vi.fn(async () => {}) }));
vi.mock("$app/state", () => ({
	page: { state: {}, url: new URL("http://localhost/feeds/swipe") },
}));

const props = {
	open: true,
	sources: [
		{ id: "a", url: "https://alpha.example/feed", title: "Alpha" },
		{ id: "b", url: "https://beta.example/feed", title: "Beta" },
		{ id: "c", url: "https://beta.example/other", title: "Beta too" },
	].map((s) => ({ ...s, isSubscribed: true, createdAt: "" })),
	excludedFeedLinkIds: [] as string[],
	onExclude: () => {},
	onClearExclusion: () => {},
};

describe("SwipeFilterSortSheet", () => {
	it("is named Filter and closes with the shared button", async () => {
		await render(SwipeFilterSortSheet, { ...props });

		await expect
			.element(page.getByRole("dialog", { name: "Filter" }))
			.toBeVisible();
		await page.getByRole("button", { name: "Close" }).click();
		await expect
			.element(page.getByRole("dialog", { name: "Filter" }))
			.not.toBeInTheDocument();
	});

	it("lists each source with its number of feeds and hides the one tapped", async () => {
		const onExclude = vi.fn();
		await render(SwipeFilterSortSheet, { ...props, onExclude });

		await expect.element(page.getByText("2 feeds")).toBeVisible();
		await page.getByRole("button", { name: /beta\.example/ }).click();
		expect(onExclude).toHaveBeenCalledWith(["b", "c"]);
	});

	it("marks the hidden source in words and brings it back on a second tap", async () => {
		const onClearExclusion = vi.fn();
		await render(SwipeFilterSortSheet, {
			...props,
			excludedFeedLinkIds: ["a"],
			onClearExclusion,
		});

		const hidden = page.getByTestId("exclude-chip-active");
		await expect.element(hidden).toHaveAttribute("aria-pressed", "true");
		expect(hidden.element().textContent).toContain("Hidden");
		await hidden.click();
		expect(onClearExclusion).toHaveBeenCalledOnce();
	});
});
