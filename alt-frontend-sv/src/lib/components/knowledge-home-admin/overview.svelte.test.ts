import "../../../routes/layout.css";
import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import AdminTabNavigation from "./AdminTabNavigation.svelte";
import GlanceFigures from "./GlanceFigures.svelte";
import ProjectionStatusPanel from "./ProjectionStatusPanel.svelte";

describe("section menu", () => {
	it("is a labelled select that says where it is among the seven", async () => {
		const onTabChange = vi.fn();
		await render(AdminTabNavigation, {
			props: { activeTab: "overview", onTabChange },
		});

		const select = page.getByRole("combobox", { name: "Section" });
		await expect.element(select).toHaveValue("overview");
		await expect
			.element(page.getByRole("option", { name: "Overview, 1 of 7" }))
			.toBeInTheDocument();
		await select.selectOptions("observability");
		expect(onTabChange).toHaveBeenCalledWith("observability");
	});
});

describe("at a glance", () => {
	it("shows the budget left, the measured lag against its limit and the services", async () => {
		await render(GlanceFigures, {
			props: {
				sloStatus: {
					overallHealth: "at_risk",
					slis: [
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
					computedAt: "",
				},
				serviceHealth: [],
			},
		});

		await expect.element(page.getByText("0%")).toBeVisible();
		await expect
			.element(page.getByText("At risk · 30-day window"))
			.toBeVisible();
		await expect.element(page.getByText("6 min")).toBeVisible();
		await expect.element(page.getByText("Limit 5 min")).toBeVisible();
		await expect.element(page.getByText("Not read")).toBeVisible();
		await expect.element(page.getByText("None firing")).toBeVisible();
	});
});

describe("projection", () => {
	it("keeps the version, the checkpoint and the number of backfill jobs", async () => {
		await render(ProjectionStatusPanel, {
			props: {
				health: {
					activeVersion: 12,
					checkpointSeq: 2_481_906,
					lastUpdated: "2026-03-25T12:00:00Z",
					backfillJobs: [],
				},
			},
		});

		await expect.element(page.getByText("Version 12")).toBeVisible();
		await expect
			.element(page.getByText("Active", { exact: true }))
			.toBeVisible();
		await expect.element(page.getByText("2,481,906")).toBeVisible();
		await expect.element(page.getByText(/0 backfill jobs/)).toBeVisible();
	});

	it("does not call a version it could not read active", async () => {
		await render(ProjectionStatusPanel, { props: { health: null } });

		await expect
			.element(page.getByText("Could not read the projection."))
			.toBeVisible();
		expect(page.getByText("Active").query()).toBeNull();
	});
});
