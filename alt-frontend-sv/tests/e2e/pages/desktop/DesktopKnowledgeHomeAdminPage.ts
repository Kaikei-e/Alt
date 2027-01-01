import type { Locator, Page } from "@playwright/test";
import { BasePage } from "../BasePage";

/**
 * Page Object for Knowledge Home Admin Console.
 */
export class DesktopKnowledgeHomeAdminPage extends BasePage {
	// Page header
	readonly pageTitle: Locator;

	// Section menu
	readonly sectionSelect: Locator;

	// Storage tab elements
	readonly storageStatsPanel: Locator;
	readonly snapshotListPanel: Locator;
	readonly retentionStatusPanel: Locator;
	readonly createSnapshotButton: Locator;
	readonly runRetentionButton: Locator;
	readonly confirmDialog: Locator;
	readonly liveRetentionConfirm: Locator;
	readonly confirmDialogConfirmButton: Locator;

	// Audit tab elements
	readonly auditActionsPanel: Locator;
	readonly auditResultPanel: Locator;
	readonly auditProjectionNameInput: Locator;
	readonly auditProjectionVersionInput: Locator;
	readonly auditSampleSizeInput: Locator;
	readonly runAuditButton: Locator;

	// Article URL backfill (ADR-869) — header-level ops bar
	readonly emitUrlBackfillButton: Locator;
	readonly urlBackfillResultSummary: Locator;
	readonly errorBanner: Locator;

	constructor(page: Page) {
		super(page);

		this.pageTitle = page.getByRole("heading", {
			level: 1,
			name: "Knowledge Home",
		});

		this.sectionSelect = page.getByRole("combobox", { name: "Section" });

		// Storage tab
		this.storageStatsPanel = page.getByTestId("storage-stats-panel");
		this.snapshotListPanel = page.getByTestId("snapshot-list-panel");
		this.retentionStatusPanel = page.getByTestId("retention-status-panel");
		this.createSnapshotButton = page.getByRole("button", {
			name: "Create snapshot",
			exact: true,
		});
		this.runRetentionButton = page.getByRole("button", {
			name: "Run Retention (Dry Run)",
		});
		this.confirmDialog = page.getByRole("group", {
			name: "Create a projection snapshot?",
		});
		this.liveRetentionConfirm = page.getByRole("group", {
			name: "Run live retention?",
		});
		this.confirmDialogConfirmButton = page.getByRole("button", {
			name: "Create the snapshot",
		});

		// Audit tab
		this.auditActionsPanel = page.getByTestId("audit-actions-panel");
		this.auditResultPanel = page.getByTestId("audit-result-panel");
		this.auditProjectionNameInput = page.getByLabel("Projection Name");
		this.auditProjectionVersionInput = page.getByLabel("Projection Version");
		this.auditSampleSizeInput = page.getByLabel("Sample Size");
		this.runAuditButton = page.getByRole("button", { name: "Run Audit" });

		// URL backfill ops (ADR-869)
		this.emitUrlBackfillButton = page.getByTestId(
			"emit-article-url-backfill-button",
		);
		this.urlBackfillResultSummary = page.getByTestId(
			"url-backfill-result-summary",
		);
		this.errorBanner = page.locator('[data-role="action-error"]');
	}

	get url(): string {
		return "/admin/knowledge-home";
	}

	async switchToStorageTab(): Promise<void> {
		await this.sectionSelect.selectOption("storage");
	}

	async switchToAuditTab(): Promise<void> {
		await this.sectionSelect.selectOption("audit");
	}

	async fixEmptyLinks(): Promise<void> {
		await this.emitUrlBackfillButton.click();
		await this.page
			.getByRole("button", { name: "Add correcting events" })
			.click();
	}

	async waitForAdminLoaded(): Promise<void> {
		await this.pageTitle.waitFor({ state: "visible", timeout: 10000 });
	}

	/** Get a storage stat card by table name text */
	getStorageStatCard(tableName: string): Locator {
		return this.storageStatsPanel.getByRole("cell", { name: tableName });
	}

	/** Get a snapshot row by status badge */
	getSnapshotByStatus(status: string): Locator {
		return this.snapshotListPanel.locator("span").filter({ hasText: status });
	}
}
