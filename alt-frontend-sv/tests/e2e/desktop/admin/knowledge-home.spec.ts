import {
	AUDIT_RESULT,
	KNOWLEDGE_HOME_ADMIN_SNAPSHOT,
	RETENTION_RUN_RESULT,
	SOVEREIGN_ADMIN_SNAPSHOT,
} from "../../fixtures/factories/sovereignAdminFactory";
import { expect, test } from "../../fixtures/pomFixtures";
import { DesktopKnowledgeHomeAdminPage } from "../../pages/desktop/DesktopKnowledgeHomeAdminPage";
import { fulfillJson } from "../../utils/mockHelpers";

const ADMIN_API = "**/api/admin/knowledge-home";
const SOVEREIGN_API = "**/api/admin/knowledge-home/sovereign";

test.describe("Knowledge Home Admin - Storage Tab", () => {
	let adminPage: DesktopKnowledgeHomeAdminPage;

	test.beforeEach(async ({ page }) => {
		adminPage = new DesktopKnowledgeHomeAdminPage(page);

		// Mock both admin APIs
		await page.route(SOVEREIGN_API, (route) => {
			if (route.request().method() === "GET") {
				return fulfillJson(route, SOVEREIGN_ADMIN_SNAPSHOT);
			}
			return fulfillJson(route, { ok: true });
		});
		await page.route(ADMIN_API, (route) => {
			if (route.request().method() === "GET") {
				return fulfillJson(route, KNOWLEDGE_HOME_ADMIN_SNAPSHOT);
			}
			return fulfillJson(route, { ok: true });
		});
	});

	test("renders Storage tab with storage stats", async () => {
		await adminPage.goto();
		await adminPage.waitForAdminLoaded();

		await expect(adminPage.sectionSelect).toBeVisible();
		await adminPage.switchToStorageTab();

		// Storage stats panel should show table data (wait for sovereign data via client-side polling)
		await expect(adminPage.storageStatsPanel).toBeVisible();
		await expect(adminPage.getStorageStatCard("knowledge_events")).toBeVisible({
			timeout: 10000,
		});
		await expect(
			adminPage.getStorageStatCard("knowledge_home_items"),
		).toBeVisible({ timeout: 10000 });
	});

	test("renders snapshot list", async () => {
		await adminPage.goto();
		await adminPage.waitForAdminLoaded();
		await adminPage.switchToStorageTab();

		await expect(adminPage.snapshotListPanel).toBeVisible();
		await expect(adminPage.getSnapshotByStatus("valid")).toBeVisible({
			timeout: 10000,
		});
	});

	test("renders retention status with eligible partitions", async () => {
		await adminPage.goto();
		await adminPage.waitForAdminLoaded();
		await adminPage.switchToStorageTab();

		await expect(adminPage.retentionStatusPanel).toBeVisible();
	});

	test("Create Snapshot requires confirmation dialog", async () => {
		await adminPage.goto();
		await adminPage.waitForAdminLoaded();
		await adminPage.switchToStorageTab();

		// Click create snapshot
		await adminPage.createSnapshotButton.click();

		// Confirmation dialog should appear
		await expect(adminPage.confirmDialog).toBeVisible();
	});

	test("Run Retention dry-run executes without confirmation", async ({
		page,
	}) => {
		let retentionRequestBody: Record<string, unknown> | null = null;
		await page.route(SOVEREIGN_API, async (route) => {
			if (route.request().method() === "POST") {
				retentionRequestBody = route.request().postDataJSON();
				return fulfillJson(route, RETENTION_RUN_RESULT);
			}
			const snapshot = retentionRequestBody
				? {
						...SOVEREIGN_ADMIN_SNAPSHOT,
						retentionLogs: [
							{
								logId: "660e8400-e29b-41d4-a716-446655440002",
								runAt: "2026-03-25T14:00:00Z",
								action: "export",
								targetTable: "knowledge_events",
								targetPartition: "knowledge_events_y2025m11",
								rowsAffected: 0,
								archivePath: "",
								checksum: "",
								dryRun: true,
								status: "dry_run",
								errorMessage: "",
							},
							...SOVEREIGN_ADMIN_SNAPSHOT.retentionLogs,
						],
					}
				: SOVEREIGN_ADMIN_SNAPSHOT;
			return fulfillJson(route, snapshot);
		});

		await adminPage.goto();
		await adminPage.waitForAdminLoaded();
		await adminPage.switchToStorageTab();

		await expect(adminPage.runRetentionButton).toBeVisible();
		await adminPage.runRetentionButton.click();

		await expect(adminPage.liveRetentionConfirm).toHaveCount(0);
		await expect
			.poll(() => retentionRequestBody, { timeout: 10000 })
			.toEqual({ action: "run_retention", dry_run: true });
		await expect(
			adminPage.retentionStatusPanel.getByText("Dry run", { exact: true }),
		).toBeVisible({ timeout: 10000 });

		// The same locator does find the question a live run asks.
		await page
			.getByRole("button", { name: "Run retention", exact: true })
			.click();
		await expect(adminPage.liveRetentionConfirm).toBeVisible();
	});
});

