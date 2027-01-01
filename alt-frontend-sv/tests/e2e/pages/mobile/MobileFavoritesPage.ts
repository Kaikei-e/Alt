import type { Locator, Page } from "@playwright/test";
import { BasePage } from "../BasePage";

/**
 * Page Object for the Favorites page on a phone (/feeds/favorites)
 */
export class MobileFavoritesPage extends BasePage {
	readonly pageContainer: Locator;
	readonly emptyState: Locator;
	readonly feedList: Locator;
	readonly loadingIndicator: Locator;

	constructor(page: Page) {
		super(page);

		this.pageContainer = page.locator('[data-role="clippings-file-page"]');
		this.emptyState = page.getByText(/no favorites yet/i);
		this.feedList = page.locator('[data-role="clippings-feed-list"]');
		this.loadingIndicator = page.locator(".a-wait").first();
	}

	get url(): string {
		return "./feeds/favorites";
	}
}
