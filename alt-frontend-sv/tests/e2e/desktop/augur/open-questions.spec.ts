import { CONNECT_RPC_PATHS } from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import { fulfillConnectStream, fulfillJson } from "../../utils/mockHelpers";

const READING = "**/api/v2/alt.reading.v1.ReadingService";
const question = (id: string, note: string) => ({
	annotation: {
		annotationId: id,
		articleId: "11111111-1111-4111-8111-111111111111",
		stance: "ANNOTATION_STANCE_QUESTION",
		note,
		createdAt: "2026-01-05T00:00:00Z",
	},
	articleTitle: "Stopping plugins",
});

// A question from the list starts its own conversation, also from inside another one, and is asked once.
test("asks a saved question and resolves it", async ({ page }) => {
	const asked: string[] = [];
	await page.route(CONNECT_RPC_PATHS.augurStreamChat, async (route) => {
		asked.push(route.request().postData() ?? "");
		await fulfillConnectStream(route, [
			{ kind: "meta", meta: { conversationId: `conv-${asked.length}` } },
			{ kind: "done", done: { answer: "Because.", citations: [] } },
		]);
	});
	await page.route(`${READING}/ListTakeaways`, (route) =>
		fulfillJson(route, {
			items: [question("q-1", "Why both?"), question("q-2", "Where to split?")],
		}),
	);
	let resolved = "";
	await page.route(`${READING}/ResolveTakeawayQuestion`, (route) => {
		resolved = route.request().postData() ?? "";
		return fulfillJson(route, {});
	});

	await page.clock.install();
	await page.goto("./augur");
	await page.getByRole("link", { name: /Why both/ }).click();
	await expect(page).toHaveURL(/\/augur\/conv-1\?takeaway=q-1$/);
	await expect(page.getByText("Because.")).toBeVisible();

	await page.getByRole("link", { name: /Where to split/ }).click();
	await expect(page).toHaveURL(/\/augur\/conv-2\?takeaway=q-2$/);
	await expect(page.getByRole("heading", { name: "Why both?" })).toHaveCount(0);

	await page.getByRole("button", { name: "Resolve question" }).click();
	await page.getByRole("textbox", { name: "Resolution note" }).fill("Split.");
	// Save ignores a press that may be the tail of the one that opened the form.
	await page.clock.fastForward(600);
	await page.getByRole("button", { name: "Save" }).click();

	await expect(page.getByText("Question resolved.")).toBeVisible();
	expect(resolved).toContain("q-2");
	expect(asked).toHaveLength(2);
	expect(asked[1]).toContain("Where to split?");
	expect(asked[1]).not.toContain("conv-1");
});
