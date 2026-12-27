import { CONNECT_RPC_PATHS } from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import { fulfillConnectStream, fulfillJson } from "../../utils/mockHelpers";

const GET_CONVERSATION_PATH =
	"**/api/v2/alt.augur.v2.AugurService/GetConversation";
const QUESTION = "What changed in AI chips today?";
const ANSWER = "Inference chips got cheaper.";

/**
 * The address bar used to change without the history entry behind it, so coming
 * back from a source opened `/augur?q=…` again: the thread was gone and the
 * question was sent, and stored, a second time.
 */
test("coming back from a source shows the conversation without asking again", async ({
	page,
}) => {
	let asked = 0;
	await page.route(CONNECT_RPC_PATHS.augurStreamChat, async (route) => {
		asked++;
		await fulfillConnectStream(route, [
			{ kind: "meta", meta: { conversationId: "conv-9", citations: [] } },
			{ kind: "delta", delta: ANSWER },
			{ kind: "done", done: { answer: ANSWER, citations: [] } },
		]);
	});
	await page.route(GET_CONVERSATION_PATH, (route) =>
		fulfillJson(route, {
			id: "conv-9",
			title: QUESTION,
			messages: [
				{ role: "user", content: QUESTION },
				{ role: "assistant", content: ANSWER },
			],
		}),
	);

	await page.goto(`./augur?q=${encodeURIComponent(QUESTION)}`);
	await expect(page.getByText(ANSWER)).toBeVisible();
	await expect(page).toHaveURL(/\/augur\/conv-9$/);

	await page.getByRole("link", { name: "History", exact: true }).click();
	await expect(page).toHaveURL(/\/augur\/history$/);
	await page.goBack();

	await expect(page).toHaveURL(/\/augur\/conv-9$/);
	await expect(page.getByText(QUESTION)).toBeVisible();
	await expect(page.getByText(ANSWER)).toBeVisible();
	expect(asked).toBe(1);

	await page.getByRole("link", { name: "Ask Augur", exact: true }).click();
	await expect(page.getByText(ANSWER)).toBeHidden();
	await expect(page).toHaveURL(/\/augur$/);
	expect(asked).toBe(1);
});
