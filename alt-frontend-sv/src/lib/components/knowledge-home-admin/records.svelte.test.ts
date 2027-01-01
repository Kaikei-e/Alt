import "../../../routes/layout.css";
import { describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import AuditResultPanel from "./AuditResultPanel.svelte";
import ReasonDistributionChart from "./ReasonDistributionChart.svelte";
import SovereignMutationPanel from "./SovereignMutationPanel.svelte";

describe("records", () => {
	it("marks a high mismatch rate with words, not only a color", async () => {
		const { container } = await render(AuditResultPanel, {
			props: {
				audit: {
					auditId: "a-1",
					projectionName: "knowledge_home",
					projectionVersion: "2",
					checkedAt: "2026-03-25T13:00:00Z",
					sampleSize: 100,
					mismatchCount: 12,
					detailsJson: "",
				},
			},
		});
		await expect.element(page.getByText("12.0% of the sample")).toBeVisible();
		expect(container.querySelector(".is-bad")).not.toBeNull();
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

	it("says where the reasons come from when there are none", async () => {
		await render(ReasonDistributionChart, { props: { distribution: [] } });
		await expect
			.element(page.getByText("Run an audit to see the reasons."))
			.toBeVisible();
	});
});
