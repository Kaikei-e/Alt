import type { Page, Route } from "@playwright/test";
import { expect, test } from "../fixtures/pomFixtures";

/**
 * A tab or an installed app stays open across deploys and past the end of the
 * session. These follow the reader through that same tab.
 */

const QUESTION = "How do these two reports disagree?";

function documentsRequested(page: Page): string[] {
	const paths: string[] = [];
	page.on("request", (request) => {
		if (
			request.isNavigationRequest() &&
			request.frame() === page.mainFrame() &&
			request.url().startsWith("http")
		) {
			paths.push(new URL(request.url()).pathname);
		}
	});
	return paths;
}

async function answerAsMissing(route: Route) {
	const missing = new URL(
		"/_app/immutable/nodes/gone.js",
		route.request().url(),
	);
	await route.fulfill({
		response: await route.fetch({ url: missing.href }),
	});
}

/** Until the next document, the open tab belongs to an earlier build. */
async function deploy(page: Page) {
	let outdated = true;
	page.on("request", (request) => {
		if (request.isNavigationRequest()) outdated = false;
	});
	await page.route("**/_app/version.json", (route) =>
		outdated ? route.fulfill({ json: { version: "next" } }) : route.fallback(),
	);
	await page.route("**/_app/immutable/**/*.js", (route) =>
		outdated ? answerAsMissing(route) : route.fallback(),
	);
}

async function started(page: Page) {
	await expect(page.locator("body.hydrated")).toBeAttached();
}

async function returnToTab(page: Page) {
	await page.evaluate(() => {
		document.dispatchEvent(new Event("visibilitychange", { bubbles: true }));
		window.dispatchEvent(new Event("focus"));
	});
}

const nav = (page: Page, name: string) =>
	page
		.getByRole("navigation", { name: "Main navigation" })
		.getByRole("link", { name });

test.describe("a tab that stays open across deploys", () => {
	test("every tap opens the tapped screen, however many deploys", async ({
		page,
	}) => {
		await page.goto("/today");
		await started(page);

		for (let i = 0; i < 5; i++) {
			await deploy(page);
			const documents = documentsRequested(page);

			await nav(page, "Gallery").tap();

			await expect(
				page.getByRole("heading", { level: 1, name: "Gallery" }),
			).toBeVisible();
			expect(documents).toEqual(["/feeds/visual-preview"]);
			await nav(page, "Today").tap();
			await expect(
				page.getByRole("heading", { level: 1, name: "Today" }),
			).toBeVisible();
		}
	});

	test("a new version leaves the screen alone until the reader moves on", async ({
		page,
	}) => {
		await page.goto("/augur");
		await started(page);
		const box = page.locator("#augur-input");
		await box.fill(QUESTION);
		const documents = documentsRequested(page);
		await page.route("**/_app/version.json", (route) =>
			route.fulfill({ json: { version: "next" } }),
		);

		const checked = page.waitForResponse("**/_app/version.json");
		await returnToTab(page);
		await checked;
		await page.evaluate(() => new Promise(requestAnimationFrame));

		expect(documents).toEqual([]);
		await expect(box).toHaveValue(QUESTION);

		await nav(page, "Today").tap();
		await expect(
			page.getByRole("heading", { level: 1, name: "Today" }),
		).toBeVisible();
		expect(documents).toEqual(["/today"]);

		await page.goto("/augur");
		await expect(box).toHaveValue(QUESTION);
	});

	test("a page whose first files are gone starts over by itself", async ({
		page,
	}) => {
		let first = true;
		await page.route("**/_app/immutable/entry/*.js", (route) =>
			first ? answerAsMissing(route) : route.fallback(),
		);
		const documents = documentsRequested(page);
		page.on("request", (request) => {
			if (request.isNavigationRequest()) first = documents.length < 2;
		});

		await page.goto("/today", { waitUntil: "commit" });

		await started(page);
		expect(documents).toEqual(["/today", "/today"]);
		expect(
			await page.evaluate(() =>
				sessionStorage.getItem("alt:chunk-reload-attempts"),
			),
		).toBeNull();
	});

	test.describe("a build that cannot start", () => {
		test.use({ allowedPageErrors: [/Failed to load module script/] });

		test("stops starting over after three attempts", async ({ page }) => {
			await page.route("**/_app/immutable/entry/*.js", answerAsMissing);
			const documents = documentsRequested(page);
			const gaveUp = page.waitForEvent("pageerror");

			await page.goto("/today", { waitUntil: "commit" });

			await gaveUp;
			expect(documents).toHaveLength(4);
		});
	});
});

test.describe("a tab that stays open past the end of the session", () => {
	const refuse = (status: number) => (route: Route) =>
		route.fulfill({
			status,
			json: { error: "refused", message: "Session validation failed" },
		});

	test("says so, leads back to the same screen and keeps the question", async ({
		page,
	}) => {
		await page.goto("/augur");
		await started(page);
		const box = page.locator("#augur-input");
		await box.fill(QUESTION);
		await page.route("**/api/**", refuse(401));

		await box.press("Enter");

		const notice = page.getByRole("alert");
		await expect(notice).toContainText("Your session has ended.");
		await expect(notice.getByRole("link", { name: "Sign in" })).toHaveAttribute(
			"href",
			"/login?return_to=%2Faugur",
		);
		await expect(box).toHaveValue(QUESTION);

		await page.unroute("**/api/**");
		await page.goto("/augur");
		await expect(box).toHaveValue(QUESTION);
		await expect(notice).toHaveCount(0);
	});

	test("is not confused with a server that asks to try again", async ({
		page,
	}) => {
		await page.goto("/augur");
		await started(page);
		await page.route("**/api/**", refuse(503));
		await page.locator("#augur-input").fill(QUESTION);

		await page.locator("#augur-input").press("Enter");

		await expect(page.getByText(/Please try again/)).toBeVisible();
		await expect(page.getByText("Your session has ended.")).toHaveCount(0);
	});

	test("keeps Search on the screen instead of leaving for the login page", async ({
		page,
	}) => {
		await page.goto("/search");
		await started(page);
		await page.route("**/api/**", refuse(401));
		const box = page.getByPlaceholder("Search everything...");
		await box.fill("example");

		await box.press("Enter");

		await expect(page.getByText("Your session has ended.")).toBeVisible();
		expect(new URL(page.url()).pathname).toBe("/search");
	});
});
