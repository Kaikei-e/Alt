import "../../../routes/layout.css";
import { describe, expect, it, vi } from "vitest";
import { page, userEvent } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import BackfillActions from "./BackfillActions.svelte";
import ReprojectRunsTable from "./ReprojectRunsTable.svelte";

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

const backfill = {
	version: 2,
	onBackfill: vi.fn(),
	onFixLinks: vi.fn(),
};

describe("a confirmation", () => {
	it("does nothing once another action has started", async () => {
		const onSwap = vi.fn();
		const screen = await render(ReprojectRunsTable, {
			props: { runs: [run], onSwap },
		});
		await button("Swap").click();
		await screen.rerender({ disableActions: true });

		await expect
			.element(button("Swap to v3"))
			.toHaveAttribute("aria-disabled", "true");
		(button("Swap to v3").element() as HTMLElement).click();
		expect(onSwap).not.toHaveBeenCalled();
		await expect.element(button("Keep it")).toBeVisible();
	});

	it("lets Escape and Keep it through before it arms", async () => {
		await render(ReprojectRunsTable, { props: { runs: [run] } });
		await button("Swap").click();
		await userEvent.keyboard("{Escape}");
		expect(button("Swap to v3").query()).toBeNull();

		await button("Swap").click();
		(button("Keep it").element() as HTMLElement).click();
		await expect.element(button("Swap")).toHaveFocus();
	});

	it("is the only one open", async () => {
		await render(ReprojectRunsTable, { props: { runs: [run] } });
		await render(BackfillActions, { props: backfill });

		await button("Swap").click();
		await button("Start backfill").click();

		await expect.element(button("Start the backfill")).toBeVisible();
		expect(button("Swap to v3").query()).toBeNull();
	});
});

describe("a running action", () => {
	it("marks only the button that was pressed", async () => {
		await render(BackfillActions, {
			props: { ...backfill, acting: true, running: "links" },
		});

		await expect
			.element(page.getByTestId("emit-article-url-backfill-button"))
			.toHaveAttribute("aria-busy", "true");
		await expect
			.element(button("Start backfill"))
			.not.toHaveAttribute("aria-busy");
	});
});

describe("a failed action", () => {
	it("is named beside what was operated, with the reason, until dismissed", async () => {
		const ondismiss = vi.fn();
		const screen = await render(ReprojectRunsTable, {
			props: {
				runs: [run],
				failure: { kind: "swap", what: "swap to v3", reason: "lock held" },
				ondismiss,
			},
		});

		await expect.element(page.getByRole("alert")).toBeVisible();
		const said = page.getByRole("alert").element().textContent ?? "";
		expect(said.replace(/\s+/g, " ")).toContain("Could not swap to v3");
		await expect.element(page.getByText("lock held")).toBeInTheDocument();
		await button("Dismiss").click();
		expect(ondismiss).toHaveBeenCalledTimes(1);
		await screen.rerender({ failure: null });
		await expect
			.element(page.getByRole("heading", { name: "Reprojection runs" }))
			.toHaveFocus();
	});
});
