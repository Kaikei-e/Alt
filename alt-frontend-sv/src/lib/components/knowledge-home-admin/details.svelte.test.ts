import "../../../routes/layout.css";
import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import BackfillActions from "./BackfillActions.svelte";
import BackfillJobsTable from "./BackfillJobsTable.svelte";
import DiffSummaryPanel from "./DiffSummaryPanel.svelte";
import GlanceFigures from "./GlanceFigures.svelte";
import ProjectorPipelinePanel from "./ProjectorPipelinePanel.svelte";
import ReprojectActions from "./ReprojectActions.svelte";
import ReprojectRunsTable from "./ReprojectRunsTable.svelte";
import StreamHealthPanel from "./StreamHealthPanel.svelte";

const button = (name: string) =>
	page.getByRole("button", { name, exact: true });

const run = {
	reprojectRunId: "run-1",
	projectionName: "knowledge_home",
	fromVersion: "v2",
	toVersion: "v3",
	initiatedBy: "",
	mode: "time_range",
	status: "swappable",
	rangeStart: "2026-03-01T00:00:00Z",
	rangeEnd: "2026-03-18T00:00:00Z",
	statsJson: "{}",
	diffSummaryJson: "{}",
	createdAt: "2026-11-27T08:00:00Z",
	startedAt: "",
	finishedAt: "",
};

describe("what a confirmation tells", () => {
	it("names the live version and the events the run covers", async () => {
		await render(ReprojectRunsTable, {
			props: { runs: [run], liveVersion: 2 },
		});
		await expect
			.element(page.getByText(/Events Mar 1.* to Mar 18/))
			.toBeVisible();
		await button("Swap").click();
		await expect
			.element(page.getByText(/Version 2 is live now\./))
			.toBeVisible();
	});

	it("warns that a rolled back run is finished with", async () => {
		await render(ReprojectRunsTable, {
			props: { runs: [{ ...run, status: "swapped" }], liveVersion: 3 },
		});
		await button("Roll back").click();
		await expect
			.element(page.getByText(/cannot be swapped again/))
			.toBeVisible();
	});

	it("repeats the range before a time range run starts", async () => {
		await render(ReprojectActions, { props: { onStart: vi.fn() } });
		await page.getByLabelText("Mode").selectOptions("time_range");
		await page.getByLabelText("From version").fill("v1");
		await page.getByLabelText("To version").fill("v2");
		await page.getByLabelText("Range start").fill("2026-03-01T00:00:00Z");
		await page.getByLabelText("Range end").fill("2026-03-18T00:00:00Z");
		await button("Start reprojection").click();
		await expect
			.element(page.getByText(/2026-03-01T00:00:00Z to 2026-03-18T00:00:00Z/))
			.toBeVisible();
	});

	it("states the real reach of fixing empty links", async () => {
		await render(BackfillActions, {
			props: { version: 2, onBackfill: vi.fn(), onFixLinks: vi.fn() },
		});
		await button("Fix empty links").click();
		await expect
			.element(
				page.getByText(
					"It adds one correcting event to every article that has a web address. Articles already corrected are skipped. Events cannot be removed.",
				),
			)
			.toBeVisible();
		await expect
			.element(page.getByText(/has no address/))
			.not.toBeInTheDocument();
		await expect.element(page.getByText(/reproject/)).not.toBeInTheDocument();
	});

	it("heads the difference columns with the versions compared", async () => {
		await render(DiffSummaryPanel, {
			props: {
				diff: {
					fromVersion: "v2",
					toVersion: "v3",
					fromItemCount: 1,
					toItemCount: 1,
					fromEmptyCount: 0,
					toEmptyCount: 0,
					fromAvgScore: 0,
					toAvgScore: 0,
					fromWhyDistribution: "null",
					toWhyDistribution: "null",
				},
			},
		});
		await expect
			.element(page.getByRole("columnheader", { name: "v2" }))
			.toBeVisible();
		await expect
			.element(page.getByRole("columnheader", { name: "v3" }))
			.toBeVisible();
	});
});

describe("counters nothing writes", () => {
	it("are not reported rather than zero", async () => {
		await render(ProjectorPipelinePanel, {
			props: {
				projector: {
					eventsProcessed: 0,
					lagSeconds: 0,
					batchDurationMsP50: 0,
					batchDurationMsP95: 0,
					batchDurationMsP99: 0,
					errors: 0,
				},
			},
		});
		await expect.element(page.getByText("Not reported.")).toBeVisible();

		await render(StreamHealthPanel, {
			props: {
				stream: {
					connectionsTotal: 820,
					disconnectsTotal: 41,
					reconnectsTotal: 0,
					deliveriesTotal: 100,
					disconnectRatePct: 5,
				},
			},
		});
		await expect
			.element(page.getByText("Not reported", { exact: true }))
			.toBeVisible();
	});
});

describe("on a phone", () => {
	it("heads the four figures At a glance", async () => {
		await page.viewport(390, 844);
		await render(GlanceFigures, {
			props: { sloStatus: null, serviceHealth: [] },
		});
		await expect
			.element(page.getByRole("heading", { name: "At a glance" }))
			.toBeVisible();
	});

	it("lines Pause up with the row's text", async () => {
		await page.viewport(390, 844);
		const { container } = await render(BackfillJobsTable, {
			props: {
				jobs: [
					{
						jobId: "job-1",
						status: "running",
						projectionVersion: 2,
						totalEvents: 10,
						processedEvents: 5,
						errorMessage: "",
						createdAt: "",
						startedAt: "",
						completedAt: "",
					},
				],
			},
		});
		const left = (node: Node) => {
			const range = document.createRange();
			range.selectNodeContents(node);
			return range.getBoundingClientRect().left;
		};
		const text = container.querySelector(".what p");
		const label = container.querySelector(".a-btn__labels > span");
		if (!text?.firstChild || !label) throw new Error("expected a row");
		expect(Math.abs(left(label) - left(text))).toBeLessThan(2);
	});
});
