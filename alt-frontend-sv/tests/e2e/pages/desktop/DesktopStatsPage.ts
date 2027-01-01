import type { Locator, Page } from "@playwright/test";
import { expect } from "@playwright/test";
import { BasePage } from "../BasePage";

/**
 * Page Object for Desktop Statistics page (/stats)
 */
export class DesktopStatsPage extends BasePage {
	readonly pageTitle: Locator;

	// Figures bar labels
	readonly feedsLabel: Locator;
	readonly articlesLabel: Locator;
	readonly unsummarizedLabel: Locator;

	// Connection status
	readonly statusLabel: Locator;
	readonly reconnectButton: Locator;

	// Activity log
	readonly activityLogHeading: Locator;
	readonly trendError: Locator;

	constructor(page: Page) {
		super(page);

		this.pageTitle = page.getByRole("heading", {
			level: 1,
			name: "Statistics",
		});

		this.feedsLabel = page.getByTestId("stat-total-feeds");
		this.articlesLabel = page.getByTestId("stat-total-articles");
		this.unsummarizedLabel = page.getByTestId("stat-unsummarized");

		this.statusLabel = page.locator(".a-screen .a-status");
		this.reconnectButton = page
			.locator(".a-screen")
			.getByRole("button", { name: "Retry", exact: true });

		this.activityLogHeading = page.getByRole("heading", {
			name: /^articles per (hour|day)$/i,
		});
		this.trendError = page.getByText("Could not load trends.");
	}

	get url(): string {
		return "./stats";
	}

	/**
	 * Wait for stats to load.
	 */
	async waitForStatsLoaded(): Promise<void> {
		await expect(this.pageTitle).toBeVisible({ timeout: 15000 });
		await expect(this.feedsLabel).toBeVisible({ timeout: 10000 });
	}
}
