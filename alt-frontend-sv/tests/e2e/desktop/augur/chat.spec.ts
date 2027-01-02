import {
	CONNECT_AUGUR_SIMPLE_RESPONSE,
	CONNECT_AUGUR_STREAM_MESSAGES,
	CONNECT_RPC_PATHS,
} from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import { DesktopAugurPage } from "../../pages/desktop/DesktopAugurPage";
import { fulfillConnectStream } from "../../utils/mockHelpers";

test.describe("Desktop Augur Chat", () => {
	let augurPage: DesktopAugurPage;

	test.beforeEach(async ({ page }) => {
		augurPage = new DesktopAugurPage(page);
	});

	test("renders empty state with invitation", async () => {
		await augurPage.goto();

		// Verify title and empty state
		await expect(augurPage.pageTitle).toBeVisible();
		await augurPage.waitForWelcomeMessage();
	});

	test("has input and submit button", async () => {
		await augurPage.goto();
		await augurPage.waitForWelcomeMessage();

		// Verify input elements
		await expect(augurPage.chatInput).toBeVisible();
		await expect(augurPage.sendButton).toBeVisible();
	});

	test("can type in chat input", async () => {
		await augurPage.goto();
		await augurPage.waitForWelcomeMessage();

		const testMessage = "What are the latest AI trends?";
		await augurPage.chatInput.fill(testMessage);

		await expect(augurPage.chatInput).toHaveValue(testMessage);
	});

	test("sends user message and displays it", async ({ page }) => {
		// Mock Connect-RPC streaming response
		await page.route(CONNECT_RPC_PATHS.augurStreamChat, async (route) => {
			await fulfillConnectStream(route, CONNECT_AUGUR_STREAM_MESSAGES);
		});

		await augurPage.goto();
		await augurPage.waitForWelcomeMessage();

		const userMessage = "What are the latest AI trends?";
		await augurPage.sendMessage(userMessage);

		// Verify user message appears in chat
		await expect(page.getByText(userMessage)).toBeVisible();
	});

	test("shows loading indicator while waiting for response", async ({
		page,
	}) => {
		// Mock with delay to observe loading state
		await page.route(CONNECT_RPC_PATHS.augurStreamChat, async (route) => {
			await new Promise((resolve) => setTimeout(resolve, 500));
			await fulfillConnectStream(route, CONNECT_AUGUR_STREAM_MESSAGES);
		});

		await augurPage.goto();
		await augurPage.waitForWelcomeMessage();

		await augurPage.sendMessage("Test question");

		// Loading indicator should appear
		await expect(augurPage.loadingIndicator).toBeVisible();
	});

	test("displays AI response after sending message", async ({ page }) => {
		await page.route(CONNECT_RPC_PATHS.augurStreamChat, async (route) => {
			await fulfillConnectStream(route, CONNECT_AUGUR_STREAM_MESSAGES);
		});

		await augurPage.goto();
		await augurPage.waitForWelcomeMessage();

		await augurPage.sendMessage("What are the latest AI trends?");

		// Wait for response
		await augurPage.waitForResponse();

		// Verify response appears (content from CONNECT_AUGUR_STREAM_MESSAGES)
		await expect(page.getByText(/based on your recent feeds/i)).toBeVisible({
			timeout: 10000,
		});
	});

	test("disables input while processing", async ({ page }) => {
		// Mock with delay
		await page.route(CONNECT_RPC_PATHS.augurStreamChat, async (route) => {
			await new Promise((resolve) => setTimeout(resolve, 1000));
			await fulfillConnectStream(route, CONNECT_AUGUR_STREAM_MESSAGES);
		});

		await augurPage.goto();
		await augurPage.waitForWelcomeMessage();

		await augurPage.sendMessage("Test");

		// Input should be disabled while loading
		const isDisabled = await augurPage.isInputDisabled();
		expect(isDisabled).toBe(true);
	});

	test("handles error gracefully", async ({ page }) => {
		// Mock error response
		await page.route(CONNECT_RPC_PATHS.augurStreamChat, async (route) => {
			await route.fulfill({
				status: 500,
				contentType: "application/json",
				body: JSON.stringify({ code: "internal", message: "Server error" }),
			});
		});

		await augurPage.goto();
		await augurPage.waitForWelcomeMessage();

		await augurPage.sendMessage("Test question");

		// Should show error message
		await expect(
			page.getByText("Could not get an answer. Your question is still here."),
		).toBeVisible({ timeout: 10000 });
	});
});

