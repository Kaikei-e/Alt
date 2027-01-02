import type { Locator, Page } from "@playwright/test";
import { expect } from "@playwright/test";
import { BasePage } from "../BasePage";

/**
 * Page Object for Register page (/register)
 */
export class RegisterPage extends BasePage {
	// Card elements
	readonly cardTitle: Locator;
	readonly cardDescription: Locator;

	// Form inputs
	readonly emailInput: Locator;
	readonly passwordInput: Locator;
	readonly submitButton: Locator;

	// Error messages
	readonly errorMessage: Locator;

	// Navigation
	readonly loginLink: Locator;

	// External auth detection
	readonly externalAuth: Locator;
	readonly redirectingText: Locator;

	constructor(page: Page) {
		super(page);

		this.cardTitle = page.getByRole("heading", {
			level: 1,
			name: "Create your account",
		});
		this.cardDescription = page.getByText("Alt", { exact: true });

		this.emailInput = page.getByLabel(/email/i);
		this.passwordInput = page.getByLabel(/password/i);
		this.submitButton = page.getByRole("button", { name: "Create account" });

		this.errorMessage = page.locator("form .a-field__err, form [role=alert]");

		this.loginLink = page.getByRole("link", { name: "Log in instead" });

		this.externalAuth = page.getByText(/send me a code|cloudflare/i);
		this.redirectingText = page.getByText("Redirecting…");
	}

	get url(): string {
		return "./register";
	}

	/**
	 * Fill registration form.
	 */
	async fillForm(email: string, password: string): Promise<void> {
		await this.emailInput.fill(email);
		await this.passwordInput.fill(password);
	}

	/**
	 * Submit the registration form.
	 */
	async submit(): Promise<void> {
		await this.submitButton.click();
	}

	/**
	 * Navigate to login page.
	 */
	async goToLogin(): Promise<void> {
		await this.loginLink.click();
	}

	/**
	 * Wait for form to be ready.
	 */
	async waitForFormReady(): Promise<boolean> {
		await expect(this.emailInput).toBeVisible({ timeout: 10000 });
		return true;
	}
}
