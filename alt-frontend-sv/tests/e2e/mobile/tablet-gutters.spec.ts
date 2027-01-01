import { expect, test } from "../fixtures/pomFixtures";
import { gotoMobileRoute } from "../helpers/navigation";
import { THEME_UNOPENED_ID } from "../infra/data/themes";

const SIZES = [
	{ width: 820, height: 1180 },
	{ width: 851, height: 393 },
];

const PATHS = [
	"feeds",
	"feeds/favorites",
	"feeds/visual-preview",
	"feeds/viewed",
	"search",
	"feeds/search",
	"feeds/swipe/visual-preview",
	"articles/by-tag?tag=example",
	"today",
	"menu",
	"knowledge",
	"knowledge/takeaways",
	"augur/history",
	"acolyte",
	"feeds/tag-trail",
	"feeds/tag-verse",
	"dashboard",
	"admin/knowledge-home",
	"recap",
	"recap/cards",
	"recap/morning-letter",
	"stats",
	"recap/job-status",
	"admin/monitor",
	"eval-dashboard",
	"acolyte/reports/rpt-gutter",
	`knowledge/themes/${THEME_UNOPENED_ID}`,
	"augur",
	"settings/feeds",
	"settings/notifications",
	"acolyte/new",
	"articles/01938e82-7c00-7a7b-9b10-000000000001?url=https%3A%2F%2Fexample.com%2Fa&title=A",
];

for (const viewport of SIZES) {
	for (const path of PATHS) {
		test(`/${path} keeps its margins without the sidebar at ${viewport.width}px`, async ({
			page,
		}) => {
			await page.setViewportSize(viewport);
			await page.route("**/*AcolyteService/GetReport", (route) =>
				route.fulfill({
					json: {
						report: {
							reportId: "rpt-gutter",
							title: "Margins",
							reportType: "weekly_briefing",
							currentVersion: 1,
							createdAt: "2026-05-05T06:05:39Z",
						},
						sections: [],
					},
				}),
			);
			await page.route("**/*AcolyteService/ListReportVersions", (route) =>
				route.fulfill({ json: { versions: [] } }),
			);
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
