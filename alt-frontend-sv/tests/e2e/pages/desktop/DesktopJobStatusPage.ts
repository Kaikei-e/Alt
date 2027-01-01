import type { Locator, Page } from "@playwright/test";
import { expect } from "@playwright/test";
import { BasePage } from "../BasePage";

/**
 * Page Object for Desktop Recap Job Status page (/recap/job-status)
 */
export class DesktopJobStatusPage extends BasePage {
	readonly pageTitle: Locator;

	readonly successRateCard: Locator;
	readonly avgDurationCard: Locator;
	readonly jobsTodayCard: Locator;
	readonly failedJobsCard: Locator;

	readonly recentJobsHeading: Locator;
	readonly jobList: Locator;

	readonly startJobButton: Locator;
	readonly generateTopicCardsButton: Locator;
	readonly refreshButton: Locator;
	readonly autoRefreshButton: Locator;

	readonly timeWindow24h: Locator;
	readonly timeWindow7d: Locator;

	readonly activeJob: Locator;
	readonly noJobRunning: Locator;

	readonly emptyState: Locator;
	readonly errorMessage: Locator;

	constructor(page: Page) {
		super(page);

		this.pageTitle = page.getByRole("heading", {
			level: 1,
			name: "Job Status",
		});

		const ledger = page.locator('[data-role="ledger"]');
		this.successRateCard = ledger.getByText("Success rate", { exact: true });
		this.avgDurationCard = ledger.getByText("Average time", { exact: true });
		this.jobsTodayCard = ledger.getByText("Jobs today", { exact: true });
		this.failedJobsCard = ledger.getByText("Failed", { exact: true });

		this.recentJobsHeading = page.getByRole("heading", { name: "Recent jobs" });
		this.jobList = page.locator('[data-role="recent-jobs"]');

		this.startJobButton = page.locator('[data-role="start-job"]');
		this.generateTopicCardsButton = page.locator(
			'[data-role="generate-topic-cards"]',
		);
		this.refreshButton = page.locator('[data-role="refresh"]');
		this.autoRefreshButton = page.locator('[data-role="auto-refresh"]');

		this.timeWindow24h = page.getByRole("button", { name: "24 h" });
		this.timeWindow7d = page.getByRole("button", { name: "7 d" });

		this.activeJob = page.locator('[data-role="active-job"]');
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

	getJobRow(jobIdPartial: string): Locator {
		return this.page
			.locator('[data-role="job-row"]')
			.filter({ hasText: jobIdPartial })
			.first();
	}

	async expandJobRow(jobIdPartial: string): Promise<void> {
		const row = this.getJobRow(jobIdPartial);
		await row.locator("button").first().click();
	}

	getExpandableJobRows(): Locator {
		return this.page.locator('[data-role="job-row"] button[aria-expanded]');
	}

	async disableAutoRefresh(): Promise<void> {
		const label = await this.autoRefreshButton.textContent();
		if (label?.includes("Stop")) {
			await this.autoRefreshButton.click();
		}
	}

	async clickGenerateTopicCards(): Promise<void> {
		await this.generateTopicCardsButton.click();
	}
}
