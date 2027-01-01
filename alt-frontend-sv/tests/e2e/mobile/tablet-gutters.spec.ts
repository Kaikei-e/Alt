import { expect, test } from "../fixtures/pomFixtures";
import { gotoMobileRoute } from "../helpers/navigation";

const SIZES = [
	{ width: 820, height: 1180 },
	{ width: 851, height: 393 },
];

for (const viewport of SIZES) {
	for (const path of [
		"feeds",
		"feeds/favorites",
		"feeds/viewed",
		"feeds/swipe/visual-preview",
		"search",
		"feeds/search",
		"articles/by-tag?tag=example",
	]) {
		test(`/${path} keeps its margins without the sidebar at ${viewport.width}px`, async ({
			page,
		}) => {
			await page.setViewportSize(viewport);
			await gotoMobileRoute(page, path);
			const box = await page.getByRole("heading", { level: 1 }).boundingBox();
			expect(box?.x).toBeGreaterThanOrEqual(16);
			const width = await page.evaluate(
				() => document.documentElement.scrollWidth,
			);
			expect(width).toBeLessThanOrEqual(viewport.width);
		});
	}
}
