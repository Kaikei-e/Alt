import { describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { assertDefined } from "#lib/test-utils/assert.js";
import { MOCK_REPORT_SUMMARIES } from "./acolyte-fixtures";
import MobileAcolyteList from "./MobileAcolyteList.svelte";

describe("MobileAcolyteList", () => {
	it("renders masthead with title Acolyte", async () => {
		await render(MobileAcolyteList, {
			props: {
				reports: MOCK_REPORT_SUMMARIES,
				loading: false,
				error: null,
				onRetry: () => {},
			},
		});

		await expect.element(page.getByText("Acolyte")).toBeInTheDocument();
	});

	it("renders report count", async () => {
		await render(MobileAcolyteList, {
			props: {
				reports: MOCK_REPORT_SUMMARIES,
				loading: false,
				error: null,
				onRetry: () => {},
			},
		});

		await expect.element(page.getByText(/4 reports/)).toBeInTheDocument();
	});

	it("renders all report cards", async () => {
		await render(MobileAcolyteList, {
			props: {
				reports: MOCK_REPORT_SUMMARIES,
				loading: false,
				error: null,
				onRetry: () => {},
			},
		});

		await expect
			.element(page.getByTestId("report-card-rpt-001"))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("report-card-rpt-002"))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("report-card-rpt-003"))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("report-card-rpt-004"))
			.toBeInTheDocument();
	});

	it("renders New Report link", async () => {
		await render(MobileAcolyteList, {
			props: {
				reports: MOCK_REPORT_SUMMARIES,
				loading: false,
				error: null,
				onRetry: () => {},
			},
		});

		const link = page.getByRole("link", { name: /new report/i });
		await expect.element(link).toBeInTheDocument();
		await expect.element(link).toHaveAttribute("href", "/acolyte/new");
	});

	it("shows loading state", async () => {
		await render(MobileAcolyteList, {
			props: {
				reports: [],
				loading: true,
				error: null,
				onRetry: () => {},
			},
		});

		await expect
			.element(page.getByText(/retrieving reports/i))
			.toBeInTheDocument();
	});

	it("shows empty state when no reports", async () => {
		await render(MobileAcolyteList, {
			props: {
				reports: [],
				loading: false,
				error: null,
				onRetry: () => {},
			},
		});

		await expect
			.element(page.getByText(/no reports have been composed/i))
			.toBeInTheDocument();
	});

	it("shows error message", async () => {
		await render(MobileAcolyteList, {
			props: {
				reports: [],
				loading: false,
				error: "Network failure",
				onRetry: () => {},
			},
		});

		await expect.element(page.getByText("Network failure")).toBeInTheDocument();
	});

	it("renders singular report count for 1 report", async () => {
		await render(MobileAcolyteList, {
			props: {
				reports: [assertDefined(MOCK_REPORT_SUMMARIES[0])],
				loading: false,
				error: null,
				onRetry: () => {},
			},
		});

		await expect.element(page.getByText(/1 report$/)).toBeInTheDocument();
	});
});
