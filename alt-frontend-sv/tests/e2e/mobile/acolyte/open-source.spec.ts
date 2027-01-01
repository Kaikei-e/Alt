import { expect, test } from "../../fixtures/pomFixtures";
import { fulfillJson } from "../../utils/mockHelpers";

const ACOLYTE = "**/api/v2/alt.acolyte.v1.AcolyteService";
const ARTICLE_ID = "01938e82-7c00-7a7b-9b10-200000000001";
const QUOTE = "Line three doubled its output in the spring.";

test("a cited article opens from the report, and back returns to the report", async ({
	page,
}) => {
	await page.route(`${ACOLYTE}/GetReport`, (route) =>
		fulfillJson(route, {
			report: {
				reportId: "rpt-1",
				title: "Factory Outlook",
				reportType: "weekly_briefing",
				currentVersion: 1,
				createdAt: "2026-12-05T00:00:00Z",
			},
			sections: [
				{
					sectionKey: "overview",
					currentVersion: 1,
					displayOrder: 1,
					body: "Output doubled [S1].",
					citationsJson: JSON.stringify([
						{
							claim_id: "overview-1",
							source_type: "article",
							source_id: ARTICLE_ID,
							quote: QUOTE,
							short_id: "S1",
							title: "Factory output report",
							url: "https://factory.example/output",
							published_at: "2026-12-03T00:00:00Z",
						},
					]),
				},
			],
		}),
	);
	await page.route(`${ACOLYTE}/ListReportVersions`, (route) =>
		fulfillJson(route, { versions: [] }),
	);

	// The overlay takes its address from the article the server finds for the cited page.
	await page.route("**/*ArticleService/FetchArticleContent", (route) =>
		fulfillJson(route, {
			url: "https://factory.example/output",
			content: "<p>Factory output.</p>",
			articleId: ARTICLE_ID,
		}),
	);
	await page.goto("./acolyte/reports/rpt-1");
	const source = page.getByRole("link", { name: "Factory output report" });
	const box = await source.boundingBox();
	expect(box?.height).toBeGreaterThanOrEqual(44);
	await source.click();
	await expect(page).toHaveURL(new RegExp(`/articles/${ARTICLE_ID}`));

	await page.goBack();
	await expect(page).toHaveURL(/\/acolyte\/reports\/rpt-1$/);
	await expect(page.getByText(QUOTE)).toBeVisible();
});
