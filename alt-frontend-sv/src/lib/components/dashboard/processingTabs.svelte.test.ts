import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { getMetrics, getOverview } from "#lib/api/client/dashboard.js";
import type { SystemMetric } from "#lib/schema/dashboard.js";
import ClassificationTab from "./ClassificationTab.svelte";
import OverviewTab from "./OverviewTab.svelte";
import "../../../routes/layout.css";

vi.mock("#lib/api/client/dashboard.js", { spy: true });

const JOB = "0192f3a1-7c00-7a7b-9b10-000000000001";

// The shapes recap-worker and recap-subworker write into recap_system_metrics.
const CLASSIFICATION: SystemMetric[] = [
	{
		job_id: JOB,
		timestamp: "2026-01-05T14:05:09Z",
		metrics: { accuracy: 0.8241, macro_f1: 0.79, hamming_loss: 0 },
	},
];
describe("Evaluation processing tabs", () => {
	beforeEach(async () => {
		vi.mocked(getMetrics).mockReset();
		vi.mocked(getOverview).mockReset();
		await page.viewport(390, 844);
	});

	it("lists recent activity with its job id and counts it in one sentence", async () => {
		vi.mocked(getOverview).mockResolvedValue([
			{
				job_id: JOB,
				metric_type: "classification",
				timestamp: "2026-01-05T14:05:09Z",
			},
			{
				job_id: null,
				metric_type: "clustering",
				timestamp: "2026-01-05T14:00:00Z",
			},
		]);
		await render(OverviewTab, { windowSeconds: 14400 });

		await expect
			.element(page.getByText(/^2 metric records in the last 4 hours/))
			.toBeVisible();
		await expect.element(page.getByRole("cell", { name: JOB })).toBeVisible();
		await expect
			.element(page.getByRole("cell", { name: "Classification" }))
			.toBeVisible();
		await expect
			.element(page.getByRole("cell", { name: "—", exact: true }))
			.toBeVisible();
	});

	it("keeps the failure and the focus while trying again", async () => {
		vi.mocked(getOverview).mockRejectedValue(new Error("upstream 502"));
		await render(OverviewTab, { windowSeconds: 14400 });

		await expect
			.element(page.getByText("Could not load recent activity."))
			.toBeVisible();
		await expect.element(page.getByText("upstream 502")).toBeInTheDocument();

		vi.mocked(getOverview).mockResolvedValue([]);
		await page.getByRole("button", { name: "Retry" }).click();

		await expect
			.element(page.getByText("No recent activity found."))
			.toBeVisible();
		await expect
			.element(page.getByRole("heading", { name: "Recent activity" }))
			.toHaveFocus();
	});

	it("does not show the Hamming loss nobody computes as zero", async () => {
		vi.mocked(getMetrics).mockResolvedValue(CLASSIFICATION);
		await render(ClassificationTab, { windowSeconds: 14400 });

		await expect
			.element(page.getByText("Latest run: accuracy 82.41%, macro F1 0.79."))
			.toBeVisible();
		await expect.element(page.getByText("Not measured")).toBeVisible();
		await expect.element(page.getByText("0.0000")).not.toBeInTheDocument();
	});

	it("lets no older window's answer replace the newer one", async () => {
		const first = Promise.withResolvers<SystemMetric[]>();
		vi.mocked(getMetrics)
			.mockReturnValueOnce(first.promise)
			.mockResolvedValue([]);
		const screen = await render(ClassificationTab, { windowSeconds: 14400 });

		await screen.rerender({ windowSeconds: 86400 });
		await expect
			.element(page.getByText("No classification metrics found."))
			.toBeVisible();
		first.resolve(CLASSIFICATION);
		await first.promise;

		await expect
			.element(page.getByText("No classification metrics found."))
			.toBeVisible();
		await expect.element(page.getByRole("table")).not.toBeInTheDocument();
	});
});
