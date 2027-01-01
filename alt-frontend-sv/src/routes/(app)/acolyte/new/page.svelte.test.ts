import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

const { createReport, startReportRun, goto } = vi.hoisted(() => ({
	createReport: vi.fn(),
	startReportRun: vi.fn(),
	goto: vi.fn(),
}));

vi.mock("#lib/connect/acolyte.js", () => ({ createReport, startReportRun }));
vi.mock("$app/navigation", () => ({ goto }));
vi.mock("$app/state", () => ({ page: { data: {} } }));

import Page from "./+page.svelte";

const PORTRAIT = { width: 820, height: 1180 };
const LANDSCAPE = { width: 1180, height: 820 };

const title = () => page.getByLabelText("Title", { exact: true });
const topic = () =>
	page.getByLabelText("What should it cover?", { exact: true });
const techReview = () => page.getByRole("radio", { name: /Technology Review/ });

async function turnTo(size: { width: number; height: number }) {
	await page.viewport(size.width, size.height);
	await new Promise((resolve) => setTimeout(resolve, 100));
}

describe("/acolyte/new", () => {
	beforeEach(async () => {
		vi.clearAllMocks();
		createReport.mockResolvedValue({ reportId: "report-1" });
		startReportRun.mockResolvedValue({ runId: "run-1" });
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
	});

	it("keeps the report being written when the phone is turned, both ways", async () => {
		await render(Page);
		await title().fill("Chips");
		await topic().fill("Semiconductor supply chain");
		await page.getByText("Technology Review").click();

		await turnTo(LANDSCAPE);
		await expect.element(title()).toHaveValue("Chips");
		await expect.element(topic()).toHaveValue("Semiconductor supply chain");
		await expect.element(techReview()).toBeChecked();
		await topic().fill("Semiconductor supply chain in 2026");

		await turnTo(PORTRAIT);
		await expect.element(title()).toHaveValue("Chips");
		await expect
			.element(topic())
			.toHaveValue("Semiconductor supply chain in 2026");
		await expect.element(techReview()).toBeChecked();
	});

	it.each([
		["a phone", PORTRAIT],
		["a wide screen", LANDSCAPE],
	])(
		"gives the unsent report back on %s, and forgets it once it is sent",
		async (_name, size) => {
			await page.viewport(size.width, size.height);
			const first = await render(Page);
			await title().fill("Chips");
			await topic().fill("Semiconductor supply chain");
			await expect.element(topic()).toHaveValue("Semiconductor supply chain");
			await first.unmount();

			const second = await render(Page);
			await expect.element(title()).toHaveValue("Chips");
			await page.getByRole("button", { name: "Create report" }).click();
			await expect.poll(() => goto.mock.calls.length).toBe(1);
			expect(createReport).toHaveBeenCalledWith("Chips", "weekly_briefing", {
				topic: "Semiconductor supply chain",
			});
			await second.unmount();

			await render(Page);
			await expect.element(title()).toHaveValue("");
			await expect.element(topic()).toHaveValue("");
		},
	);

	it("is one form under a way back, with the four types", async () => {
		await render(Page);

		await expect
			.element(page.getByRole("heading", { level: 1, name: "New report" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Acolyte Reports" }))
			.toHaveAttribute("href", "/acolyte");
		await expect
			.element(page.getByRole("link", { name: "Cancel" }))
			.toHaveAttribute("href", "/acolyte");
		expect(
			page
				.getByRole("radio")
				.elements()
				.map((e) => (e as HTMLInputElement).value),
		).toEqual(["weekly_briefing", "market_analysis", "tech_review", "custom"]);
		expect(document.title).toBe("New report - Alt");
	});

	it("says under the title that it is missing, and sends nothing", async () => {
		await render(Page);

		await page.getByRole("button", { name: "Create report" }).click();

		await expect.element(title()).toHaveFocus();
		await expect
			.element(title())
			.toHaveAccessibleDescription(
				expect.stringContaining("Give the report a title."),
			);
		expect(createReport).not.toHaveBeenCalled();
	});

	it("says the report was not created and keeps what was written", async () => {
		createReport.mockRejectedValue(new Error("[internal] boom"));
		await render(Page);
		await title().fill("Chips");

		await page.getByRole("button", { name: "Create report" }).click();

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent(
				"Could not create the report. What you wrote is still here.",
			);
		await expect.element(title()).toHaveValue("Chips");
		expect(goto).not.toHaveBeenCalled();
	});
});
