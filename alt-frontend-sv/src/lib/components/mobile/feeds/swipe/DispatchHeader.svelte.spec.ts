/** The head of Swipe: its name, the way out, the filter and what has been done. */

import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

import DispatchHeader from "./DispatchHeader.svelte";

const baseProps = {
	readToday: 0,
	swiped: 0,
	onOpenFilter: () => {},
	filterActive: false,
};

describe("DispatchHeader", () => {
	it("is named Swipe, the word on the tab that leads here", async () => {
		await render(DispatchHeader, { ...baseProps });
		await expect
			.element(page.getByRole("heading", { level: 1, name: "Swipe" }))
			.toBeVisible();
	});

	it("shows no count it does not have", async () => {
		await render(DispatchHeader, { ...baseProps });
		await expect
			.element(page.getByTestId("swipe-read-today"))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByTestId("dispatch-counter"))
			.not.toBeInTheDocument();
	});

	it("shows what was read today and what this visit swiped", async () => {
		await render(DispatchHeader, {
			...baseProps,
			readToday: 1200,
			swiped: 14,
		});
		await expect
			.element(page.getByTestId("swipe-read-today"))
			.toHaveTextContent("1,200 read today");
		await expect
			.element(page.getByTestId("dispatch-counter"))
			.toHaveTextContent("14 swiped");
	});

	it("exits to the Today page", async () => {
		await render(DispatchHeader, { ...baseProps });
		const back = page.getByTestId("dispatch-back");
		await expect.element(back).toHaveAttribute("href", "/today");
		await expect.element(back).toHaveAttribute("aria-label", "Back to Today");
		await expect.element(back).toHaveTextContent("Today");
	});

	it("opens the filter sheet from the header trigger", async () => {
		const onOpenFilter = vi.fn();
		await render(DispatchHeader, { ...baseProps, onOpenFilter });
		await page.getByTestId("swipe-filter-trigger").click();
		expect(onOpenFilter).toHaveBeenCalledOnce();
	});

	it("says in words that a filter is on", async () => {
		await render(DispatchHeader, { ...baseProps, filterActive: true });
		await expect
			.element(page.getByTestId("filter-active-badge"))
			.toHaveTextContent("(on)");
	});
});
