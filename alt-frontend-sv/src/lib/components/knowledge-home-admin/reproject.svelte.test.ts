import "../../../routes/layout.css";
import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import ReprojectActions from "./ReprojectActions.svelte";
import ReprojectRunsTable from "./ReprojectRunsTable.svelte";

const run = {
	reprojectRunId: "run-1",
	projectionName: "knowledge_home",
	fromVersion: "v1",
	toVersion: "v2",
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

const button = (name: string) =>
	page.getByRole("button", { name, exact: true });

describe("starting a reprojection", () => {
	it("runs a dry run at once and asks before any other mode", async () => {
		const onStart = vi.fn();
		await render(ReprojectActions, { props: { onStart } });
		await page.getByLabelText("From version").fill("v1");
		await page.getByLabelText("To version").fill("v2");

		await button("Start reprojection").click();
		expect(onStart).toHaveBeenLastCalledWith(
			"dry_run",
			"v1",
			"v2",
			undefined,
			undefined,
		);

		await page.getByLabelText("Mode").selectOptions("full");
		await button("Start reprojection").click();
		await expect.element(button("Keep it")).toHaveFocus();
		expect(onStart).toHaveBeenCalledTimes(1);

		// A double click must not reach the button that appeared under the pointer.
		await expect
			.element(button("Start full reprojection"))
			.toHaveAttribute("aria-disabled", "true");
		await button("Start full reprojection").click();
		expect(onStart).toHaveBeenLastCalledWith(
			"full",
			"v1",
			"v2",
			undefined,
			undefined,
		);
		await expect
			.element(page.getByRole("heading", { name: "Start a reprojection" }))
			.toHaveFocus();
	});
});

describe("reprojection runs", () => {
	it("swaps only after a confirmation that names the versions", async () => {
		const onSwap = vi.fn();
		await render(ReprojectRunsTable, { props: { runs: [run], onSwap } });

		await button("Swap").click();
		await expect
			.element(page.getByText("Swap the live version to v2?"))
			.toBeVisible();
		await button("Keep it").click();
		expect(onSwap).not.toHaveBeenCalled();
		await expect.element(button("Swap")).toHaveFocus();

		await button("Swap").click();
		await button("Swap to v2").click();
		expect(onSwap).toHaveBeenCalledWith(run);
	});

	it("asks before rolling back", async () => {
		const onRollback = vi.fn();
		await render(ReprojectRunsTable, {
			props: { runs: [{ ...run, status: "swapped" }], onRollback },
		});

		await button("Roll back").click();
		expect(onRollback).not.toHaveBeenCalled();
		await button("Roll back to v1").click();
		expect(onRollback).toHaveBeenCalledTimes(1);
	});

	it("offers no swap for a dry run, which the server refuses", async () => {
		await render(ReprojectRunsTable, {
			props: { runs: [{ ...run, mode: "dry_run" }] },
		});

		await expect
			.element(page.getByText("Preview only; it cannot be swapped."))
			.toBeVisible();
		expect(button("Swap").query()).toBeNull();
		await expect.element(button("Compare")).toBeVisible();
	});
});
