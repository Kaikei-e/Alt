import {
	CONNECT_MORNING_LETTER_STREAM_MESSAGES,
	CONNECT_RPC_PATHS,
} from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import {
	fulfillConnectError,
	fulfillConnectStream,
	fulfillJson,
} from "../../utils/mockHelpers";

test.describe("Mobile Morning Letter", () => {
	test.beforeEach(async ({ page }) => {
		// Mock GetLatestLetter — +page.ts load calls this on navigation
		// Return Connect-RPC NotFound error format
		await page.route(
			CONNECT_RPC_PATHS.morningLetterGetLatest,
			async (route) => {
				await route.fulfill({
					status: 404,
					contentType: "application/json",
					body: JSON.stringify({ code: "not_found", message: "no letter" }),
				});
			},
		);
		await page.route(CONNECT_RPC_PATHS.morningLetterStreamChat, (route) =>
			fulfillConnectStream(route, CONNECT_MORNING_LETTER_STREAM_MESSAGES),
		);
	});

	test("chat interface renders", async ({ mobileMorningLetterPage }) => {
		await mobileMorningLetterPage.goto();
		await mobileMorningLetterPage.waitForChatReady();
		await expect(mobileMorningLetterPage.chatInput).toBeVisible();
	});

	test("welcome message is visible", async ({ mobileMorningLetterPage }) => {
		await mobileMorningLetterPage.goto();
		await mobileMorningLetterPage.waitForChatReady();
		await expect(mobileMorningLetterPage.welcomeMessage).toBeVisible();
	});

	test("opens the previous edition from the Since yesterday band", async ({
		page,
		mobileMorningLetterPage,
	}) => {
		await page.route(CONNECT_RPC_PATHS.morningLetterGetLatest, (route) =>
			fulfillJson(route, {
				letter: {
					id: "letter-2026-04-07",
					targetDate: "2026-04-07",
					body: {
						lead: "Databases got smaller.",
						previousLetterRef: { targetDate: "2026-04-06" },
					},
				},
			}),
		);
		await page.route(CONNECT_RPC_PATHS.morningLetterGetByDate, (route) =>
			fulfillJson(route, {
				letter: {
					id: "letter-2026-04-06",
					targetDate: "2026-04-06",
					body: { lead: "Linkers got quicker." },
				},
			}),
		);
		await mobileMorningLetterPage.goto();
		await page.getByRole("button", { name: /^2026-04-06/ }).click();

		await expect(page.getByText("Linkers got quicker.")).toBeVisible();
		await expect(page.getByText("Databases got smaller.")).toHaveCount(0);
	});

	test("announces a failed generation next to a button that can be tapped", async ({
		page,
		mobileMorningLetterPage,
	}) => {
		await page.route(CONNECT_RPC_PATHS.morningLetterRegenerate, (route) =>
			fulfillConnectError(route, "upstream"),
		);
		await mobileMorningLetterPage.goto();
		const generate = page.getByRole("button", {
			name: "Generate today's letter",
		});
		await generate.click();

		await expect(
			page.getByText("Could not generate the letter. Please try again."),
		).toBeVisible();
		expect
			.soft((await generate.boundingBox())?.height)
			.toBeGreaterThanOrEqual(44);
		await expect(
			page.getByRole("alert").filter({ hasText: "Could not generate" }),
		).toBeVisible();
	});

	test("send message triggers streaming response", async ({
		page,
		mobileMorningLetterPage,
	}) => {
		await mobileMorningLetterPage.goto();
		await mobileMorningLetterPage.waitForChatReady();

		await mobileMorningLetterPage.sendMessage("What happened today?");

		// Should show thinking state or response
		await expect(
			mobileMorningLetterPage.thinkingIndicator
				.or(page.getByText(/past 24 hours/i))
				.first(),
		).toBeVisible({ timeout: 10000 });
	});
});
