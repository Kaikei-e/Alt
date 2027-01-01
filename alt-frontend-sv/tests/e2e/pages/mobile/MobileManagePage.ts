import type { Locator, Page } from "@playwright/test";
import { expect } from "@playwright/test";
import { BasePage } from "../BasePage";

/**
 * Page Object for Mobile Feed Management page (/settings/feeds)
 */
export class MobileManagePage extends BasePage {
	readonly pageTitle: Locator;
	readonly addFeedButton: Locator;
	readonly feedUrlInput: Locator;
	readonly submitButton: Locator;
	readonly cancelButton: Locator;
	readonly feedList: Locator;
	readonly validationError: Locator;
	readonly refreshButton: Locator;
	readonly emptyState: Locator;

	constructor(page: Page) {
		super(page);

		this.pageTitle = page.getByRole("heading", { level: 1, name: "Feeds" });
		this.addFeedButton = page.getByRole("button", { name: "Add feed" });
		this.feedUrlInput = page.getByRole("textbox", { name: "Add a feed" });
		this.submitButton = page.getByRole("button", { name: "Add feed" });
		this.cancelButton = page.getByRole("button", { name: "Cancel" });
		this.feedList = page.getByRole("list");
		this.validationError = page.getByText("Enter the address of the feed.", {
			exact: true,
		});
		this.refreshButton = page.getByLabel("Refresh");
		this.emptyState = page.getByText("No feeds yet.");
	}

	get url(): string {
		return "./settings/feeds";
	}

	/**
	 * Open the add feed form.
	 */
	async openAddFeedForm(): Promise<void> {
		await this.addFeedButton.click();
		await expect(this.feedUrlInput).toBeVisible();
	}

	/**
	 * Add a feed URL.
	 */
	async addFeed(url: string): Promise<void> {
		await this.feedUrlInput.fill(url);
		await this.submitButton.click();
	}

	/**
	 * Submit empty form to trigger validation.
	 */
	async submitEmptyForm(): Promise<void> {
		await this.submitButton.click();
	}

	/**
	 * Get delete buttons for feed links.
	 */
	getDeleteButtons(): Locator {
		return this.page.getByLabel("Unsubscribe from feed");
	}
}
