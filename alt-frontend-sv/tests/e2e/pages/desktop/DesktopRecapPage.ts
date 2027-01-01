import type { Locator, Page } from "@playwright/test";
import { expect } from "@playwright/test";
import { BasePage } from "../BasePage";

/**
 * Page Object for Desktop Recap page (/desktop/recap)
 */
export class DesktopRecapPage extends BasePage {
	// Page header
	readonly pageTitle: Locator;
	readonly topicCardsLink: Locator;

	// Loading and states
	readonly loadingSpinner: Locator;
	readonly emptyState: Locator;
	readonly errorMessage: Locator;

	// Genre list (left column)
	readonly genreList: Locator;

	// Recap detail (right column)
	readonly recapDetail: Locator;

	constructor(page: Page) {
		super(page);

		this.pageTitle = page.getByRole("heading", { level: 1 });
		this.topicCardsLink = page
			.getByRole("main")
			.getByRole("link", { name: "Topic Cards" });
		this.loadingSpinner = page.locator(".a-wait").first();
		this.emptyState = page.getByText("No recap yet.");
		this.errorMessage = page.getByText("Could not load the recap.");

		// Layout sections
		this.genreList = page.getByRole("list", { name: "Topics" });
		this.recapDetail = page.getByRole("article");
	}

	get url(): string {
		return "./recap";
	}

	/**
	 * Get all genre buttons/items in the list
	 */
	getGenreItems(): Locator {
		return this.genreList.getByRole("button");
	}

	/**
	 * Get a specific genre by name
	 */
	getGenreByName(name: string): Locator {
		return this.genreList.getByRole("button", { name: new RegExp(`^${name}`) });
	}

	/**
	 * Wait for recap data to load
	 */
	async waitForRecapLoaded(): Promise<void> {
		await expect(this.loadingSpinner).not.toBeVisible({ timeout: 15000 });
	}

	/**
	 * Select a genre from the list
	 */
	async selectGenre(name: string): Promise<void> {
		const genreButton = this.getGenreByName(name);
		await genreButton.click();
	}

	/** Whether the list marks this genre as the one shown. */
	async isGenreSelected(name: string): Promise<boolean> {
		const current =
			await this.getGenreByName(name).getAttribute("aria-current");
		return current === "true";
	}

	/**
	 * Get recap detail heading for the selected genre
	 */
	getRecapDetailHeading(): Locator {
		return this.recapDetail.getByRole("heading").first();
	}

	/**
	 * Get cluster items in the recap detail
	 */
	getClusterItems(): Locator {
		return this.recapDetail
			.locator("[class*='border']")
			.filter({ hasText: /.+/ });
	}
}
