import type { Locator, Page } from "@playwright/test";

/**
 * Component POM for the Desktop Sidebar navigation.
 */
export class SidebarComponent {
	readonly page: Page;
	readonly root: Locator;
	readonly brandTitle: Locator;
	readonly nav: Locator;

	constructor(page: Page) {
		this.page = page;
		this.root = page.locator("aside");
		this.brandTitle = this.root.getByText("Alt", { exact: true });
		this.nav = this.root.getByRole("navigation");
	}

	/**
	 * Get a nav link by its label text.
	 */
	getLink(label: string | RegExp): Locator {
		return this.nav.getByRole("link", { name: label, exact: true });
	}

	/**
	 * Navigate to a sidebar link by label.
	 */
	async navigateTo(label: string | RegExp): Promise<void> {
		await this.getLink(label).click();
	}

	/**
	 * Get all navigation links.
	 */
	getAllLinks(): Locator {
		return this.nav.getByRole("link");
	}
}
