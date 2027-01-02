import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type {
	ActiveJobInfo,
	JobStats,
	RecentJobSummary,
} from "#lib/schema/dashboard.js";
import {
	JOB_PROGRESS_RESPONSE,
	JOB_PROGRESS_WITH_ACTIVE_JOB,
} from "../../../../../tests/e2e/fixtures/mockData";
import JobHistory from "./JobHistory.svelte";
import JobStages from "./JobStages.svelte";
import "../../../../routes/layout.css";

vi.mock("$app/navigation", () => ({ goto: vi.fn(async () => {}) }));

const jobs = JOB_PROGRESS_RESPONSE.recent_jobs as RecentJobSummary[];
const stats = JOB_PROGRESS_RESPONSE.stats as JobStats;
const active = JOB_PROGRESS_WITH_ACTIVE_JOB.active_job as ActiveJobInfo;

describe("JobStages", () => {
	it("lists every stage, and the failed genres ahead of the folded rest", async () => {
		await render(JobStages, { job: active, history: [] });

		await expect.element(page.getByText("Evidence")).toBeVisible();
		expect(document.querySelectorAll("[data-stage-status]")).toHaveLength(8);
		await expect.element(page.getByText("AI data 001")).toBeVisible();
		await expect.element(page.getByText("Tech")).not.toBeVisible();
		await page.getByText("2 other genres").click();
		await expect.element(page.getByText("Tech")).toBeVisible();
		await expect.element(page.getByText("5 clusters")).toBeVisible();
	});
});

describe("JobHistory", () => {
	it("opens a job under its row beside the sidebar, and closes it again", async () => {
		await page.viewport(1280, 800);
		await render(JobHistory, { jobs, stats });

		await expect.element(page.getByText("stopped after Dedup")).toBeVisible();
		await expect.element(page.getByText("8 of 8")).toBeVisible();
		const row = page.getByRole("button", { name: /job-001-/ });
		await row.click();
		await expect.element(row).toHaveAttribute("aria-expanded", "true");
		await expect
			.element(page.getByRole("heading", { name: "Stage duration" }))
			.toBeVisible();
		await row.click();
		await expect
			.element(page.getByRole("heading", { name: "Stage duration" }))
			.not.toBeInTheDocument();
	});

	it("says a morning update is done, and what it was beside that", async () => {
		await page.viewport(390, 844);
		await render(JobHistory, {
			jobs: [{ ...jobs[0], status: "morning_completed" } as RecentJobSummary],
			stats,
		});

		await expect.element(page.getByText("Done")).toBeVisible();
		await expect.element(page.getByText("Morning update")).toBeVisible();
		await expect.element(page.getByText("of 8")).not.toBeInTheDocument();
	});

	it("gives a job of unknown kind no count of recap stages", async () => {
		await page.viewport(390, 844);
		await render(JobHistory, {
			jobs: [
				{
					...jobs[0],
					status: "failed",
					last_stage: null,
					status_history: [],
				} as RecentJobSummary,
			],
			stats,
		});

		await expect.element(page.getByText("no stage finished")).toBeVisible();
		await expect.element(page.getByText("of 8")).not.toBeInTheDocument();
	});

	it("opens a job in a sheet on a phone, closed by its close button", async () => {
		await page.viewport(390, 844);
		await render(JobHistory, { jobs, stats });

		await page.getByTestId("job-row-toggle").first().click();
		const sheet = page.getByTestId("mobile-job-detail-sheet");
		await expect.element(sheet).toBeVisible();
		await expect.element(sheet.getByText("job-001-test-abc123")).toBeVisible();
		await sheet.getByRole("button", { name: "Close" }).click();
		await expect.element(sheet).not.toBeInTheDocument();
	});

	it("says when there is no job in the window", async () => {
		await render(JobHistory, { jobs: [], stats });

		await expect
			.element(page.getByText("No jobs in this window."))
			.toBeVisible();
	});
});