test.describe("Desktop Augur Chat - IME Input", () => {
	test("does not send message when Enter is pressed during IME composition", async ({
		page,
	}) => {
		const augurPage = new DesktopAugurPage(page);

		// Track if any API request was made
		let apiCalled = false;
		await page.route(CONNECT_RPC_PATHS.augurStreamChat, async (route) => {
			apiCalled = true;
			await fulfillConnectStream(route, CONNECT_AUGUR_SIMPLE_RESPONSE);
		});

		await augurPage.goto();
		await augurPage.waitForWelcomeMessage();

		// Fill input with Japanese text
		await augurPage.chatInput.fill("こんにちは");

		// Simulate IME composition: dispatch keydown with isComposing: true
		await augurPage.chatInput.evaluate((textarea) => {
			// Dispatch compositionstart to indicate IME is active
			textarea.dispatchEvent(
				new CompositionEvent("compositionstart", { bubbles: true }),
			);

			// Dispatch Enter keydown with isComposing: true (simulating IME confirmation)
			const event = new KeyboardEvent("keydown", {
				key: "Enter",
				code: "Enter",
				bubbles: true,
				cancelable: true,
			});
			Object.defineProperty(event, "isComposing", { value: true });
			textarea.dispatchEvent(event);
		});

		// Must NOT send within a 500 ms observation window
		await expect(
			page.waitForRequest(CONNECT_RPC_PATHS.augurStreamChat, { timeout: 500 }),
		).rejects.toThrow(/Timeout 500ms exceeded/);

		// API should NOT have been called
		expect(apiCalled).toBe(false);

		// Text should still be in the input
		await expect(augurPage.chatInput).toHaveValue("こんにちは");

		// User message should NOT appear in thread
		const userMessages = page.locator('[data-role="user"]');
		await expect(userMessages).toHaveCount(0);
	});

	test("sends message when Enter is pressed after IME composition ends", async ({
		page,
	}) => {
		const augurPage = new DesktopAugurPage(page);

		await page.route(CONNECT_RPC_PATHS.augurStreamChat, async (route) => {
			await fulfillConnectStream(route, CONNECT_AUGUR_SIMPLE_RESPONSE);
		});

		await augurPage.goto();
		await augurPage.waitForWelcomeMessage();

		// Fill input with Japanese text
		await augurPage.chatInput.fill("こんにちは");

		// Press Enter normally (after IME composition ends, isComposing is false)
		await augurPage.chatInput.press("Enter");

		// User message should appear in chat
		await expect(page.getByText("こんにちは")).toBeVisible();
	});
});

test.describe("Desktop Augur Chat - Conversation", () => {
	test("maintains conversation history", async ({ page }) => {
		const augurPage = new DesktopAugurPage(page);

		await page.route(CONNECT_RPC_PATHS.augurStreamChat, async (route) => {
			await fulfillConnectStream(route, CONNECT_AUGUR_SIMPLE_RESPONSE);
		});

		await augurPage.goto();
		await augurPage.waitForWelcomeMessage();

		// Send first message
		await augurPage.sendMessage("First question");
		await augurPage.waitForResponse();

		// Verify both user question and response are visible
		await expect(page.getByText("First question")).toBeVisible();
		await expect(page.getByText("Response to your question")).toBeVisible();

		// Send second message
		await augurPage.sendMessage("Second question");
		await augurPage.waitForResponse();

		// All messages should still be visible
		await expect(page.getByText("First question")).toBeVisible();
		await expect(page.getByText("Second question")).toBeVisible();
	});
});
