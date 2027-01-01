import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { getJobs, getLogs, getRecapJobs } from "#lib/api/client/dashboard.js";
import type { AdminJob, LogError, RecapJob } from "#lib/schema/dashboard.js";
import AdminJobsTab from "./AdminJobsTab.svelte";
import LogAnalysisTab from "./LogAnalysisTab.svelte";
import RecapJobsTab from "./RecapJobsTab.svelte";
import SystemMonitorTab from "./SystemMonitorTab.svelte";
import "../../../routes/layout.css";

vi.mock("#lib/api/client/dashboard.js", { spy: true });

const JOB = "0192f3a1-7c00-7a7b-9b10-000000000001";

const LOGS: LogError[] = [
	{
		timestamp: "2026-01-05T14:05:09Z",
		error_type: "ERROR: ValueError",
		error_message: "bad genre",
		raw_line: "raw one",
		service: "recap-subworker",
	},
	{
		timestamp: "2026-01-05T14:00:00Z",
		error_type: "ERROR",
		error_message: null,
		raw_line: "raw two",
		service: null,
	},
];
const ADMIN: AdminJob[] = [
	{
		job_id: JOB,
		kind: "graph",
		status: "failed",
		started_at: "2026-01-05T14:00:00Z",
		finished_at: "2026-01-05T14:01:05Z",
		payload: null,
		result: null,
		error: "orphaned by restart",
	},
	{
		job_id: "job-2",
		kind: "learning",
		status: "partial",
		started_at: "2026-01-05T13:00:00Z",
		finished_at: null,
		payload: null,
		result: null,
		error: null,
	},
];
const RECAP: RecapJob[] = [
	{
		job_id: JOB,
		status: "failed",
		last_stage: "evidence",
		kicked_at: "2026-01-05T14:00:00Z",
		updated_at: "2026-01-05T14:10:00Z",
	},
	{
		job_id: "job-2",
		status: "morning_completed",
		last_stage: null,
		kicked_at: "2026-01-05T13:00:00Z",
		updated_at: "2026-01-05T13:01:00Z",
	},
];

// The shape dashboard/sse_server.py sends, GPUs of one model included.
const STATS = {
	memory: { total: 2147483648, used: 1073741824, percent: 50 },
	cpu: { percent: 12 },
	gpu: {
		available: true,
		gpus: ["0", "1"].map((index) => ({
			index,
			name: "RTX 4090",
			utilization: 30,
			memory_percent: 40,
			temperature: 55,
		})),
	},
	hanging_count: 0,
	top_processes: [
		{ pid: "42", name: "python", cpu_percent: 3, memory_mb: 512 },
	],
};

class FakeEventSource {
	static last: FakeEventSource;
	readyState = 0;
	onopen?: () => void;
	onmessage?: (event: { data: string }) => void;
	onerror?: () => void;
	constructor() {
		FakeEventSource.last = this;
	}
	close() {}
}

