import "../../../routes/layout.css";
import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import BackfillActions from "./BackfillActions.svelte";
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
	mode: "full",
	status: "swappable",
	rangeStart: "",
	rangeEnd: "",
	statsJson: "{}",
	diffSummaryJson: "{}",
	createdAt: "2026-11-27T08:00:00Z",
	startedAt: "",
	finishedAt: "",
};

describe("dismissing a failure on the overview", () => {
	for (const [kind, name] of [
		["backfill", "Start backfill"],
		["links", "Fix empty links"],
	] as const) {
		it(`puts the focus back on ${name}`, async () => {
			const screen = await render(BackfillActions, {
				props: {
					version: 2,
					onBackfill: vi.fn(),
					onFixLinks: vi.fn(),
					failure: { kind, what: "do it", reason: "refused" },
					ondismiss: () => screen.rerender({ failure: null }),
				},
			});

			await button("Dismiss").click();

			await expect.element(button(name)).toHaveFocus();
		});
	}
});

describe("a running reprojection action", () => {
	const other = { ...run, reprojectRunId: "run-2", toVersion: "v4" };

	for (const [running, status, label] of [
		["swap", "swappable", "Swapping…"],
		["compare", "swappable", "Comparing…"],
		["rollback", "swapped", "Rolling back…"],
	] as const) {
		it(`marks only the ${running} button of that run`, async () => {
			const { container } = await render(ReprojectRunsTable, {
				props: {
					runs: [
						{ ...run, status },
						{ ...other, status },
					],
					disableActions: true,
					running,
					runningId: "run-2",
				},
			});

			const busy = container.querySelectorAll('[aria-busy="true"]');
			expect(busy).toHaveLength(1);
			expect(busy[0]?.closest("li")?.textContent).toContain("v4");
			await expect.element(button(label)).toBeVisible();
		});
	}
});

describe("reconnects nothing writes", () => {
	it("is a dash, with the words on the line below", async () => {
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

		await expect.element(page.getByText("—", { exact: true })).toBeVisible();
		const words = page.getByText("Not reported", { exact: true }).element();
		expect(words.classList.contains("t-figure")).toBe(false);
	});
});
