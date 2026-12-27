import { setTimeout } from "node:timers/promises";
import type { Locator } from "@playwright/test";
import { expect, test } from "../../fixtures/pomFixtures";
import { fulfillJson } from "../../utils/mockHelpers";

const AUGUR_RPC = "**/api/v2/alt.augur.v2.AugurService";

async function middleOf(locator: Locator): Promise<{ x: number; y: number }> {
	const box = await locator.boundingBox();
	if (!box) throw new Error("not on screen");
	return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
}

// The confirmation opens over the list, so for some row a double tap lands on
// its "Delete" button.
test("a double tap on a row under the confirmation deletes nothing", async ({
	page,
}) => {
	const deleted: string[] = [];
	await page.route(`${AUGUR_RPC}/ListConversations`, (route) =>
		fulfillJson(route, {
			conversations: Array.from({ length: 20 }, (_, i) => ({
				id: `conv-${i}`,
				title: `Conversation number ${i}`,
				lastMessagePreview: "A stored answer.",
				messageCount: 2,
			})),
			nextPageToken: "",
		}),
	);
	await page.route(`${AUGUR_RPC}/DeleteConversation`, async (route) => {
		deleted.push((route.request().postDataJSON() as { id: string }).id);
		await fulfillJson(route, {});
	});
	await page.goto("./augur/history");

	const row = page.getByRole("button", { name: "Delete conversation" }).nth(9);
	const dialog = page.getByRole("dialog");
	const confirm = dialog.getByRole("button", { name: "Delete" });
	await row.click();
	await confirm.click({ trial: true });
	const confirmAt = await middleOf(confirm);
	await dialog.getByRole("button", { name: "Cancel" }).click();
	await expect(dialog).toBeHidden();

	const rowAt = await middleOf(row);
	await page.evaluate((dy) => window.scrollBy(0, dy), rowAt.y - confirmAt.y);
	const tapAt = await middleOf(row);
	expect(Math.abs(tapAt.y - confirmAt.y)).toBeLessThan(2);
	await page.touchscreen.tap(tapAt.x, tapAt.y);
	await setTimeout(200);
	await page.touchscreen.tap(tapAt.x, tapAt.y);

	await expect(confirm).toBeEnabled();
	await expect(dialog).toBeVisible();
	expect(deleted).toEqual([]);

	await confirm.click();
	await expect.poll(() => deleted).toEqual(["conv-9"]);
});
