import "../../../routes/layout.css";
import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import BackfillActions from "./BackfillActions.svelte";
import BackfillJobsTable from "./BackfillJobsTable.svelte";
import FeatureFlagPanel from "./FeatureFlagPanel.svelte";

const button = (name: string) =>
	page.getByRole("button", { name, exact: true });

const job = {
	jobId: "job-1",
	status: "running",
	projectionVersion: 2,
	totalEvents: 150_000,
	processedEvents: 75_000,
	errorMessage: "",
	createdAt: "2026-11-27T11:00:00Z",
	startedAt: "",
	completedAt: "",
};

describe("backfill actions", () => {
	it("asks before either action, since neither can be undone", async () => {
		const onBackfill = vi.fn();
		const onFixLinks = vi.fn();
		await render(BackfillActions, {
			props: { version: 2, onBackfill, onFixLinks },
		});

		await button("Start backfill").click();
		await expect
			.element(page.getByText("Start a backfill of version 2?"))
			.toBeVisible();
		expect(onBackfill).not.toHaveBeenCalled();
		await button("Keep it").click();
		await expect.element(button("Start backfill")).toHaveFocus();

		await button("Start backfill").click();
		await button("Start the backfill").click();
		expect(onBackfill).toHaveBeenCalledExactlyOnceWith(2);
		await expect.element(button("Start backfill")).toHaveFocus();

		await button("Fix empty links").click();
		expect(onFixLinks).not.toHaveBeenCalled();
		await button("Add correcting events").click();
		expect(onFixLinks).toHaveBeenCalledTimes(1);
	});

	it("starts nothing without a projection version", async () => {
		await render(BackfillActions, {
			props: { version: undefined, onBackfill: vi.fn(), onFixLinks: vi.fn() },
		});
		await expect
			.element(button("Start backfill"))
			.toHaveAttribute("aria-disabled", "true");
	});
});

describe("backfill jobs", () => {
	it("shows progress and keeps the focus when pause turns into resume", async () => {
		const onPause = vi.fn();
		const screen = await render(BackfillJobsTable, {
			props: { jobs: [job], onPause },
		});

		await expect
			.element(page.getByText("75,000 of 150,000 (50%)"))
			.toBeVisible();
		await button("Pause").click();
		expect(onPause).toHaveBeenCalledWith(job);

		await screen.rerender({ jobs: [{ ...job, status: "paused" }] });
		await expect.element(button("Resume")).toHaveFocus();
	});

	it("shows the whole error of a failed job", async () => {
		await render(BackfillJobsTable, {
			props: {
				jobs: [
					{ ...job, status: "failed", errorMessage: "sovereign timed out" },
				],
			},
		});
		await expect.element(page.getByText("sovereign timed out")).toBeVisible();
		await expect.element(page.getByText("Failed")).toBeVisible();
	});
});

describe("feature flags", () => {
	it("says each flag in words and the rollout beside the title", async () => {
		await render(FeatureFlagPanel, {
			props: {
				flags: {
					enableHomePage: true,
					enableTracking: false,
					enableProjectionV2: true,
					rolloutPercentage: 10,
					enableRecallRail: true,
					enableLens: true,
					enableStreamUpdates: true,
					enableSupersedeUx: true,
				},
			},
		});
		await expect.element(page.getByText("Rollout 10%")).toBeVisible();
		await expect.element(page.getByText("Off")).toBeVisible();
		expect(page.getByText("On", { exact: true }).elements()).toHaveLength(5);
	});
});
