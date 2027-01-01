import type { Locator, Page } from "@playwright/test";
import { BasePage } from "../BasePage";

/**
 * Page Object for the Viewed page on a phone (/feeds/viewed)
 */
export class MobileViewedPage extends BasePage {
	readonly emptyState: Locator;
	readonly emptyRegion: Locator;
	readonly feedList: Locator;

	constructor(page: Page) {
		super(page);

		this.emptyState = page.getByText(/nothing viewed yet/i);
		this.emptyRegion = page.getByTestId("viewed-empty-state");
		this.feedList = page.locator('[data-role="morgue-feed-list"]');
	}

	get url(): string {
		return "./feeds/viewed";
	}
}
