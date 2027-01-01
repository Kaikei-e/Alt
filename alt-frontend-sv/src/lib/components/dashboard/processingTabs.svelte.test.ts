import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { getMetrics, getOverview } from "#lib/api/client/dashboard.js";
import type { SystemMetric } from "#lib/schema/dashboard.js";
import ClassificationTab from "./ClassificationTab.svelte";
import ClusteringTab from "./ClusteringTab.svelte";
import OverviewTab from "./OverviewTab.svelte";
import SummarizationTab from "./SummarizationTab.svelte";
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
const CLUSTERING: SystemMetric[] = [
	{
		job_id: JOB,
		timestamp: "2026-01-05T14:06:00Z",
		metrics: { noise_ratio: 0.12, dbcv_score: 0.412, total_sentences: 90 },
	},
	{
		job_id: JOB,
		timestamp: "2026-01-05T14:05:00Z",
		metrics: {
			dbcv_score: 0.3,
			silhouette_score: 0.31,
			noise_ratio: 0.2,
			num_clusters: 7,
		},
	},
];
const SUMMARIZATION: SystemMetric[] = [
	{
		job_id: JOB,
		timestamp: "2026-01-05T14:07:00Z",
		metrics: { model: "gemma", processing_time_ms: 1200 },
	},
	{
		job_id: JOB,
		timestamp: "2026-01-05T14:00:00Z",
		metrics: {
			faithfulness: 0.82,
			coverage_score: 0,
			mmr_diversity: 0,
			json_errors: 0,
			processing_time_ms: 0,
		},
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

	it("states the latest run's scores and takes only the cluster count from an older one", async () => {
		vi.mocked(getMetrics).mockResolvedValue(CLUSTERING);
		await render(ClusteringTab, { windowSeconds: 14400 });

		await expect
			.element(
				page.getByText(
					"Latest run: DBCV 0.412, silhouette not measured, noise 12.00%.",
				),
			)
			.toBeVisible();
		await expect
			.element(page.getByRole("definition").filter({ hasText: /^7$/ }))
			.toBeVisible();
		// The newer record has no cluster count: a dash, not zero clusters.
		await expect.element(page.getByRole("row").nth(1)).toBeVisible();
		const cells = page.getByRole("row").nth(1).getByRole("cell").elements();
		expect(cells.slice(1).map((cell) => cell.textContent?.trim())).toEqual([
			"0.412",
			"—",
			"—",
			"12.00%",
		]);
	});

	it("says what no service measures in the summarization records", async () => {
		vi.mocked(getMetrics).mockResolvedValue(SUMMARIZATION);
		await render(SummarizationTab, { windowSeconds: 14400 });

		await expect
			.element(
				page.getByText("Latest faithfulness 0.82, processing time 1,200 ms."),
			)
			.toBeVisible();
		await expect
			.poll(() => page.getByText("Not measured").elements().length)
			.toBe(2);
		await expect.element(page.getByText("Not recorded")).toBeVisible();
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

	it("counts a run that scored nothing as not measured", async () => {
		vi.mocked(getMetrics).mockResolvedValue([
			{
				job_id: JOB,
				timestamp: "2026-01-05T14:00:00Z",
				metrics: { faithfulness: 0, brevity: 0 },
			},
		]);
		await render(SummarizationTab, { windowSeconds: 14400 });

		await expect
			.element(page.getByText("No summarization score was recorded."))
			.toBeVisible();
		await expect.element(page.getByText("0.00")).not.toBeInTheDocument();
	});

	it("asks for the server's 200 and says the newest 200 may not be all", async () => {
		vi.mocked(getMetrics).mockResolvedValue(
			Array.from({ length: 200 }, () => CLASSIFICATION[0] as SystemMetric),
		);
		await render(ClassificationTab, { windowSeconds: 14400 });

		await expect
			.element(page.getByText("Showing 50 of the newest 200 records."))
			.toBeVisible();
		expect(vi.mocked(getMetrics).mock.lastCall?.[2]).toBe(200);
	});

	it("suggests a longer window only when there is one", async () => {
		vi.mocked(getMetrics).mockResolvedValue([]);
		await render(ClassificationTab, { windowSeconds: 604800 });

		await expect
			.element(page.getByText("No classification metrics found."))
			.toBeVisible();
		await expect
			.element(page.getByText(/Try a longer/))
			.not.toBeInTheDocument();
	});
});
