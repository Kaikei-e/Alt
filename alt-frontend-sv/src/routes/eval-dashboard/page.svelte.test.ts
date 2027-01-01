import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { getMetrics, getOverview } from "#lib/api/client/dashboard.js";
import Page from "./+page.svelte";
import "../layout.css";

vi.mock("#lib/api/client/dashboard.js", { spy: true });

describe("Recap Evaluation page", () => {
	beforeEach(async () => {
		vi.mocked(getOverview).mockReset();
		vi.mocked(getOverview).mockResolvedValue([]);
		vi.mocked(getMetrics).mockReset();
		vi.mocked(getMetrics).mockResolvedValue([]);
		await page.viewport(390, 844);
	});

	it("is named once and offers the eight sections in one menu", async () => {
		await render(Page);

		await expect
			.element(
				page.getByRole("heading", { level: 1, name: "Recap Evaluation" }),
			)
			.toBeVisible();
		expect(document.title).toBe("Recap Evaluation - Alt");
		await expect.poll(() => page.getByRole("option").elements().length).toBe(8);

		await page.getByRole("combobox", { name: "Section" }).selectOptions("1");

		await expect
			.element(page.getByRole("heading", { name: "Classification metrics" }))
			.toBeVisible();
		await expect.element(page.getByRole("main")).toBeVisible();
	});

	it("asks again for the chosen time window", async () => {
		await render(Page);

		await page.getByRole("button", { name: "24 h" }).click();

		await expect
			.poll(() => vi.mocked(getOverview).mock.lastCall)
			.toEqual([86400, 200]);
		await expect
			.element(page.getByRole("button", { name: "24 h" }))
			.toHaveAttribute("aria-pressed", "true");
	});

	it("offers no time window where it changes nothing", async () => {
		await render(Page);

		await page.getByRole("combobox", { name: "Section" }).selectOptions("4");

		await expect
			.element(page.getByRole("group", { name: "Time window" }))
			.not.toBeInTheDocument();
	});
});
