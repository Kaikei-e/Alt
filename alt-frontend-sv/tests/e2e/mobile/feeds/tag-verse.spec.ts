import { expect, test } from "../../fixtures/pomFixtures";
import { fulfillJson } from "../../utils/mockHelpers";

test.describe("Mobile Tag Verse", () => {
	test("lists the tags, without loading the 3D view, and opens one", async ({
		page,
	}) => {
		await page.route(
			"**/alt.articles.v2.ArticleService/FetchTagCloud",
			(route) =>
				fulfillJson(route, {
					tags: [{ tagName: "wasm", articleCount: 24, clusterId: 1 }],
					edges: [],
				}),
		);
		await page.goto("./feeds/tag-verse");

		await expect(
			page.getByRole("heading", { level: 1, name: "Tag Verse" }),
		).toBeVisible();
		await expect(page.locator("canvas")).toHaveCount(0);
		await page.getByRole("link", { name: "wasm, 24 articles" }).click();
		await expect(page).toHaveURL(/articles\/by-tag\?tag=wasm/);
	});
});
