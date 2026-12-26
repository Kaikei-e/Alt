import { expect, test } from "../../fixtures/pomFixtures";

const FEEDS_RPC = "/api/v2/alt.feeds.v2.FeedService/GetAllFeeds";

// The mock Kratos is on another port, which `form-action 'self'` refuses.
// In production it shares the app's origin.
test.use({ bypassCSP: true });

test("a reader logs out from the sidebar", async ({ page, sidebar }) => {
	await page.goto("./settings/feeds");
	const logout = sidebar.nav.getByRole("button", { name: "Log out" });
	await expect(logout).toBeVisible();

	await logout.click();

	await expect(page.getByText("Not Logged In")).toBeVisible();
	const response = await page.request.post(FEEDS_RPC, { data: {} });
	expect(response.status()).toBe(401);
});
