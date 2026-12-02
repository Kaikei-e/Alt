import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { assertDefined } from "#lib/test-utils/assert.js";
import { MOCK_REPORT_SUMMARIES } from "./acolyte-fixtures";
import MobileAcolyteReportCard from "./MobileAcolyteReportCard.svelte";

describe("MobileAcolyteReportCard", () => {
	const succeededReport = assertDefined(MOCK_REPORT_SUMMARIES[0]); // succeeded
	const runningReport = assertDefined(MOCK_REPORT_SUMMARIES[1]); // running
	const failedReport = assertDefined(MOCK_REPORT_SUMMARIES[2]); // failed
	const draftReport = assertDefined(MOCK_REPORT_SUMMARIES[3]); // draft

	it("renders report title", async () => {
		await render(MobileAcolyteReportCard, {
			props: {
				report: succeededReport,
				onClick: vi.fn(),
			},
		});

		await expect
			.element(page.getByText("AI Semiconductor Supply Chain Analysis"))
			.toBeInTheDocument();
	});

	it("renders report type in uppercase", async () => {
		await render(MobileAcolyteReportCard, {
			props: {
				report: succeededReport,
				onClick: vi.fn(),
			},
		});

		await expect.element(page.getByText("weekly briefing")).toBeInTheDocument();
	});

	it("renders version badge", async () => {
		await render(MobileAcolyteReportCard, {
			props: {
				report: succeededReport,
				onClick: vi.fn(),
			},
		});

		await expect.element(page.getByText("v2")).toBeInTheDocument();
	});

	it("renders status label for succeeded", async () => {
		await render(MobileAcolyteReportCard, {
			props: {
				report: succeededReport,
				onClick: vi.fn(),
			},
		});

		await expect.element(page.getByText("Complete")).toBeInTheDocument();
	});

	it("renders status label for running", async () => {
		await render(MobileAcolyteReportCard, {
			props: {
				report: runningReport,
				onClick: vi.fn(),
			},
		});

		await expect.element(page.getByText("Running")).toBeInTheDocument();
	});

	it("renders status label for failed", async () => {
		await render(MobileAcolyteReportCard, {
			props: {
				report: failedReport,
				onClick: vi.fn(),
			},
		});

		await expect.element(page.getByText("Failed")).toBeInTheDocument();
	});

	it("renders status label for draft", async () => {
		await render(MobileAcolyteReportCard, {
			props: {
				report: draftReport,
				onClick: vi.fn(),
			},
		});

		await expect.element(page.getByText("Draft")).toBeInTheDocument();
	});

	it("has data-testid attribute", async () => {
		await render(MobileAcolyteReportCard, {
			props: {
				report: succeededReport,
				onClick: vi.fn(),
			},
		});

		await expect
			.element(page.getByTestId("report-card-rpt-001"))
			.toBeInTheDocument();
	});

	it("calls onClick when card is tapped", async () => {
		const onClick = vi.fn();
		await render(MobileAcolyteReportCard, {
			props: {
				report: succeededReport,
				onClick,
			},
		});

		await page.getByTestId("report-card-rpt-001").click();
		expect(onClick).toHaveBeenCalledWith("rpt-001");
	});

	it("does not render a run button", async () => {
		await render(MobileAcolyteReportCard, {
			props: {
				report: succeededReport,
				onClick: vi.fn(),
			},
		});

		const btn = page.getByRole("button", { name: /generate/i });
		await expect.element(btn).not.toBeInTheDocument();
	});

	it("applies status stripe color class", async () => {
		await render(MobileAcolyteReportCard, {
			props: {
				report: succeededReport,
				onClick: vi.fn(),
			},
		});

		const stripe = page.getByTestId("status-stripe-rpt-001");
		await expect.element(stripe).toBeInTheDocument();
		await expect.element(stripe).toHaveAttribute("data-status", "succeeded");
	});
});