describe("Evaluation monitoring and job tabs", () => {
	beforeEach(async () => {
		vi.stubGlobal("EventSource", FakeEventSource);
		vi.mocked(getLogs).mockReset();
		vi.mocked(getJobs).mockReset();
		vi.mocked(getRecapJobs).mockReset();
		await page.viewport(390, 844);
	});

	it("counts the error types and filters by one", async () => {
		vi.mocked(getLogs).mockResolvedValue(LOGS);
		await render(LogAnalysisTab, { windowSeconds: 14400 });

		await expect
			.element(page.getByText(/^2 errors in the last 4 hours, of 2 types/))
			.toBeVisible();
		await expect.element(page.getByText("raw two")).toBeVisible();

		await page
			.getByRole("combobox", { name: "Filter by error type" })
			.selectOptions("ERROR: ValueError");

		await expect.element(page.getByText("raw two")).not.toBeInTheDocument();
		await expect.element(page.getByText("bad genre")).toBeVisible();
	});

	it("does not pass the server's cap off as the number of errors", async () => {
		vi.mocked(getLogs).mockResolvedValue(
			Array.from({ length: 200 }, () => LOGS[0] as LogError),
		);
		await render(LogAnalysisTab, { windowSeconds: 14400 });

		await expect.element(page.getByText("200 or more")).toBeVisible();
		await expect
			.element(page.getByText("Showing 100 of the newest 200 errors."))
			.toBeVisible();
		await expect
			.element(page.getByText("Among the newest 200 errors"))
			.toBeVisible();
		expect(vi.mocked(getLogs).mock.lastCall?.[1]).toBe(200);
	});

	it("leads with the failed admin job and keeps its error and time", async () => {
		vi.mocked(getJobs).mockResolvedValue(ADMIN);
		await render(AdminJobsTab, { windowSeconds: 14400 });

		await expect
			.element(
				page.getByText(
					"1 failed, 0 running, 1 succeeded or partial in the last 4 hours.",
				),
			)
			.toBeVisible();
		await expect.element(page.getByText(JOB)).toBeVisible();
		await expect
			.element(page.getByText("Error: orphaned by restart"))
			.toBeVisible();
		await expect.element(page.getByText("1 m 05 s")).toBeVisible();
		await expect
			.element(page.getByText("Graph", { exact: true }))
			.toBeVisible();
	});

	it("keeps the recap jobs it has when a refresh fails", async () => {
		vi.mocked(getRecapJobs).mockResolvedValue(RECAP);
		await render(RecapJobsTab, { windowSeconds: 14400 });

		await expect
			.element(page.getByText("1 of 2 jobs failed in the last 4 hours."))
			.toBeVisible();
		await expect.element(page.getByText("Done, morning update")).toBeVisible();
		await expect
			.element(page.getByText("Includes morning updates and topic cards jobs."))
			.toBeVisible();
		await expect.element(page.getByText("evidence")).toBeVisible();

		vi.mocked(getRecapJobs).mockRejectedValue(new Error("boom"));
		await page.getByRole("button", { name: "Refresh" }).click();

		await expect
			.element(page.getByText(/^Could not refresh jobs\./))
			.toBeVisible();
		const notice = page.getByRole("status").element();
		expect(getComputedStyle(notice).marginTop).not.toBe("0px");
		expect(getComputedStyle(notice).marginBottom).not.toBe("0px");
		await expect.element(page.getByText(JOB)).toBeVisible();
	});

	it("says connected only once figures arrive, and stops when the stream closes", async () => {
		await render(SystemMonitorTab);
		FakeEventSource.last.onopen?.();
		await expect
			.element(page.getByText("Connecting", { exact: true }))
			.toBeVisible();

		FakeEventSource.last.onmessage?.({ data: JSON.stringify(STATS) });
		await expect
			.element(page.getByText("CPU 12.0%, memory 50.0%, no hanging processes."))
			.toBeVisible();
		await expect
			.element(page.getByText("Connected", { exact: true }))
			.toBeVisible();
		await expect.element(page.getByText("1.00 GB / 2.00 GB")).toBeVisible();
		await expect
			.poll(() => page.getByText("RTX 4090").elements().length)
			.toBe(2);

		FakeEventSource.last.readyState = 2;
		FakeEventSource.last.onerror?.();
		await expect
			.element(page.getByText("Disconnected", { exact: true }))
			.toBeVisible();
		await expect
			.element(page.getByText(/^Last received .*\d\d:\d\d:\d\d: CPU/))
			.toBeVisible();

		await page.getByRole("button", { name: "Retry" }).click();
		FakeEventSource.last.onmessage?.({ data: JSON.stringify(STATS) });
		await expect
			.element(page.getByText("Connected", { exact: true }))
			.toBeVisible();
		await expect.element(page.getByRole("heading", { level: 2 })).toHaveFocus();
	});

	it("does not say recap jobs, or count twice, at the server's cap", async () => {
		vi.mocked(getRecapJobs).mockResolvedValue(
			Array.from({ length: 200 }, (_, i) => ({
				...(RECAP[0] as RecapJob),
				job_id: `job-${i}`,
			})),
		);
		await render(RecapJobsTab, { windowSeconds: 14400 });

		await expect
			.element(page.getByText("200 of the newest 200 jobs failed."))
			.toBeVisible();
	});

	it("gives a long error the width of the row, and aligns rows to the top", async () => {
		vi.mocked(getJobs).mockResolvedValue(ADMIN);
		vi.mocked(getLogs).mockResolvedValue(LOGS);
		await render(AdminJobsTab, { windowSeconds: 14400 });

		await expect
			.element(page.getByText("Error: orphaned by restart"))
			.toBeVisible();
		const error = page.getByText("orphaned by restart").element();
		const table = page.getByRole("table").element();
		expect(error.closest("td")?.getBoundingClientRect().width).toBeCloseTo(
			table.getBoundingClientRect().width,
			0,
		);
		expect(
			getComputedStyle(page.getByText(JOB).element().closest("td") as Element)
				.verticalAlign,
		).toBe("top");

		await render(LogAnalysisTab, { windowSeconds: 14400 });
		await expect.element(page.getByText("raw two")).toBeVisible();
		expect(
			getComputedStyle(
				page.getByText("raw two").element().closest("td") as Element,
			).verticalAlign,
		).toBe("top");
	});

	it("keeps Retry and the focus on it when the retry fails too", async () => {
		await render(SystemMonitorTab);
		FakeEventSource.last.readyState = 2;
		FakeEventSource.last.onerror?.();

		const retry = page.getByRole("button", { name: "Retry" });
		await retry.click();
		FakeEventSource.last.onerror?.();

		await expect.element(page.getByText("Reconnecting (2/5)")).toBeVisible();
		await expect.element(retry).toHaveFocus();
	});

	it("moves the focus to the heading when figures arrive under a focused Retry", async () => {
		await render(SystemMonitorTab);
		for (let i = 0; i < 5; i++) FakeEventSource.last.onerror?.();
		const retry = page.getByRole("button", { name: "Retry" });
		await expect.element(retry).toBeVisible();
		(retry.element() as HTMLElement).focus();

		FakeEventSource.last.onmessage?.({ data: JSON.stringify(STATS) });

		await expect.element(page.getByRole("heading", { level: 2 })).toHaveFocus();
	});

	it("does not report no hanging processes when ps could not be read", async () => {
		await render(SystemMonitorTab);
		FakeEventSource.last.onmessage?.({
			data: JSON.stringify({ ...STATS, top_processes: [] }),
		});

		await expect
			.element(page.getByText("CPU 12.0%, memory 50.0%, processes not read."))
			.toBeVisible();
		await expect
			.element(page.getByText("Could not read processes"))
			.toBeVisible();
		await expect.element(page.getByRole("table")).not.toBeInTheDocument();
	});
});
