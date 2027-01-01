import { beforeEach, describe, expect, it, vi } from "vitest";
import { page, userEvent } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import {
	MOCK_REPORT,
	MOCK_SECTIONS,
	MOCK_VERSIONS,
} from "#lib/components/mobile/acolyte/acolyte-fixtures.js";

const rpc = vi.hoisted(() => ({
	getReport: vi.fn(),
	listReportVersions: vi.fn(),
	rerunSection: vi.fn(),
	deleteReport: vi.fn(),
	startReportRun: vi.fn(),
	getRunStatus: vi.fn(),
}));

vi.mock("#lib/connect/acolyte.js", async (importOriginal) => ({
	...(await importOriginal<typeof import("#lib/connect/acolyte.js")>()),
	...rpc,
}));

vi.mock("$app/navigation", () => ({ goto: vi.fn() }));
vi.mock("$app/state", () => ({
	page: {
		data: {},
		state: {},
		params: { id: "rpt-001" },
		url: new URL("http://localhost/acolyte/reports/rpt-001"),
	},
}));

import { AcolyteRpcError } from "#lib/connect/acolyte.js";
import Page from "./+page.svelte";
import "../../../../layout.css";

const ARTICLE_ID = "01938e82-7c00-7a7b-9b10-200000000001";
const QUOTE = "Line three doubled its output in the spring.";

function reportWithCitation(citation: Record<string, unknown>) {
	return {
		report: MOCK_REPORT,
		sections: [
			{
				...MOCK_SECTIONS[0],
				body: "Output doubled [S1].",
				citationsJson: JSON.stringify([
					{ claim_id: "overview-1", quote: QUOTE, ...citation },
				]),
			},
		],
	};
}

