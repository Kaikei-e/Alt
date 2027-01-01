import "../../../routes/layout.css";
import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { TableStorageInfo } from "#lib/types/sovereign-admin.js";
import { SOVEREIGN_ADMIN_SNAPSHOT as data } from "../../../../tests/e2e/fixtures/factories/sovereignAdminFactory";
import RetentionRunResultPanel from "./RetentionRunResultPanel.svelte";
import RetentionStatusPanel from "./RetentionStatusPanel.svelte";
import SnapshotListPanel from "./SnapshotListPanel.svelte";
import StorageStatsPanel from "./StorageStatsPanel.svelte";

const button = (name: string) =>
	page.getByRole("button", { name, exact: true });

describe("retention", () => {
	it("runs a dry run at once and asks before a live run", async () => {
		const onRunRetention = vi.fn();
		await render(RetentionStatusPanel, {
			props: {
				retentionLogs: data.retentionLogs,
				eligiblePartitions: data.eligiblePartitions,
				onRunRetention,
			},
		});

		await button("Run retention (dry run)").click();
		expect(onRunRetention).toHaveBeenLastCalledWith(true);

		await button("Run retention").click();
		await expect.element(page.getByText(/This cannot be undone/)).toBeVisible();
		await expect.element(button("Keep it")).toHaveFocus();
		await button("Run live retention").click();
		expect(onRunRetention).toHaveBeenLastCalledWith(false);
		await expect
			.element(page.getByRole("heading", { name: "Retention and archival" }))
			.toHaveFocus();
		await expect.element(page.getByText(/50\.0 MB/)).toBeVisible();
	});

	it("names the run mode and its error", async () => {
		await render(RetentionRunResultPanel, {
			props: { result: { dry_run: false, actions: [], error: "disk full" } },
		});
		await expect.element(page.getByText("Live run")).toBeVisible();
		await expect.element(page.getByText("disk full")).toBeVisible();
	});
});

describe("snapshots", () => {
	it("asks before creating one and keeps the build and boundary", async () => {
		const onCreateSnapshot = vi.fn();
		await render(SnapshotListPanel, {
			props: {
				snapshots: data.snapshots,
				latestSnapshot: data.latestSnapshot,
				onCreateSnapshot,
			},
		});

		await expect.element(page.getByText(/build abc123/)).toBeVisible();
		await button("Create snapshot").click();
		await button("Keep it").click();
		expect(onCreateSnapshot).not.toHaveBeenCalled();
		await expect.element(button("Create snapshot")).toHaveFocus();

		await button("Create snapshot").click();
		await button("Create the snapshot").click();
		expect(onCreateSnapshot).toHaveBeenCalledTimes(1);
	});
});

describe("storage", () => {
	it("keeps the size thresholds in words", async () => {
		await render(StorageStatsPanel, {
			props: {
				stats: [
					{
						...(data.storageStats[0] as TableStorageInfo),
						total_bytes: 1_100_000_000,
						total_size: "1.1 GB",
					},
				],
			},
		});
		await expect.element(page.getByText("Over 1 GB")).toBeVisible();
		await expect.element(page.getByText("786,652")).toBeVisible();
	});
});
