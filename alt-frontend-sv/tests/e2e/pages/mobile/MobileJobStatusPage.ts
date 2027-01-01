import type { Locator, Page } from "@playwright/test";
import { expect } from "@playwright/test";
import { BasePage } from "../BasePage";

/**
 * Page Object for Mobile Job Status page (/recap/job-status, mobile viewport)
 */
export class MobileJobStatusPage extends BasePage {
	readonly pageTitle: Locator;

	readonly statsRow: Locator;
	readonly successRate: Locator;
	readonly jobsToday: Locator;

	readonly jobCards: Locator;
	readonly detailSheet: Locator;

	readonly activeJobPanel: Locator;
	readonly pipelineProgress: Locator;
	readonly genreProgressGrid: Locator;

	readonly controlBar: Locator;
	readonly refreshButton: Locator;
	readonly startJobButton: Locator;
	readonly generateTopicCardsButton: Locator;

	readonly timeWindow24h: Locator;
	readonly timeWindow7d: Locator;

	readonly noJobRunning: Locator;
	readonly emptyState: Locator;
	readonly errorMessage: Locator;

	constructor(page: Page) {
		super(page);

		this.pageTitle = page.getByRole("heading", { level: 1 });

		this.statsRow = page.locator('[data-role="ledger"]');
		this.successRate = this.statsRow.getByText("Success rate", { exact: true });
		this.jobsToday = this.statsRow.getByText("Jobs today", { exact: true });

		this.jobCards = page.getByTestId("job-row-toggle");
		this.detailSheet = page.getByTestId("mobile-job-detail-sheet");

		this.activeJobPanel = page.locator('[data-role="active-job"]');
		this.pipelineProgress = page.getByTestId("pipeline-progress");
		this.genreProgressGrid = page.getByTestId("genre-progress");

		this.controlBar = page.getByTestId("job-actions");
		this.refreshButton = this.controlBar.getByRole("button", {
			name: "Refresh",
		});
		this.startJobButton = this.controlBar.getByRole("button", {
			name: "Start job",
		});
		this.generateTopicCardsButton = this.controlBar.getByRole("button", {
			name: "Make topic cards",
		});

		this.timeWindow24h = page.getByRole("button", { name: "24 h" });
		this.timeWindow7d = page.getByRole("button", { name: "7 d" });

		this.noJobRunning = page.getByRole("heading", {
			name: /no recap is running/i,
		});
		this.emptyState = page.getByText("No jobs in this window.");
		this.errorMessage = page.getByText("Could not load the job status.");
	}

	get url(): string {
		return "./recap/job-status";
	}

	async waitForPageLoaded(): Promise<void> {
		await expect(this.pageTitle).toBeVisible({ timeout: 15000 });
	}

	async openFirstJobDetail(): Promise<void> {
		await this.jobCards.first().click();
		await expect(this.detailSheet).toBeVisible();
	}

	async closeDetailSheet(): Promise<void> {
		const closeBtn = this.detailSheet.getByRole("button", { name: /close/i });
		await closeBtn.click();
		await expect(this.detailSheet).not.toBeVisible();
	}

	async clickGenerateTopicCards(): Promise<void> {
		await this.generateTopicCardsButton.click();
	}
}
