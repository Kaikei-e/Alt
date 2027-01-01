import {
	CONNECT_RECAP_EMPTY_RESPONSE,
	CONNECT_RPC_PATHS,
} from "../fixtures/mockData";
import { expect, test } from "../fixtures/pomFixtures";
import {
	CONNECTIONS_ARTICLE_PATH,
	mockArticleWithConnections,
	mockRevisitRpcs,
} from "../helpers/takeaways";
import { fulfillJson } from "../utils/mockHelpers";

test.describe("Takeaways (desktop)", () => {
	// A recap arriving moves the rows and holds presses for a moment, which is not under test here.
	test.beforeEach(async ({ page }) => {
		await page.route(CONNECT_RPC_PATHS.getThreeDayRecap, (route) =>
			fulfillJson(route, CONNECT_RECAP_EMPTY_RESPONSE),
		);
	});

	test("/today lists revisit rows with reasons", async ({ page }) => {
		await mockRevisitRpcs(page);
		await page.goto("./today");

		const section = page.getByTestId("today-recall-section");
		await expect(section.getByTestId("today-recall-row")).toHaveCount(3);
		await expect(section.getByText("saved 10 days ago")).toBeVisible();
		await expect(section.getByText("Question", { exact: true })).toBeVisible();
		await expect(section.getByText("open question")).toHaveCount(0);
	});

	test("/today keeps the revisit section when nothing is due", async ({
		page,
	}) => {
		await mockRevisitRpcs(page, { dueItems: false });
		await page.goto("./today");

		const section = page.getByTestId("today-recall-section");
		await expect(section.getByText("Nothing to revisit today.")).toBeVisible();
		await expect(page.getByTestId("today-recall-count")).toHaveText("All 42");
	});

	test("opening a revisit row and going back returns to /today", async ({
		page,
	}) => {
		await mockRevisitRpcs(page);
		await page.goto("./today");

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

	test("takeaway index pages with Load more", async ({ page }) => {
		await page.goto("./knowledge/takeaways");

		const rows = page.getByTestId("takeaway-index-row");
		await expect(rows).toHaveCount(30);
		await page.getByRole("button", { name: "Load more" }).click();
		await expect(rows).toHaveCount(34);
	});

	test("article page shows related reading", async ({ page }) => {
		await mockArticleWithConnections(page, "fixtures");
		await page.goto(CONNECTIONS_ARTICLE_PATH);
		await expect(
			page.getByRole("heading", { name: "Related reading" }),
		).toBeVisible();
		await expect(page.getByTestId("article-connection-row")).toHaveCount(2);
	});

	test("article page renders no connections frame for an empty list", async ({
		page,
	}) => {
		await mockArticleWithConnections(page, []);
		await page.goto(CONNECTIONS_ARTICLE_PATH);
		await expect(page.getByText("Article body for connections.")).toBeVisible();
		await expect(page.getByTestId("article-end-connections")).toHaveCount(0);
	});
});
