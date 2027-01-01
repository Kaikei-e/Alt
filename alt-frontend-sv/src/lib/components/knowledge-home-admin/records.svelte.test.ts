import "../../../routes/layout.css";
import { describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import AuditResultPanel from "./AuditResultPanel.svelte";
import DiffSummaryPanel from "./DiffSummaryPanel.svelte";
import ReasonDistributionChart from "./ReasonDistributionChart.svelte";
import ReprojectRunsTable from "./ReprojectRunsTable.svelte";
import SovereignMutationPanel from "./SovereignMutationPanel.svelte";

describe("records", () => {
	const audit = {
		auditId: "a-1",
		projectionName: "knowledge_home",
		projectionVersion: "2",
		checkedAt: "2026-03-25T13:00:00Z",
		sampleSize: 100,
		mismatchCount: 2,
		detailsJson: '{"mismatches":[{"type":"item_count_drift"}],"diff":{}}',
	};

	it("counts the checks that drifted, not a share of the sample", async () => {
		const { container } = await render(AuditResultPanel, { props: { audit } });
		await expect.element(page.getByText("2 of 3")).toBeVisible();
		await expect
			.element(page.getByText(/of the sample/))
			.not.toBeInTheDocument();
		expect(container.querySelector(".is-bad")).not.toBeNull();
	});

	it("does not report a comparison that never ran as no drift", async () => {
		await render(AuditResultPanel, {
			props: {
				audit: {
					...audit,
					mismatchCount: 0,
					detailsJson: '{"error":"invalid input syntax for type integer"}',
				},
			},
		});
		await expect.element(page.getByText("Could not compare")).toBeVisible();
		await expect.element(page.getByText("0 of 3")).not.toBeInTheDocument();
	});

	it("shows no table for distributions the server sent as null", async () => {
		const { container } = await render(DiffSummaryPanel, {
			props: {
				diff: {
					fromItemCount: 1,
					toItemCount: 2,
					fromEmptyCount: 0,
					toEmptyCount: 0,
					fromAvgScore: 0.5,
					toAvgScore: 0.5,
					fromWhyDistribution: "null",
					toWhyDistribution: "null",
				},
			},
		});
		expect(container.textContent).not.toContain("null");
	});

	it("says when the reprojection runs could not be read", async () => {
		await render(ReprojectRunsTable, { props: { runs: null } });
		await expect
			.element(page.getByText("Could not read the reprojection runs."))
			.toBeVisible();
	});

	it("marks no unwritten mutation counter as fine", async () => {
		const { container } = await render(SovereignMutationPanel, {
			props: {
				sovereign: {
					mutationsApplied: 0,
					mutationsErrors: 0,
					mutationDurationMsP50: 0,
					mutationDurationMsP95: 0,
					errorRatePct: 0,
				},
			},
		});
		expect(container.querySelector(".is-ok")).toBeNull();
	});

	it("draws no reason section without reasons", async () => {
		const { container } = await render(ReasonDistributionChart, {
			props: { distribution: [] },
		});
		expect(container.querySelector("section")).toBeNull();
	});
});
