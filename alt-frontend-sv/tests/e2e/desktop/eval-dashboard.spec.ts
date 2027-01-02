import { expect, test } from "../fixtures/pomFixtures";
import { fulfillJson } from "../utils/mockHelpers";

const JOB = "0192f3a1-7c00-7a7b-9b10-000000000001";

test.describe("Desktop Recap Evaluation", () => {
	test("opens on recent activity and moves between sections", async ({
		page,
	}) => {
		await page.route("**/api/v1/dashboard/overview*", (route) =>
			fulfillJson(route, [
				{
					job_id: JOB,
					metric_type: "classification",
					timestamp: "2026-01-05T14:05:09Z",
				},
			]),
		);
		await page.route("**/api/v1/dashboard/metrics*", (route) =>
			fulfillJson(route, [
				{
					job_id: JOB,
					timestamp: "2026-01-05T14:05:09Z",
					metrics: { accuracy: 0.8241, macro_f1: 0.79, hamming_loss: 0 },
				},
			]),
		);

		await page.goto("eval-dashboard");

		await expect(
			page.getByRole("heading", { level: 1, name: "Recap Evaluation" }),
		).toBeVisible();
		await expect(page).toHaveTitle("Recap Evaluation - Alt");
		await expect(page.getByRole("cell", { name: JOB })).toBeVisible();
		const box = await page.getByRole("heading", { level: 1 }).boundingBox();
		expect(box?.x).toBeGreaterThanOrEqual(32);

		await page.getByRole("combobox", { name: "Section" }).selectOption("1");

		await expect(
			page.getByText("Latest run: accuracy 82.41%, macro F1 0.79."),
		).toBeVisible();
	});
});
