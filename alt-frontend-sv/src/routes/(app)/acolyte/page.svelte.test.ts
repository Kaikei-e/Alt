import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { MOCK_REPORT_SUMMARIES } from "#lib/components/mobile/acolyte/acolyte-fixtures.js";

const { pageState } = vi.hoisted(() => {
	const value: { url: URL } = {
		url: new URL("http://localhost/acolyte"),
	};
	return {
		pageState: {
			get url() {
				return value.url;
			},
			set url(next: URL) {
				value.url = next;
			},
		},
	};
});

vi.mock("$app/state", () => ({ page: pageState }));

const { listReportsMock } = vi.hoisted(() => ({
	listReportsMock: vi.fn(),
}));

vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

vi.mock("#lib/connect/acolyte.js", () => ({
	listReports: listReportsMock,
}));

import Page from "./+page.svelte";

describe("/acolyte", () => {
	beforeEach(async () => {
		await page.viewport(1280, 800);
		pageState.url = new URL("http://localhost/acolyte");
		listReportsMock.mockReset();
		listReportsMock.mockResolvedValue({
			reports: MOCK_REPORT_SUMMARIES,
			hasMore: false,
		});
	});

	for (const width of [1280, 393]) {
		it(`lists every report as a link, title first, with no run button, at ${width}px`, async () => {
			await page.viewport(width, 800);
			const { container } = await render(Page);

			await expect
				.element(page.getByTestId("report-card-rpt-001"))
				.toHaveAttribute("href", "/acolyte/reports/rpt-001");
			const cards = container.querySelectorAll(".report-card");
			expect(cards.length).toBe(MOCK_REPORT_SUMMARIES.length);
			expect(cards[0]?.textContent).toMatch(
				/AI Semiconductor Supply Chain Analysis.*Weekly Briefing · Edition 2 · Apr 7/s,
			);
			expect(cards[3]?.textContent).toContain(
				"Custom · No edition yet · Apr 1",
			);
			for (const el of container.querySelectorAll("button, a")) {
				const label = `${el.textContent} ${el.getAttribute("aria-label") ?? ""}`;
				expect(label.toLowerCase()).not.toMatch(
					/\b(play|run|start run|generate)\b/,
				);
			}
		});
	}

	it("says something on the right only while a report is being made or has failed", async () => {
		const { container } = await render(Page);
		await expect.element(page.getByTestId("report-card-rpt-001")).toBeVisible();

		expect(
			[...container.querySelectorAll(".report-card")].map(
				(card) => card.querySelector(".a-status")?.textContent?.trim() ?? "",
			),
		).toEqual(["", "Writing…", "Failed", ""]);
	});

	it("is named like the menu entry, links to New report and counts the reports", async () => {
		await render(Page);

		await expect
			.element(page.getByRole("heading", { level: 1, name: "Acolyte Reports" }))
			.toBeVisible();
		await expect
			.element(page.getByRole("link", { name: "New report" }))
			.toHaveAttribute("href", "/acolyte/new");
		await expect.element(page.getByText("4 reports")).toBeVisible();
	});

	it("does not claim to have counted them all when there are more", async () => {
		listReportsMock.mockResolvedValue({
			reports: MOCK_REPORT_SUMMARIES,
			hasMore: true,
		});
		await render(Page);

		await expect.element(page.getByText("The 4 newest reports")).toBeVisible();
	});

	it("says that it is loading", async () => {
		listReportsMock.mockReturnValue(new Promise(() => {}));
		await render(Page);

		await expect.element(page.getByText("Loading your reports…")).toBeVisible();
	});

	it("renders ?deleted= confirmation banner and allows dismissing it", async () => {
		pageState.url = new URL(
			"http://localhost/acolyte?deleted=Q2+Market+Outlook",
		);
		await render(Page);

		const banner = page.getByTestId("deleted-notice");
		await expect.element(banner).toMatchTextContent("Q2 Market Outlook");
		await expect.element(banner).toHaveAttribute("role", "status");

		await page.getByRole("button", { name: "Dismiss" }).click();
		await expect.element(banner).not.toBeInTheDocument();
	});
});

describe("/acolyte when the reports cannot be read", () => {
	for (const width of [1280, 393]) {
		it(`says so instead of claiming there are none, and can retry, at ${width}px`, async () => {
			await page.viewport(width, 800);
			pageState.url = new URL("http://localhost/acolyte");
			listReportsMock
				.mockReset()
				.mockRejectedValueOnce(new Error("Bad Gateway"))
				.mockResolvedValue({ reports: MOCK_REPORT_SUMMARIES });
			await render(Page);

			await expect
				.element(page.getByRole("alert"))
				.toMatchTextContent("Could not load reports.");
			await expect
				.element(page.getByRole("alert"))
				.toMatchTextContent("Bad Gateway");
			expect(
				page.getByText(/No reports yet|0 reports/).elements(),
			).toHaveLength(0);

			await page.getByRole("button", { name: "Retry" }).click();
			await expect
				.element(page.getByText("AI Semiconductor Supply Chain Analysis"))
				.toBeVisible();
			expect(page.getByRole("alert").elements()).toHaveLength(0);
		});
	}

	it("still says there are none when the list is empty", async () => {
		await page.viewport(1280, 800);
		listReportsMock.mockReset().mockResolvedValue({ reports: [] });
		await render(Page);

		await expect.element(page.getByText("No reports yet.")).toBeVisible();
		expect(page.getByRole("alert").elements()).toHaveLength(0);
	});
});
