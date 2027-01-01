import type { Page, Route } from "@playwright/test";
import {
	buildResolveOgImagesResponse,
	CONNECT_RPC_PATHS,
} from "../fixtures/mockData";
import { expect, test } from "../fixtures/pomFixtures";

const QUESTION = "How do these two reports disagree?";
const PIXEL = Buffer.from(
	"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
	"base64",
);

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
		const screens = [
			{ name: "Gallery", path: "/feeds/visual-preview" },
			{ name: "Themes", path: "/knowledge" },
			{ name: "Today", path: "/today" },
		];
		await page.goto("/today");
		await started(page);

		for (const { name, path } of [...screens, ...screens]) {
			await deploy(page);
			const documents = documentsRequested(page);

			await nav(page, name).tap();

			await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
			await started(page);
			expect(documents).toEqual([path]);
		}
	});

	test("a deploy right after the start leaves no error behind", async ({
		page,
	}) => {
		let missed = 0;
		await page.route("**/_app/immutable/**/*.js", async (route) => {
			const isStarted = await page.evaluate(() =>
				document.body?.classList.contains("hydrated"),
			);
			if (!isStarted) return route.fallback();
			missed += 1;
			return answerAsMissing(route);
		});
		await page.goto("/today");
		await started(page);

		// What the page fetches ahead for its buttons; the fixture fails on an uncaught exception.
		await expect.poll(() => missed).toBeGreaterThan(0);
		await expect(
			page.getByRole("heading", { level: 1, name: "Today" }),
		).toBeVisible();
	});

	test("a button still does its work after a deploy", async ({ page }) => {
		await page.route("**/alt.feeds.v2.FeedService/GetFavoriteFeeds", (route) =>
			route.fulfill({
				json: {
					data: [
						{
							id: "clipping-1",
							title: "Example Clipping",
							description: "An example.",
							link: "https://example.com/clipping",
							createdAt: "2026-12-01T00:00:00Z",
						},
					],
					nextCursor: "",
					hasMore: false,
				},
			}),
		);
		const removed: string[] = [];
		await page.route("**/alt.rss.v2.RSSService/RemoveFavoriteFeed", (route) => {
			removed.push(route.request().postDataJSON().url);
			return route.fulfill({ json: { message: "ok" } });
		});
		await page.goto("/feeds/favorites");
		await started(page);
		await deploy(page);
		const documents = documentsRequested(page);

		await page.getByRole("button", { name: /^Remove from Favorites/ }).tap();

		await expect.poll(() => removed).toEqual(["https://example.com/clipping"]);
		await expect(page.getByText("Example Clipping")).toBeHidden();
		expect(documents).toEqual([]);
	});

	test("pictures still appear while scrolling after a deploy", async ({
		page,
	}) => {
		const tiles = Array.from({ length: 16 }, (_, index) => ({
			id: `tile-${index}`,
			feedId: `feed-${index}`,
			title: `Gallery Story ${index}`,
			description: "An example.",
			link: `https://example.com/story-${index}`,
			createdAt: "2026-12-01T00:00:00Z",
			ogImageProxyUrl: index < 15 ? "/v1/images/proxy/known/example" : "",
		}));
		await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
			route.fulfill({
				json: { data: tiles, nextCursor: "", hasMore: false },
			}),
		);
		await page.route(CONNECT_RPC_PATHS.resolveOgImages, (route) =>
			route.fulfill({
				json: buildResolveOgImagesResponse({
					resolved: route.request().postDataJSON().feedIds,
				}),
			}),
		);
		await page.route("**/v1/images/proxy/**", (route) =>
			route.fulfill({ contentType: "image/png", body: PIXEL }),
		);
		await page.goto("/feeds/visual-preview");
		await started(page);
		const last = page.getByRole("button", { name: "Open Gallery Story 15" });
		await expect(last).toBeAttached();
		await deploy(page);

		await last.scrollIntoViewIfNeeded();

		await expect(last.getByTestId("tile-image")).toBeVisible();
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

		test("makes as many attempts when several files of the screen are gone", async ({
			page,
		}) => {
			await page.route("**/_app/immutable/nodes/*.js", answerAsMissing);
			const documents = documentsRequested(page);

			await page.goto("/today", { waitUntil: "commit" });

			await expect(page.getByText("Internal error (client)")).toBeVisible();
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

		await expect(
			page.getByText("Could not get an answer. Your question is still here."),
		).toBeVisible();
		await expect(page.getByText("Your session has ended.")).toHaveCount(0);
	});

	test("keeps Search on the screen instead of leaving for the login page", async ({
		page,
	}) => {
		await page.goto("/search");
		await started(page);
		await page.route("**/api/**", refuse(401));
		const box = page.getByRole("searchbox");
		await box.fill("example");

		await box.press("Enter");

		await expect(page.getByText("Your session has ended.")).toBeVisible();
		expect(new URL(page.url()).pathname).toBe("/search");
	});
});
