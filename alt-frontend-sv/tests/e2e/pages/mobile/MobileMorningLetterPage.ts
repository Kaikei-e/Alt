import type { Locator, Page } from "@playwright/test";
import { expect } from "@playwright/test";
import { BasePage } from "../BasePage";

/**
 * Page Object for Mobile Morning Letter page (/recap/morning-letter)
 */
export class MobileMorningLetterPage extends BasePage {
	readonly pageHeader: Locator;
	readonly chatInput: Locator;
	readonly sendButton: Locator;
	readonly thinkingIndicator: Locator;
	readonly messageList: Locator;

	constructor(page: Page) {
		super(page);

		this.pageHeader = page.locator(".a-screen").first();
		this.chatInput = page.getByPlaceholder("Ask about this letter");
		this.sendButton = page.getByRole("button", { name: "Ask", exact: true });
		this.thinkingIndicator = page.getByText(/searching/i);
		this.messageList = page.locator('[role="log"]');
	}

	get url(): string {
		return "./recap/morning-letter";
	}

	async waitForChatReady(): Promise<void> {
		await expect(this.chatInput).toBeVisible({ timeout: 15000 });
	}

	/**
	 * Send a message in the chat.
	 */
	async sendMessage(text: string): Promise<void> {
		await this.chatInput.fill(text);
		await this.sendButton.click();
	}
}
