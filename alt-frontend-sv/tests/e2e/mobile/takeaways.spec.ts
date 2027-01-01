import { expect, test } from "../fixtures/pomFixtures";
import { gotoMobileRoute } from "../helpers/navigation";
import {
	CONNECTIONS_ARTICLE_PATH,
	mockArticleWithConnections,
	mockRevisitRpcs,
} from "../helpers/takeaways";

test.describe("Takeaway revisit on /today (mobile)", () => {
	test("shows rows with factual reasons and links the count to the index", async ({
		page,
	}) => {
		await mockRevisitRpcs(page);
		await gotoMobileRoute(page, "today");

		const section = page.getByTestId("today-recall-section");
		await expect(section).toBeVisible();
		await expect(section.getByTestId("today-recall-row")).toHaveCount(3);
		await expect(section.getByText("saved 10 days ago")).toBeVisible();
		await expect(section.getByText("Question", { exact: true })).toBeVisible();
		await expect(section.getByText("open question")).toHaveCount(0);
		await expect(
			section.getByText('Related to "Chip supply chains"'),
		).toBeVisible();
		await expect(page.getByTestId("today-recall-count")).toHaveAttribute(
			"href",
			"/knowledge/takeaways",
		);
	});

	test("Hide removes the row once the call succeeds", async ({ page }) => {
		await page.clock.install();
		const state = await mockRevisitRpcs(page);
		await gotoMobileRoute(page, "today");

		const rows = page.getByTestId("today-recall-row");
		await expect(rows).toHaveCount(3);
		await expect(
			page.getByRole("heading", { name: "From the last 3 days" }),
		).toBeVisible();
		// Hide is held back on purpose for half a second after the recap arrives.
		await page.clock.fastForward(600);
		await rows
			.first()
			.getByRole("button", { name: /^Hide / })
			.click();
		await expect(rows).toHaveCount(2);
		expect(state.hideCalls).toEqual(["01938e82-7c00-7a7b-9b20-000000000001"]);
	});

	test("shows a quiet sentence and the count when nothing is due", async ({
		page,
	}) => {
		await mockRevisitRpcs(page, { dueItems: false });
		await gotoMobileRoute(page, "today");

		const section = page.getByTestId("today-recall-section");
		await expect(section).toBeVisible();
		await expect(section.getByText("Nothing to revisit today.")).toBeVisible();
		await expect(section.getByTestId("today-recall-row")).toHaveCount(0);
		await expect(page.getByTestId("today-recall-count")).toHaveText("All 42");
	});

	test("opening a revisit row and going back returns to /today", async ({
		page,
	}) => {
		await mockRevisitRpcs(page);
		await gotoMobileRoute(page, "today");

		await page
			.getByTestId("today-recall-row")
			.first()
			.getByRole("button", { name: "Seed article 1", exact: true })
			.click();
		await expect(page).toHaveURL(/\/articles\//);

		await page.goBack();
		await expect(page).toHaveURL(/\/today$/);
		await expect(page.getByTestId("today-recall-section")).toBeVisible();
	});

	test("Resolve saves a one-line note for an open question", async ({
		page,
	}) => {
		const state = await mockRevisitRpcs(page);
		await gotoMobileRoute(page, "today");

		const rows = page.getByTestId("today-recall-row");
		await expect(rows.getByRole("button", { name: /^Resolve / })).toHaveCount(
			1,
		);
		await rows.getByRole("button", { name: /^Resolve / }).click();
		const input = page.getByRole("textbox", { name: "Resolution note" });
		await expect(input).toHaveAttribute("maxlength", "500");
		await input.fill("Confirmed by the follow-up benchmark");
		await page.getByRole("button", { name: "Save" }).click();

		await expect(rows).toHaveCount(2);
		expect(state.resolveCalls).toEqual([
			{
				annotationId: "01938e82-7c00-7a7b-9b20-000000000002",
				resolutionNote: "Confirmed by the follow-up benchmark",
			},
		]);
	});
});

test.describe("Takeaway index (mobile)", () => {
	test("groups by month and loads the next page on demand", async ({
		page,
	}) => {
		await gotoMobileRoute(page, "knowledge/takeaways");

		await expect(
			page.getByRole("heading", { level: 1, name: "Takeaways" }),
		).toBeVisible();
		const rows = page.getByTestId("takeaway-index-row");
		await expect(rows).toHaveCount(30);
		await expect(page.getByRole("heading", { level: 2 }).first()).toBeVisible();

		await page.getByRole("button", { name: "Load more" }).click();
		await expect(rows).toHaveCount(34);
		await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(
			0,
		);
	});

	test("the kind filter fits a 360px screen with finger-sized segments", async ({
		page,
	}) => {
		await page.setViewportSize({ width: 360, height: 800 });
		await gotoMobileRoute(page, "knowledge/takeaways");

		const segments = page
			.getByRole("group", { name: "Kind" })
			.getByRole("button");
		await expect(segments).toHaveCount(5);
		for (const segment of await segments.all()) {
			const box = await segment.boundingBox();
			expect(box?.width).toBeGreaterThanOrEqual(44);
			expect((box?.x ?? 0) + (box?.width ?? 0)).toBeLessThanOrEqual(340.5);
		}
	});

	test("is reachable from the Themes page", async ({ page }) => {
		await gotoMobileRoute(page, "knowledge");
		await page.getByRole("link", { name: "All takeaways" }).click();
		await expect(
			page.getByRole("heading", { level: 1, name: "Takeaways" }),
		).toBeVisible();
	});
});

test.describe("Article-end connections (mobile)", () => {
	test("shows related reading with past takeaways and a judge toggle", async ({
		page,
	}) => {
		const state = await mockArticleWithConnections(page, "fixtures");
		await page.goto(CONNECTIONS_ARTICLE_PATH);

		const section = page.getByTestId("article-end-connections");
		await expect(section).toBeVisible();
		await expect(
			section.getByRole("heading", { name: "Related reading" }),
		).toBeVisible();
		const rows = section.getByTestId("article-connection-row");
		await expect(rows).toHaveCount(2);
		await expect(rows.first()).toContainText("Zero-copy parsing in practice");
		await expect(rows.first()).toContainText("read Nov 3");
		await expect(rows.first()).toContainText(
			"Allocation count matters more than raw throughput",
		);

		const connected = rows
			.first()
			.getByRole("button", { name: "Connected", exact: true });
		await expect(connected).toHaveAttribute("aria-pressed", "false");
		await connected.click();
		await expect(connected).toHaveAttribute("aria-pressed", "true");
		expect(state.judgeCalls).toEqual([
			{
				originArticleId: "01938e82-7c00-7a7b-9b10-000000000001",
				targetArticleId: "01938e82-7c00-7a7b-9b10-000000000101",
				judgment: "CONNECTION_JUDGMENT_CONNECTED",
				clientEventId: expect.any(String),
			},
		]);

		const notConnected = rows
			.first()
			.getByRole("button", { name: "Not connected" });
		await notConnected.click();
		await expect(notConnected).toHaveAttribute("aria-pressed", "true");
		await expect(connected).toHaveAttribute("aria-pressed", "false");
	});

	test("renders nothing when there are no connections", async ({ page }) => {
		await mockArticleWithConnections(page, []);
		await page.goto(CONNECTIONS_ARTICLE_PATH);

		await expect(page.getByText("Article body for connections.")).toBeVisible();
		await expect(page.getByTestId("article-capture-bar")).toBeVisible();
		await expect(page.getByTestId("article-end-connections")).toHaveCount(0);
		await expect(
			page.getByRole("heading", { name: "Related reading" }),
		).toHaveCount(0);
	});
});
