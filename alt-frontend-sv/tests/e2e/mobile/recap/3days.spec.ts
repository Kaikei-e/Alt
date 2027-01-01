import {
	CONNECT_RECAP_EMPTY_RESPONSE,
	CONNECT_RECAP_RESPONSE,
	CONNECT_RPC_PATHS,
} from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import { textContrast } from "../../helpers/a11y";
import { fulfillError, fulfillJson } from "../../utils/mockHelpers";

test.describe("Mobile 3-Day Recap", () => {
	test.beforeEach(async ({ page }) => {
		await page.route(CONNECT_RPC_PATHS.getThreeDayRecap, (route) =>
			fulfillJson(route, CONNECT_RECAP_RESPONSE),
		);
	});

	test("shows loading skeleton", async ({ page, mobile3DayRecapPage }) => {
		await page.route(CONNECT_RPC_PATHS.getThreeDayRecap, async (route) => {
			await new Promise((resolve) => setTimeout(resolve, 500));
			await fulfillJson(route, CONNECT_RECAP_RESPONSE);
		});

		await mobile3DayRecapPage.goto();
		await expect(mobile3DayRecapPage.skeletonContainer).toBeVisible();
	});

	test("displays recap content after loading", async ({
		page,
		mobile3DayRecapPage,
	}) => {
		await mobile3DayRecapPage.goto();
		await mobile3DayRecapPage.waitForRecapLoaded();

		// Content should be visible (no error)
		await expect(page.locator("body")).not.toContainText(
			"Could not load the recap.",
		);
	});

	test("shows empty state when no data", async ({
		page,
		mobile3DayRecapPage,
	}) => {
		await page.route(CONNECT_RPC_PATHS.getThreeDayRecap, (route) =>
			fulfillJson(route, CONNECT_RECAP_EMPTY_RESPONSE),
		);

		await mobile3DayRecapPage.goto();
		await mobile3DayRecapPage.waitForRecapLoaded();
		await expect(mobile3DayRecapPage.emptyState).toBeVisible({ timeout: 5000 });
	});

	test("shows error with retry button", async ({
		page,
		mobile3DayRecapPage,
	}) => {
		await page.route(CONNECT_RPC_PATHS.getThreeDayRecap, (route) =>
			fulfillError(route, "Server error", 500),
		);

		await mobile3DayRecapPage.goto();
		await mobile3DayRecapPage.waitForRecapLoaded();
		await expect(mobile3DayRecapPage.errorMessage).toBeVisible();
		await expect(mobile3DayRecapPage.retryButton).toBeVisible();
	});

	test("announces the error with a Retry that can be read and tapped", async ({
		page,
		mobile3DayRecapPage,
	}) => {
		await page.route(CONNECT_RPC_PATHS.getThreeDayRecap, (route) =>
			fulfillError(route, "Server error", 500),
		);
		await mobile3DayRecapPage.goto();

		await expect(mobile3DayRecapPage.retryButton).toBeVisible();
		expect
			.soft(await textContrast(mobile3DayRecapPage.retryButton))
			.toBeGreaterThanOrEqual(4.5);
		expect
			.soft((await mobile3DayRecapPage.retryButton.boundingBox())?.height)
			.toBeGreaterThanOrEqual(44);
		await expect(
			page.getByRole("alert").filter({ hasText: "Could not load the recap." }),
		).toBeVisible();
	});

	test("retry re-fetches data", async ({ page, mobile3DayRecapPage }) => {
		let requestCount = 0;
		await page.route(CONNECT_RPC_PATHS.getThreeDayRecap, async (route) => {
			requestCount++;
			if (requestCount === 1) {
				await fulfillError(route, "Server error", 500);
			} else {
				await fulfillJson(route, CONNECT_RECAP_RESPONSE);
			}
		});

		await mobile3DayRecapPage.goto();
		await expect(mobile3DayRecapPage.errorMessage).toBeVisible({
			timeout: 15000,
		});

		await mobile3DayRecapPage.retryButton.click();
		await expect(mobile3DayRecapPage.errorMessage).not.toBeVisible({
			timeout: 15000,
		});
	});

	test("a link to a recap search shows what it found, and leads back to the recap", async ({
		page,
	}) => {
		const words: string[] = [];
		await page.route(
			"**/alt.recap.v2.RecapService/SearchRecapsByTag",
			(route) => {
				const { query } = route.request().postDataJSON() as { query: string };
				words.push(query);
				return fulfillJson(route, {
					results: [
						{
							jobId: "job-1",
							genre: "Systems",
							windowDays: 3,
							executedAt: "2026-03-20T12:00:00Z",
							summary: `What happened with ${query}.`,
						},
					],
				});
			},
		);

		await page.goto("./recap?q=compilers");
		await expect(page.getByText("What happened with compilers.")).toBeVisible();

		await page.getByRole("textbox").fill("runtimes");
		await page.getByRole("textbox").press("Enter");
		await expect(page.getByText("What happened with runtimes.")).toBeVisible();
		await expect(page).toHaveURL(/\/recap\?q=runtimes$/);
		expect(words).toEqual(["compilers", "runtimes"]);

		await page.getByRole("button", { name: "Back to latest" }).click();
		await expect(page).toHaveURL(/\/recap$/);
		await expect(page.getByRole("textbox")).toHaveCount(0);
		await expect(page.getByTestId("recap-skeleton-container")).toHaveCount(0);
	});
});

test.describe("Mobile 3-Day Recap, by finger", () => {
	// Only Chromium takes real touches from a test, and only real touches scroll.
	test.skip(({ browserName }) => browserName !== "chromium");

	test("pulling back down through a topic keeps that topic", async ({
		page,
		mobile3DayRecapPage,
	}) => {
		const points = [1, 2, 3, 4, 5].map(
			(n) => `Point ${n}. ${"It goes on for a while. ".repeat(30)}`,
		);
		const genre = (name: string, title: string) => ({
			genre: name,
			summary: [title, ...points].join("\n"),
			bullets: points,
			articleCount: 2,
			clusterCount: 1,
		});
		await page.route(CONNECT_RPC_PATHS.getThreeDayRecap, (route) =>
			fulfillJson(route, {
				...CONNECT_RECAP_RESPONSE,
				genres: [genre("science", "The first topic"), genre("ai", "Second")],
			}),
		);
		await mobile3DayRecapPage.goto();
		const heading = page.getByRole("heading", { level: 2 }).first();
		await expect(heading).toHaveText("The first topic");
		await page
			.getByRole("button", { name: /^Show all points/ })
			.or(page.getByRole("button", { name: "Read in full" }))
			.click();
		await page.mouse.wheel(0, 600);
		const scrolled = () => page.evaluate(() => window.scrollY);
		await expect.poll(scrolled).toBeGreaterThan(300);
		const before = await scrolled();

		const cdp = await page.context().newCDPSession(page);
		const touch = (type: "touchStart" | "touchMove" | "touchEnd", y?: number) =>
			cdp.send("Input.dispatchTouchEvent", {
				type,
				touchPoints: y === undefined ? [] : [{ x: 200, y }],
			});
		// A start this near the top is what a cancelled pointer once read as a flick.
		await touch("touchStart", 100);
		for (let y = 130; y <= 400; y += 30) await touch("touchMove", y);
		await touch("touchEnd");

		await expect.poll(scrolled).toBeLessThan(before);
		// A card that left is still drawn while it flies.
		await expect(page.getByTestId("swipe-recap-card")).toHaveCount(1);
		await expect(heading).toHaveText("The first topic");
	});
});
