import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { RecapSectionData } from "#lib/connect/global_search.js";
import RecapSearchSection from "./RecapSearchSection.svelte";

vi.mock("$app/navigation", () => ({
	goto: vi.fn(async () => {}),
}));

const sectionFixture: RecapSectionData = {
	hits: [
		{
			id: "recap-1",
			jobId: "job-1",
			executedAt: "2020-04-07T00:00:00Z",
			windowDays: 7,
			genre: "software_dev",
			summary: "Transformer inference efficiency and quantization advances.",
			topTerms: ["quantization", "inference", "gpu", "a", "b", "sixth"],
			tags: ["ai", "ml"],
		},
	],
	estimatedTotal: 5,
	hasMore: true,
};

const show = (section: RecapSectionData, query = "quantization") =>
	render(RecapSearchSection, { props: { section, query } });

describe("RecapSearchSection", () => {
	it("heads a recap by its genre, with its window, date, terms and summary", async () => {
		await show(sectionFixture);

		await expect
			.element(page.getByRole("heading", { name: "Recaps" }))
			.toBeInTheDocument();
		const row = document.querySelector("[data-role='recap-hit']");
		const text = row?.textContent ?? "";
		expect(text).toContain("Software dev");
		expect(text).not.toContain("software_dev");
		expect(text).toContain("7-Day Recap");
		expect(text).toContain("Apr 7, 2020");
		expect(text).toContain("quantization, inference, gpu, a, b");
		expect(text).not.toContain("sixth");
		expect(text).toContain("Transformer inference efficiency");
	});

	it("links the whole count to the recap search", async () => {
		await show(sectionFixture, "distributed systems");

		await expect
			.element(page.getByRole("link", { name: "All 5 recaps" }))
			.toHaveAttribute("href", "/recap?q=distributed%20systems");
	});

	it("opens the recap over the results", async () => {
		await show(sectionFixture);

		await page.getByRole("button", { name: /Software dev/ }).click();

		await expect.element(page.getByRole("dialog")).toBeInTheDocument();
	});

	it("says so when no recap matches", async () => {
		await show({ hits: [], estimatedTotal: 0, hasMore: false });

		await expect
			.element(page.getByText("No matching recaps."))
			.toBeInTheDocument();
	});
});
