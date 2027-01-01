import { expect, test } from "../../fixtures/pomFixtures";
import { fulfillJson } from "../../utils/mockHelpers";

const AUGUR_RPC = "**/api/v2/alt.augur.v2.AugurService";

// Asking on another row closes the open question, and that row slides up under the finger.
test("a double tap that moves the question under the finger deletes nothing", async ({
	page,
}) => {
	await page.clock.install();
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

	const rowDelete = (n: number) =>
		page.getByRole("button", {
			name: `Delete conversation: Conversation number ${n}`,
			exact: true,
		});
	const confirm = page
		.getByRole("group", { name: "Delete this conversation?" })
		.getByRole("button", { name: "Delete conversation" });
	await rowDelete(8).tap();
	await rowDelete(9).tap();
	await confirm.tap();
	expect(deleted).toEqual([]);

	await page.clock.fastForward(600);
	await confirm.tap();
	await expect.poll(() => deleted).toEqual(["conv-9"]);
});
