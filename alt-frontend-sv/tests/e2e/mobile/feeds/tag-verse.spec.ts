import { expect, test } from "../../fixtures/pomFixtures";
import { fulfillJson } from "../../utils/mockHelpers";

test.describe("Mobile Tag Verse", () => {
	test("lists the tags, without fetching three.js, and opens one", async ({
		page,
	}) => {
		const scripts: Promise<string>[] = [];
		page.on("response", (response) => {
			if (response.url().endsWith(".js")) scripts.push(response.text());
		});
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
		await expect(
			page.getByRole("link", { name: "wasm, 24 articles" }),
		).toBeVisible();
		const fetched = await Promise.all(scripts);
		expect(fetched.length).toBeGreaterThan(0);
		expect(
			fetched.filter((body) => body.includes("THREE.WebGLRenderer")),
		).toEqual([]);
		await page.getByRole("link", { name: "wasm, 24 articles" }).click();
		await expect(page).toHaveURL(/articles\/by-tag\?tag=wasm/);
	});
});
