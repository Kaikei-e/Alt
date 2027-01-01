import { CONNECT_RPC_PATHS } from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import { gotoMobileRoute } from "../../helpers/navigation";
import {
	LONG_LIBRARY,
	scrollPage,
	scrollToRow,
	topRow,
} from "../../helpers/topRow";
import { fulfillJson } from "../../utils/mockHelpers";

// An iPad Air on either side of the 64rem breakpoint, where the rows change height.
const PORTRAIT = { width: 820, height: 1180 };
const LANDSCAPE = { width: 1180, height: 820 };

test("the Library stays on the same row while a tablet is turned and back", async ({
	page,
}) => {
	await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
		fulfillJson(route, LONG_LIBRARY),
	);
	await page.setViewportSize(LANDSCAPE);
	await gotoMobileRoute(page, "feeds");
	await expect(page.getByTestId("feed-card-container")).toHaveCount(40);
	await scrollToRow(page, 6);
	const before = await topRow(page);
	expect(before?.name).toBe("Feed: Row 7");

	for (const size of [PORTRAIT, LANDSCAPE, PORTRAIT, LANDSCAPE]) {
		await page.setViewportSize(size);
		// The same row, within a pixel or two: rows of another height land on other fractions.
		await expect
			.poll(async () => {
				const now = await topRow(page);
				return now && { name: now.name, moved: Math.abs(now.top) > 2 };
			})
			.toEqual({ name: before?.name, moved: false });
	}
});

test("the Gallery is back on the same tile after a tablet is turned and back", async ({
	page,
}) => {
	for (const path of [
		CONNECT_RPC_PATHS.getAllFeeds,
		CONNECT_RPC_PATHS.getUnreadFeeds,
	]) {
		await page.route(path, (route) => fulfillJson(route, LONG_LIBRARY));
	}
	await page.setViewportSize(LANDSCAPE);
	await gotoMobileRoute(page, "feeds/visual-preview");
	const tiles = page.locator('[data-testid="gallery-grid"] > *');
	await expect(tiles).toHaveCount(40);
	await scrollPage(page, 600);
	const first = () =>
		tiles.evaluateAll((all) => {
			const index = all.findIndex((t) => t.getBoundingClientRect().bottom > 1);
			const top = all[index]?.getBoundingClientRect().top ?? 0;
			return { index, top: Math.round(top / 4) };
		});
	const before = await first();
	const held = tiles.nth(before.index);

	for (let turn = 0; turn < 2; turn++) {
		await page.setViewportSize(PORTRAIT);
		await expect(held).toBeInViewport();
		await page.setViewportSize(LANDSCAPE);
		await expect.poll(first).toEqual(before);
	}
});
