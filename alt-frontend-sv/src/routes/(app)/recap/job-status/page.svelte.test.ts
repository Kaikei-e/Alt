import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { getJobProgress, triggerRecapJob } from "#lib/api/client/dashboard.js";
import type { JobProgressEvent } from "#lib/schema/dashboard.js";
import {
	JOB_PROGRESS_RESPONSE,
	JOB_PROGRESS_WITH_ACTIVE_JOB,
} from "../../../../../tests/e2e/fixtures/mockData";
import Page from "./+page.svelte";
import "../../../layout.css";

vi.mock("#lib/api/client/dashboard.js", { spy: true });
vi.mock("#lib/stores/loading.svelte.js", () => ({
	getLoadingStore: () => ({ startLoading: () => {}, stopLoading: () => {} }),
}));
vi.mock("$app/navigation", () => ({ goto: vi.fn(async () => {}) }));

const idle = JOB_PROGRESS_RESPONSE as JobProgressEvent;
const running = JOB_PROGRESS_WITH_ACTIVE_JOB as JobProgressEvent;

describe("Job Status page", () => {
	beforeEach(async () => {
		vi.mocked(getJobProgress).mockReset();
		vi.mocked(getJobProgress).mockResolvedValue(running);
		vi.mocked(triggerRecapJob).mockReset();
		await page.viewport(1280, 800);
	});

	it("opens on what is happening, in one sentence", async () => {
		await render(Page);

		await expect
			.element(
				page.getByRole("heading", {
					name: "A recap is running, 6 of 8 stages done",
				}),
			)
			.toBeVisible();
		await expect.element(page.getByText("by system")).toBeVisible();
		await expect.element(page.getByText("150 articles")).toBeVisible();
		await expect.element(page.getByText("2 of 13 failed")).toBeVisible();
		await expect.element(page.getByText("Live", { exact: true })).toBeVisible();
	});

	it("says how the last one ended when nothing runs", async () => {
		vi.mocked(getJobProgress).mockResolvedValue(idle);
		await page.viewport(390, 844);
		await render(Page);

		await expect
			.element(
				page.getByRole("heading", {
					level: 1,
					name: "No recap is running. The last one finished.",
				}),
			)
			.toBeVisible();
		await expect
			.element(page.getByRole("link", { name: "Menu" }))
			.toBeVisible();
	});

	it("keeps what it has when a refresh fails, and stops saying Live", async () => {
		await render(Page);
		await expect.element(page.getByText("Live", { exact: true })).toBeVisible();

		vi.mocked(getJobProgress).mockRejectedValue(new Error("boom"));
		await page.getByRole("button", { name: "Refresh" }).click();

		await expect
			.element(page.getByText("Could not refresh the job status."))
			.toBeVisible();
		await expect.element(page.getByText("Offline")).toBeVisible();
		await expect.element(page.getByText("2 of 13 failed")).toBeVisible();
		await expect.element(page.getByText("boom")).not.toBeInTheDocument();
	});

	it("keeps the focus on Start job while the job it started is awaited", async () => {
		vi.mocked(getJobProgress).mockResolvedValue(idle);
		vi.mocked(triggerRecapJob).mockResolvedValue({
			job_id: "new-job-123",
			genres: ["tech", "ai"],
			status: "running",
		} as Awaited<ReturnType<typeof triggerRecapJob>>);
		await render(Page);
		const start = page.getByRole("button", { name: "Start job" });
		await expect.element(start).toBeEnabled();

		await start.click();

		await expect
			.element(page.getByText("Job new-job- started with 2 genres"))
			.toBeVisible();
		await expect.element(start).toHaveFocus();
		await expect.element(start).toHaveAttribute("aria-disabled", "true");
		await start.click({ force: true });
		expect(triggerRecapJob).toHaveBeenCalledTimes(1);
	});

	it("offers a retry when the first load fails", async () => {
		vi.mocked(getJobProgress).mockRejectedValueOnce(new Error("boom"));
		await render(Page);

		await expect
			.element(page.getByText("Could not load the job status."))
			.toBeVisible();
		await expect.element(page.getByText("Offline")).toBeVisible();
		await page.getByRole("button", { name: "Retry" }).click();
		await expect.element(page.getByText("2 of 13 failed")).toBeVisible();
	});

	const job = (patch: object) => ({ ...idle.recent_jobs[0], ...patch });
	const headline = (name: string | RegExp) =>
		expect.element(page.getByRole("heading", { name })).toBeVisible();

	it("does not call a morning update a recap, or lay recap stages on it", async () => {
		vi.mocked(getJobProgress).mockResolvedValue({
			...idle,
			active_job: {
				...running.active_job,
				current_stage: "morning_fetch",
				stages_completed: [],
				sub_stage_progress: null,
				genre_progress: {},
			},
		} as JobProgressEvent);
		await render(Page);

		await headline("A morning update is running.");
		await expect
			.element(page.getByTestId("pipeline-progress"))
			.not.toBeInTheDocument();
	});

	it("speaks of the last recap, past the morning updates after it", async () => {
		vi.mocked(getJobProgress).mockResolvedValue({
			...idle,
			recent_jobs: [
				job({
					job_id: "m",
					status: "morning_completed",
					kicked_at: "2026-01-01T00:00:00Z",
				}),
				idle.recent_jobs[1],
			],
		} as JobProgressEvent);
		await render(Page);

		await headline("No recap is running. The last one failed after Dedup.");
	});

	it("says a recap that has not finished a stage yet is starting", async () => {
		vi.mocked(getJobProgress).mockResolvedValue({
			...idle,
			recent_jobs: [
				job({
					status: "pending",
					trigger_source: "user",
					last_stage: null,
					status_history: [],
				}),
			],
		} as JobProgressEvent);
		await render(Page);

		await headline("A recap is starting.");
	});

	it("puts what it knew in the past tense once updates are lost", async () => {
		await render(Page);
		await headline(/is running/);

		vi.mocked(getJobProgress).mockRejectedValue(new Error("boom"));
		await page.getByRole("button", { name: "Refresh" }).click();

		await headline(/^A recap was running at \d\d:\d\d, 6 of 8 stages done$/);
	});

	it("keeps Retry under the focus until there is an answer", async () => {
		let answer: (value: JobProgressEvent) => void = () => {};
		vi.mocked(getJobProgress)
			.mockRejectedValueOnce(new Error("boom"))
			.mockImplementationOnce(
				() => new Promise((resolve) => (answer = resolve)),
			);
		await render(Page);
		await page.getByRole("button", { name: "Retry" }).click();

		await expect.element(page.getByText("Trying again…")).toBeVisible();
		expect(document.activeElement?.textContent).toContain("Retry");
		answer(running);
		await headline(/is running/);
		await expect.poll(() => document.activeElement?.tagName).toBe("H2");
	});

	it("says a recap is already running when the server does", async () => {
		vi.mocked(getJobProgress).mockResolvedValue(idle);
		vi.mocked(triggerRecapJob).mockRejectedValue(
			Object.assign(new Error("conflict"), { status: 409 }),
		);
		await render(Page);

		await page.getByRole("button", { name: "Start job" }).click();

		await expect
			.element(page.getByText("A recap job is already running."))
			.toBeVisible();
	});

	const unborn = (status: string) =>
		job({
			job_id: "new",
			status,
			kicked_at: "2026-01-01T00:00:00Z",
			last_stage: null,
			status_history: [],
		});

	it.each([
		["pending", "A job is starting. The last recap failed after Dedup."],
		[
			"failed",
			"A job failed before its first stage. The last recap failed after Dedup.",
		],
	])("does not call a %s job without a stage a recap", async (status, said) => {
		vi.mocked(getJobProgress).mockResolvedValue({
			...idle,
			recent_jobs: [unborn(status), idle.recent_jobs[1]],
		} as JobProgressEvent);
		await render(Page);

		await headline(said);
	});

	it("speaks of the past for an idle screen too once updates are off", async () => {
		vi.mocked(getJobProgress).mockResolvedValue(idle);
		await render(Page);
		await headline(/No recap is running/);

		await page.getByRole("button", { name: "Stop live updates" }).click();

		await headline(
			/^No recap was running at \d\d:\d\d\. The last one finished\.$/,
		);
	});

	it("names a stage beside Failed only for a recap of the last 24 hours", async () => {
		const failedAt = (kicked_at: string) =>
			({
				...idle,
				recent_jobs: [{ ...idle.recent_jobs[1], kicked_at }],
			}) as JobProgressEvent;
		vi.mocked(getJobProgress)
			.mockResolvedValueOnce(failedAt("2025-01-01T00:00:00Z"))
			.mockResolvedValue(failedAt(new Date().toISOString()));
		await render(Page);
		await headline(/The last one failed/);
		await expect
			.element(page.getByText("Stopped after Dedup", { exact: true }))
			.not.toBeInTheDocument();

		await page.getByRole("button", { name: "Refresh" }).click();
		await expect
			.element(page.getByText("Stopped after Dedup", { exact: true }))
			.toBeInTheDocument();
	});

	it("keeps the running recap on screen when a morning update starts", async () => {
		vi.mocked(getJobProgress).mockResolvedValue({
			...running,
			active_job: {
				...running.active_job,
				job_id: "m",
				current_stage: "morning_fetch",
				stages_completed: [],
				sub_stage_progress: null,
				genre_progress: {},
			},
		} as JobProgressEvent);
		await render(Page);

		await headline("A recap is running, 6 of 8 stages done");
		await expect
			.element(page.getByTestId("pipeline-progress"))
			.toBeInTheDocument();
	});
});
