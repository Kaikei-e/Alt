import { CONNECT_RPC_PATHS } from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import { LONG_LIBRARY, scrollToRow, topRow } from "../../helpers/topRow";
import { fulfillJson } from "../../utils/mockHelpers";

test("narrowing with the focus in the panel keeps the list on the same row", async ({
	page,
}) => {
	await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
		fulfillJson(route, LONG_LIBRARY),
	);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto("./feeds");
	await expect(page.getByTestId("feed-card-container")).toHaveCount(40);
	await scrollToRow(page, 6);
	await page
		.getByRole("region", { name: "Selected article" })
		.getByRole("button", { name: "Read", exact: true })
		.focus();
	const before = await topRow(page);
	expect(before?.name).toBe("Feed: Row 7");

	await page.setViewportSize({ width: 820, height: 800 });

	await expect.poll(async () => (await topRow(page))?.name).toBe(before?.name);
	await expect(
		page.getByRole("button", { name: "Open Row 1", exact: true }),
	).toBeFocused();
});
