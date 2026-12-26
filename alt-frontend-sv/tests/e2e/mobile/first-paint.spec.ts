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
