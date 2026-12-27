import { CONNECT_RPC_PATHS } from "../fixtures/mockData";
import { expect, test } from "../fixtures/pomFixtures";

const FONT_STYLESHEET = "https://fonts.googleapis.com/**";

test("a page is painted before the font stylesheet arrives, which still applies afterwards", async ({
	page,
}) => {
	const stylesheet = Promise.withResolvers<void>();
	let requested = false;
	await page.route(FONT_STYLESHEET, async (route) => {
		requested = true;
		await stylesheet.promise;
		await route.fulfill({
			contentType: "text/css",
			body: ":root { --font-stylesheet: applied; }",
		});
	});

	await page.goto("./today", { waitUntil: "commit" });

	await expect.poll(() => requested).toBe(true);
	await expect
		.poll(() =>
			page.evaluate(
				() => performance.getEntriesByName("first-contentful-paint").length,
			),
		)
		.toBe(1);
	const applied = () =>
		page.evaluate(() =>
			getComputedStyle(document.documentElement).getPropertyValue(
				"--font-stylesheet",
			),
		);
	expect(await applied()).toBe("");

	stylesheet.resolve();
	await expect.poll(applied).toBe("applied");
});

for (const { screen, list, waiting } of [
	{
		screen: "./today",
		list: "**/api/v2/alt.reading.v1.ReadingService/GetReadTodayQueue",
		waiting: "Loading queue...",
	},
	{
		screen: "./feeds/visual-preview",
		list: CONNECT_RPC_PATHS.getAllFeeds,
		waiting: /Retrieving dispatches/,
	},
]) {
	test(`${screen} asks for its list before its scripts arrive, and only once`, async ({
		page,
	}) => {
		const scripts = Promise.withResolvers<void>();
		await page.route("**/_app/immutable/**/*.js", async (route) => {
			await scripts.promise;
			await route.continue();
		});
		let asked = 0;
		await page.route(list, async (route) => {
			// The Gallery goes on to its second page by itself when the first is short.
			if (!route.request().postDataJSON().cursor) asked += 1;
			await route.continue();
		});
		let extraTrips = 0;
		await page.route("**/__data.json*", async (route) => {
			extraTrips += 1;
			await route.continue();
		});

		await page.goto(screen, { waitUntil: "commit" });
		await expect.poll(() => asked).toBe(1);

		scripts.resolve();
		await expect(page.locator("body")).toHaveClass(/hydrated/);
		await expect(page.getByText(waiting)).toHaveCount(0);
		expect(asked).toBe(1);
		expect(extraTrips).toBe(0);
	});
}

test.describe("Today drawn by the server", () => {
	// Hours ahead of or behind the server's clock, so one of the two is on another day.
	for (const timezoneId of ["Pacific/Kiritimati", "Pacific/Pago_Pago"]) {
		test.describe(timezoneId, () => {
			test.use({ timezoneId });

			test("ends up with the reader's own date", async ({ page }) => {
				await page.goto("./today");
				await expect(page.locator("body")).toHaveClass(/hydrated/);
				const today = await page.evaluate(() =>
					new Date().toLocaleDateString("en-US", {
						weekday: "long",
						year: "numeric",
						month: "long",
						day: "numeric",
					}),
				);
				await expect(page.getByText(today)).toBeVisible();
			});
		});
	}

	test("says it is loading, not that nothing is queued", async ({ page }) => {
		const html = await (await page.request.get("./today")).text();
		expect(html).toContain("Loading queue...");
		expect(html).not.toContain("Nothing queued.");
	});
});
