import type { Locator, Page } from "@playwright/test";
import { BasePage } from "../BasePage";

/**
 * Page Object for the Favorites page (/feeds/favorites)
 */
export class DesktopFavoritesPage extends BasePage {
	readonly pageContainer: Locator;
	readonly pageTitle: Locator;
	readonly feedGrid: Locator;
	readonly loadingIndicator: Locator;
	readonly emptyState: Locator;
	readonly noMoreFeeds: Locator;

	constructor(page: Page) {
		super(page);

		this.pageContainer = page.locator('[data-role="clippings-file-page"]');
		this.pageTitle = this.pageContainer
			.getByRole("heading", { name: "Favorites" })
			.first();
		this.feedGrid = this.pageContainer.getByTestId("favorites-list");
		this.loadingIndicator = this.pageContainer.locator(".a-wait").first();
		this.emptyState = page.getByText(/no favorites yet/i);
		this.noMoreFeeds = page.getByText("No more articles");
	}

	get url(): string {
		return "./feeds/favorites";
	}
}
