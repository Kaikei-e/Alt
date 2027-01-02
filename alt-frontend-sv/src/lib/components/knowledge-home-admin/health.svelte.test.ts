import "../../../routes/layout.css";
import { describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import AlertStatusPanel from "./AlertStatusPanel.svelte";
import ProjectorPipelinePanel from "./ProjectorPipelinePanel.svelte";
import ServiceHealthGrid from "./ServiceHealthGrid.svelte";
import SLOSummaryPanel from "./SLOSummaryPanel.svelte";
import StreamHealthPanel from "./StreamHealthPanel.svelte";

const sli = {
	name: "availability",
	currentValue: 100,
	targetValue: 99.9,
	unit: "percent",
	status: "meeting",
	errorBudgetConsumedPct: 0,
};

describe("SLOs", () => {
	it("puts the missed objective first, in the server's units, with its budget", async () => {
		const { container } = await render(SLOSummaryPanel, {
			props: {
				sloStatus: {
					overallHealth: "at_risk",
					slis: [
						sli,
						{
							name: "freshness",
							currentValue: 372,
							targetValue: 300,
							unit: "seconds",
							status: "burning",
							errorBudgetConsumedPct: 100,
						},
					],
					errorBudgetWindowDays: 30,
					activeAlerts: [],
					computedAt: "2026-11-27T12:34:56Z",
				},
			},
		});

		const rows = container.querySelectorAll("li");
		expect(rows[0]?.textContent).toContain("Freshness");
		expect(rows[0]?.textContent).toContain("6 min · target 5 min");
		expect(rows[0]?.textContent).toContain("100% of target used");
		// A constant the server fills in, not a measurement.
		expect(rows[1]?.textContent).toContain("Not reported");
		expect(rows[1]?.querySelector(".is-ok")).toBeNull();
		await expect.element(page.getByText("At risk")).toBeVisible();
		await expect.element(page.getByText(/30-day/)).not.toBeInTheDocument();
	});

	it("says when it could not read them", async () => {
		await render(SLOSummaryPanel, { props: { sloStatus: null } });
		await expect
			.element(page.getByText("Could not read the SLOs."))
			.toBeVisible();
	});
});

describe("alerts", () => {
	it("tells apart none firing from not read", async () => {
		await render(AlertStatusPanel, { props: { alerts: [] } });
		await expect.element(page.getByText("No alerts are firing.")).toBeVisible();

		await render(AlertStatusPanel, { props: { alerts: null } });
		await expect
			.element(page.getByText("Could not read the alerts."))
			.toBeVisible();
	});
});

describe("services", () => {
	it("puts the failing service first, with why", async () => {
		const service = {
			serviceName: "knowledge-sovereign",
			endpoint: "",
			status: "healthy",
			latencyMs: 8,
			checkedAt: "2026-11-27T12:34:50Z",
			errorMessage: "",
		};
		const { container } = await render(ServiceHealthGrid, {
			props: {
				services: [
					service,
					{
						...service,
						serviceName: "meilisearch",
						status: "unhealthy",
						errorMessage: "context deadline exceeded",
					},
				],
			},
		});

		const first = container.querySelector("li");
		expect(first?.textContent).toContain("meilisearch");
		expect(first?.textContent).toContain("Failed");
		expect(first?.textContent).toContain("context deadline exceeded");
	});
});

describe("projector and stream", () => {
	it("does not mark an unwritten counter as fine, and shows the measured lag beside it", async () => {
		const { container } = await render(ProjectorPipelinePanel, {
			props: {
				projector: {
					eventsProcessed: 0,
					lagSeconds: 0,
					batchDurationMsP50: 0,
					batchDurationMsP95: 0,
					batchDurationMsP99: 0,
					errors: 0,
				},
				lag: { seconds: 372, limit: 300 },
			},
		});

		await expect.element(page.getByText("SLO lag 6 min")).toBeVisible();
		expect(container.querySelector(".is-ok")).toBeNull();
	});

	it("keeps the disconnect rate thresholds in words", async () => {
		const { container } = await render(StreamHealthPanel, {
			props: {
				stream: {
					connectionsTotal: 820,
					disconnectsTotal: 205,
					reconnectsTotal: 39,
					deliveriesTotal: 15_230,
					disconnectRatePct: 25,
				},
			},
		});

		await expect.element(page.getByText("15,230")).toBeVisible();
		await expect
			.element(page.getByText("Warns at 5%, fails at 20%"))
			.toBeVisible();
		expect(container.querySelector(".is-bad")?.textContent).toContain("Warns");
	});
});
