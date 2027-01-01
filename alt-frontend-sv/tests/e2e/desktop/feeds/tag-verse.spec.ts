import { expect, test } from "../../fixtures/pomFixtures";
import { fulfillJson } from "../../utils/mockHelpers";

test.describe("Desktop Tag Verse", () => {
	test("renders Tag Verse page title", async ({ page }) => {
		await page.goto("./feeds/tag-verse");
		await page.waitForLoadState("domcontentloaded");

		// Page title should contain "Tag Verse"
		await expect(page).toHaveTitle(/Tag Verse/);
	});

	test("shows tag verse screen on desktop viewport", async ({ page }) => {
		await page.goto("./feeds/tag-verse");
		await page.waitForLoadState("domcontentloaded");

		// Desktop viewport should show the TagVerseScreen component
		// Not redirected to /home
		expect(page.url()).toContain("tag-verse");
		await page.getByRole("button", { name: "Show as a list" }).click();
		await expect(page.getByLabel("Find a tag")).toBeVisible();
	});
});

test("a turn to portrait and back keeps the tag, asks once, and does fetch three.js", async ({
	page,
}) => {
	let asked = 0;
	await page.route(
		"**/alt.articles.v2.ArticleService/FetchTagCloud",
		(route) => {
			asked++;
			return fulfillJson(route, {
				tags: [{ tagName: "wasm", articleCount: 24, clusterId: 1 }],
				edges: [],
			});
		},
	);
	const scripts: Promise<string>[] = [];
	page.on("response", (response) => {
		if (response.url().endsWith(".js")) scripts.push(response.text());
	});
	await page.setViewportSize({ width: 1180, height: 820 });
	await page.goto("./feeds/tag-verse");
	await page.getByRole("button", { name: "Show as a list" }).click();
	await page.getByRole("button", { name: "wasm, 24 articles" }).click();
	const heading = page.getByRole("heading", { level: 2, name: "wasm" });
	await expect(heading).toBeVisible();

	await page.setViewportSize({ width: 820, height: 1180 });
	await expect(
		page.getByRole("link", { name: "wasm, 24 articles" }),
	).toBeVisible();
	await page.setViewportSize({ width: 1180, height: 820 });

	await expect(heading).toBeVisible();
	await expect(
		page.getByRole("button", { name: "Hide the list" }),
	).toBeVisible();
	expect(asked).toBe(1);
	// The control for the phone's check: this string is in the chunk it must not fetch.
	const fetched = await Promise.all(scripts);
	expect(fetched.some((body) => body.includes("THREE.WebGLRenderer"))).toBe(
		true,
	);
});