test.describe("Knowledge Home Admin - Audit Tab", () => {
	let adminPage: DesktopKnowledgeHomeAdminPage;

	test.beforeEach(async ({ page }) => {
		adminPage = new DesktopKnowledgeHomeAdminPage(page);

		await page.route(SOVEREIGN_API, (route) =>
			fulfillJson(route, SOVEREIGN_ADMIN_SNAPSHOT),
		);
		await page.route(ADMIN_API, (route) => {
			if (route.request().method() === "GET") {
				return fulfillJson(route, KNOWLEDGE_HOME_ADMIN_SNAPSHOT);
			}
			return fulfillJson(route, AUDIT_RESULT);
		});
	});

	test("renders Audit tab with form", async () => {
		await adminPage.goto();
		await adminPage.waitForAdminLoaded();

		await expect(adminPage.sectionSelect).toBeVisible();
		await adminPage.switchToAuditTab();

		await expect(adminPage.auditActionsPanel).toBeVisible();
		await expect(adminPage.auditProjectionNameInput).toBeVisible();
		await expect(adminPage.auditProjectionVersionInput).toBeVisible();
		await expect(adminPage.auditSampleSizeInput).toBeVisible();
		await expect(adminPage.runAuditButton).toBeVisible();
	});

	test("runs audit and displays results", async ({ page }) => {
		await page.route(ADMIN_API, (route) => {
			if (route.request().method() === "POST") {
				return fulfillJson(route, AUDIT_RESULT);
			}
			return fulfillJson(route, KNOWLEDGE_HOME_ADMIN_SNAPSHOT);
		});

		await adminPage.goto();
		await adminPage.waitForAdminLoaded();
		await adminPage.switchToAuditTab();

		// Fill in audit form
		await adminPage.auditProjectionNameInput.fill("knowledge_home");
		await adminPage.auditProjectionVersionInput.fill("2");
		await adminPage.auditSampleSizeInput.fill("100");

		// Run audit
		await adminPage.runAuditButton.click();

		// Result should appear with mismatch count
		await expect(adminPage.auditResultPanel).toBeVisible();
		await expect(adminPage.auditResultPanel.getByText("2 of 3")).toBeVisible();
	});
});

test.describe("Knowledge Home Admin - a poll that stops answering", () => {
	test("stops saying the projection is up to date", async ({ page }) => {
		await page.clock.install();
		await page.route(SOVEREIGN_API, (route) =>
			fulfillJson(route, SOVEREIGN_ADMIN_SNAPSHOT),
		);
		let polls = 0;
		await page.route(ADMIN_API, (route) => {
			polls += 1;
			// Only the first poll is answered; the rest hang.
			if (polls === 1) return fulfillJson(route, KNOWLEDGE_HOME_ADMIN_SNAPSHOT);
		});
		const adminPage = new DesktopKnowledgeHomeAdminPage(page);

		await adminPage.goto();
		await adminPage.waitForAdminLoaded();
		await expect.poll(() => polls).toBeGreaterThan(0);
		await page.clock.fastForward(40_000);

		await expect(page.locator('[data-role="headline"]')).toHaveText(
			/last checked at|Could not check/,
		);
	});
});

test.describe("Knowledge Home Admin - Section menu", () => {
	test("offers all seven sections", async ({ page }) => {
		const adminPage = new DesktopKnowledgeHomeAdminPage(page);

		await page.route(SOVEREIGN_API, (route) =>
			fulfillJson(route, SOVEREIGN_ADMIN_SNAPSHOT),
		);
		await page.route(ADMIN_API, (route) =>
			fulfillJson(route, KNOWLEDGE_HOME_ADMIN_SNAPSHOT),
		);

		await adminPage.goto();
		await adminPage.waitForAdminLoaded();

		await expect(adminPage.sectionSelect.getByRole("option")).toHaveText([
			"Overview, 1 of 7",
			"SLO, 2 of 7",
			"System, 3 of 7",
			"Reproject, 4 of 7",
			"Storage, 5 of 7",
			"Audit, 6 of 7",
			"Observability, 7 of 7",
		]);
	});
});
