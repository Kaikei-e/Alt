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
					name: "A recap is running, 5 of 8 stages done",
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
});