describe.each([
	{ width: 1280, height: 800 },
	{ width: 393, height: 851 },
])("/acolyte/reports/[id] at $width px", ({ width, height }) => {
	beforeEach(async () => {
		vi.clearAllMocks();
		await page.viewport(width, height);
		rpc.listReportVersions.mockResolvedValue({ versions: [] });
		rpc.getReport.mockResolvedValue({
			report: MOCK_REPORT,
			sections: MOCK_SECTIONS,
		});
	});

	const source = () => page.getByRole("listitem").filter({ hasText: QUOTE });

	it("opens a cited article in Alt and its original page apart", async () => {
		rpc.getReport.mockResolvedValue(
			reportWithCitation({
				source_type: "article",
				source_id: ARTICLE_ID,
				short_id: "S1",
				title: "Factory output report",
				url: "https://factory.example/output",
				published_at: "2026-12-03T00:00:00Z",
			}),
		);
		await render(Page);

		await expect
			.element(source().getByText("1", { exact: true }))
			.toBeVisible();
		await expect.element(source().getByText(/Dec 3, 2026/)).toBeVisible();
		await expect
			.element(source().getByRole("link", { name: "Factory output report" }))
			.toHaveAttribute("href", `/articles/${ARTICLE_ID}`);
		const original = source().getByRole("link", { name: /original/i });
		await expect
			.element(original)
			.toHaveAttribute("href", "https://factory.example/output");
		await expect.element(original).toHaveAttribute("target", "_blank");
		await expect
			.element(original)
			.toHaveAttribute("rel", "noopener noreferrer");
	});

	it("opens the article of a report written before titles were stored", async () => {
		rpc.getReport.mockResolvedValue(
			reportWithCitation({ source_type: "article", source_id: ARTICLE_ID }),
		);
		await render(Page);

		await expect
			.element(source().getByRole("link", { name: "Open article" }))
			.toHaveAttribute("href", `/articles/${ARTICLE_ID}`);
		expect(source().getByRole("link").elements()).toHaveLength(1);
	});

	it.each([
		{
			name: "a source that is not an article",
			citation: { source_type: "memo", source_id: ARTICLE_ID },
		},
		{
			name: "an article without a usable id",
			citation: { source_type: "article", source_id: "../settings" },
		},
		{
			name: "a script in place of a link",
			citation: {
				source_type: "memo",
				source_id: "m-1",
				url: "javascript:alert(1)",
			},
		},
	])("does not link $name", async ({ citation }) => {
		rpc.getReport.mockResolvedValue(reportWithCitation(citation));
		await render(Page);

		await expect
			.element(
				source().getByText(`${citation.source_type}:${citation.source_id}`),
			)
			.toBeVisible();
		expect(source().getByRole("link").elements()).toHaveLength(0);
	});

	it("rewrites a section once however often Rerun is pressed", async () => {
		let finish: (value: { runId: string }) => void = () => {};
		rpc.rerunSection.mockReturnValue(
			new Promise((resolve) => {
				finish = resolve;
			}),
		);
		await render(Page);
		const rerun = page.getByRole("button", { name: /rerun/i });
		await expect.element(rerun).toBeEnabled();

		const button = rerun.element() as HTMLButtonElement;
		button.click();
		button.click();

		expect(rpc.rerunSection).toHaveBeenCalledTimes(1);
		await expect.element(rerun).toBeDisabled();
		await expect.element(page.getByText("Rerunning…")).toBeVisible();

		finish({ runId: "" });
		await expect.element(rerun).toBeEnabled();
		expect(rpc.getReport).toHaveBeenCalledTimes(2);
	});

	const failure = () => page.getByTestId("report-failure");

	it("drops the failure of the last rerun when the next one starts", async () => {
		rpc.rerunSection.mockRejectedValueOnce(new Error("The writer is busy."));
		await render(Page);
		const rerun = page.getByRole("button", { name: /rerun/i });
		await rerun.click();
		await expect
			.element(failure())
			.toMatchTextContent("Could not rerun this section.");
		// The server's words wait inside Details.
		await page.getByText("Details").click();
		await expect.element(page.getByText("The writer is busy.")).toBeVisible();

		rpc.rerunSection.mockResolvedValue({ runId: "" });
		await rerun.click();
		await expect.element(rerun).toBeEnabled();
		await expect.element(failure()).not.toBeInTheDocument();
	});

	const askDelete = () =>
		page.getByRole("button", { name: "Delete", exact: true }).click();

	it("does not send the reader looking for a cancel that is not there", async () => {
		rpc.deleteReport.mockRejectedValue(
			new AcolyteRpcError("failed_precondition", "active run"),
		);
		await render(Page);
		await askDelete();
		await page.getByRole("button", { name: "Delete report" }).click();

		await expect
			.element(page.getByText(/generation is in progress/i))
			.toBeVisible();
		await expect.element(page.getByText(/or cancel/i)).not.toBeInTheDocument();
		await expect
			.element(page.getByRole("button", { name: "Delete", exact: true }))
			.toHaveFocus();
	});

	it("says what a delete takes, and gives the button back on Keep it", async () => {
		await render(Page);
		await askDelete();

		await expect
			.element(page.getByText("All 2 editions will be gone for good."))
			.toBeVisible();
		await page.getByRole("button", { name: "Keep it" }).click();
		await expect
			.element(page.getByRole("button", { name: "Delete", exact: true }))
			.toHaveFocus();
		expect(rpc.deleteReport).not.toHaveBeenCalled();
	});

	it("heads the report with its type, date and edition, and a way back", async () => {
		await render(Page);

		await expect
			.element(page.getByRole("heading", { level: 1 }))
			.toHaveTextContent(MOCK_REPORT.title);
		await expect
			.element(page.getByText("Weekly briefing · Apr 7, 2026"))
			.toBeVisible();
		await expect
			.element(page.getByText("Edition 2", { exact: true }))
			.toBeVisible();
		await expect
			.element(page.getByRole("link", { name: "Acolyte Reports" }))
			.toHaveAttribute("href", "/acolyte");
	});

	it("moves between sections with one control, chosen by the width", async () => {
		await render(Page);
		const heading = page.getByRole("heading", { level: 2 }).first();
		await expect.element(heading).toHaveTextContent("Overview");

		const picker = page.getByRole("combobox", { name: "Section" });
		const contents = page.getByRole("navigation", { name: "Sections" });
		if (width >= 1024) {
			await expect.element(picker).not.toBeInTheDocument();
			await contents.getByRole("button", { name: /Market trends/ }).click();
			await expect
				.element(contents.getByRole("button", { name: /Market trends/ }))
				.toHaveAttribute("aria-current", "true");
		} else {
			await expect.element(contents).not.toBeInTheDocument();
			await picker.selectOptions("market_trends");
			await expect.element(picker).toMatchTextContent(/Market trends, 2 of 3/);
		}
		await expect.element(heading).toHaveTextContent("Market trends");
	});

	it("shows the brief when asked", async () => {
		rpc.getReport.mockResolvedValue({
			report: { ...MOCK_REPORT, scope: { topic: "Chips", time_range: "7d" } },
			sections: MOCK_SECTIONS,
		});
		await render(Page);
		const brief = page.getByRole("button", { name: "Brief" });
		await expect.element(brief).toHaveAttribute("aria-expanded", "false");
		await brief.click();
		await expect.element(page.getByText("Chips")).toBeVisible();
		await expect.element(page.getByText("Time range")).toBeVisible();
	});

	it("opens the editions in a sheet", async () => {
		rpc.listReportVersions.mockResolvedValue({ versions: MOCK_VERSIONS });
		await render(Page);
		await page.getByRole("button", { name: /^History/ }).click();
		await expect.element(page.getByTestId("history-sheet")).toBeVisible();
	});

	it("says a report has nothing in it yet", async () => {
		rpc.getReport.mockResolvedValue({ report: MOCK_REPORT, sections: [] });
		await render(Page);
		await expect.element(page.getByText("No content yet.")).toBeVisible();
	});

	it("says what it is loading, and offers a retry when it cannot", async () => {
		rpc.getReport.mockRejectedValueOnce(new Error("unavailable"));
		await render(Page);

		await expect
			.element(page.getByText("Could not load this report."))
			.toBeVisible();
		await page.getByRole("button", { name: "Retry" }).click();
		await expect.element(page.getByRole("heading", { level: 1 })).toHaveFocus();
	});

	it("says which edition is being written, and keeps this one", async () => {
		rpc.startReportRun.mockResolvedValue({ runId: "run-1" });
		await render(Page);
		await page.getByRole("button", { name: /^Generate/ }).click();

		await expect
			.element(page.getByRole("status").filter({ hasText: "Writing" }))
			.toMatchTextContent("Writing edition 3…");
		await expect
			.element(
				page.getByText("Edition 2 stays here until the new one is ready."),
			)
			.toBeVisible();
		await expect
			.element(page.getByRole("button", { name: "Generating…" }))
			.toBeDisabled();
		await expect
			.element(page.getByRole("button", { name: "Delete", exact: true }))
			.toBeDisabled();
	});

	const generate = () =>
		page.getByRole("button", { name: /^Generate/ }).click();
	const writing = () =>
		page.getByRole("status").filter({ hasText: "Writing edition" });

	it("says the run may still be going when it cannot be checked, and watches again", {
		timeout: 20000,
	}, async () => {
		rpc.startReportRun.mockResolvedValue({ runId: "run-1" });
		rpc.getRunStatus.mockRejectedValueOnce(new Error("gateway timeout"));
		rpc.getRunStatus.mockResolvedValue({ run: { runStatus: "running" } });
		await render(Page);
		await generate();

		await expect
			.poll(() => failure().elements().length, { timeout: 8000 })
			.toBe(1);
		await expect
			.element(failure())
			.toMatchTextContent(
				"Could not check on the run. It may still be running.",
			);
		await failure().getByRole("button", { name: "Retry" }).click();
		await expect.element(writing()).toBeVisible();
		await expect.element(failure()).not.toBeInTheDocument();
	});

	it("keeps watching when an older check fails late, after Retry", {
		timeout: 30000,
	}, async () => {
		let failLate: (reason: Error) => void = () => {};
		rpc.startReportRun.mockResolvedValue({ runId: "run-1" });
		rpc.getRunStatus
			.mockReturnValueOnce(
				new Promise((_resolve, reject) => {
					failLate = reject;
				}),
			)
			.mockRejectedValueOnce(new Error("gateway timeout"))
			.mockResolvedValue({ run: { runStatus: "running" } });
		await render(Page);
		await generate();
		// The first check is still open when the second one fails.
		await expect
			.poll(() => failure().elements().length, { timeout: 12000 })
			.toBe(1);
		const retry = failure().getByRole("button", { name: "Retry" });
		(retry.element() as HTMLElement).focus();
		await userEvent.keyboard("{Enter}");
		await expect.element(page.getByRole("heading", { level: 1 })).toHaveFocus();

		failLate(new Error("late"));
		const checks = rpc.getRunStatus.mock.calls.length;
		await expect
			.poll(() => rpc.getRunStatus.mock.calls.length, { timeout: 8000 })
			.toBeGreaterThan(checks);
		await expect.element(writing()).toBeVisible();
		await expect.element(failure()).not.toBeInTheDocument();
	});

	it("says a run that is gone is gone", { timeout: 15000 }, async () => {
		rpc.startReportRun.mockResolvedValue({ runId: "run-1" });
		rpc.getRunStatus.mockRejectedValue(
			new AcolyteRpcError("not_found", "Run run-1 not found"),
		);
		await render(Page);
		await generate();

		await expect
			.poll(() => failure().elements().length, { timeout: 8000 })
			.toBe(1);
		await expect
			.element(failure())
			.toMatchTextContent("Could not follow the run: it is gone.");
		expect(failure().getByRole("button").elements()).toHaveLength(0);
	});

	it("does not guess why a generation was refused", async () => {
		rpc.startReportRun.mockRejectedValue(
			new AcolyteRpcError("failed_precondition", "cooldown after a failure"),
		);
		await render(Page);
		await generate();

		await expect
			.element(failure())
			.toMatchTextContent("Could not start a new edition.");
		await expect.element(failure()).not.toMatchTextContent(/already/);
		await page.getByText("Details").click();
		await expect
			.element(page.getByText("cooldown after a failure"))
			.toBeVisible();
	});

	it("does not call a report empty while its first edition is written", async () => {
		rpc.getReport.mockResolvedValue({
			report: { ...MOCK_REPORT, currentVersion: 0 },
			sections: [],
		});
		rpc.startReportRun.mockResolvedValue({ runId: "run-1" });
		await render(Page);
		await generate();

		await expect.element(writing()).toBeVisible();
		await expect
			.element(page.getByText("No content yet."))
			.not.toBeInTheDocument();
	});

	it("counts editions from the report, in the singular when there is one", async () => {
		rpc.getReport.mockResolvedValue({
			report: { ...MOCK_REPORT, currentVersion: 1 },
			sections: MOCK_SECTIONS,
		});
		await render(Page);
		await askDelete();
		await expect
			.element(page.getByText("Its one edition will be gone for good."))
			.toBeVisible();
	});

	it("names every edition on the history button, not only the listed ones", async () => {
		await page.viewport(1280, 800);
		rpc.listReportVersions.mockResolvedValue({ versions: MOCK_VERSIONS });
		rpc.getReport.mockResolvedValue({
			report: { ...MOCK_REPORT, currentVersion: 42 },
			sections: MOCK_SECTIONS,
		});
		await render(Page);
		await expect
			.element(page.getByRole("button", { name: "History, 42 editions" }))
			.toBeVisible();
	});

	it("still says there is a new edition after the notice is dismissed", {
		timeout: 15000,
	}, async () => {
		rpc.startReportRun.mockResolvedValue({ runId: "run-1" });
		rpc.getRunStatus.mockResolvedValue({ run: { runStatus: "succeeded" } });
		await render(Page);
		await generate();

		const notice = page.getByTestId("update-notice");
		await expect
			.poll(() => notice.elements().length, { timeout: 8000 })
			.toBe(1);
		await notice.getByRole("button", { name: "Dismiss" }).click();
		await expect.element(notice).not.toBeInTheDocument();
		await expect.element(page.getByText("Updated")).toBeVisible();
		await page.getByRole("button", { name: "Refresh" }).click();
		await expect.element(page.getByText("Updated")).not.toBeInTheDocument();
		expect(rpc.getReport).toHaveBeenCalledTimes(2);
	});

	it("keeps a long section name from breaking its version", async () => {
		await page.viewport(1280, 800);
		rpc.getReport.mockResolvedValue({
			report: MOCK_REPORT,
			sections: [
				{
					...MOCK_SECTIONS[0],
					sectionKey: "a_very_long_section_name_about_runtimes",
					currentVersion: 14,
				},
			],
		});
		await render(Page);
		const version = page
			.getByRole("navigation", { name: "Sections" })
			.getByText("v14");
		await expect.element(version).toBeVisible();
		const style = getComputedStyle(version.element());
		expect(version.element().getBoundingClientRect().height).toBeLessThan(
			Number.parseFloat(style.lineHeight) * 1.5,
		);
	});

	it("says why a run failed without losing the report", {
		timeout: 15000,
	}, async () => {
		rpc.startReportRun.mockResolvedValue({ runId: "run-1" });
		rpc.getRunStatus.mockResolvedValue({
			run: { runStatus: "failed", failureMessage: "model timed out" },
		});
		await render(Page);
		await page.getByRole("button", { name: /^Generate/ }).click();

		await expect
			.poll(() => failure().elements().length, { timeout: 8000 })
			.toBe(1);
		await expect
			.element(failure())
			.toMatchTextContent("Could not generate a new edition.");
		await page.getByText("Details").click();
		await expect.element(page.getByText("model timed out")).toBeVisible();
		await expect.element(page.getByRole("heading", { level: 1 })).toBeVisible();
	});
});
