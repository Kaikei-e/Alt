import { expect, test } from "../../fixtures/pomFixtures";

test.describe("mobile feeds routes - manage", () => {
	test("manage page shows the add feed form and says what it lacks", async ({
		mobileManagePage,
	}) => {
		await mobileManagePage.goto();

		await expect(mobileManagePage.pageTitle).toBeVisible();

		await expect(mobileManagePage.feedUrlInput).toBeVisible();

		await mobileManagePage.submitButton.click();
		await expect(mobileManagePage.validationError).toBeVisible();
	});
});
