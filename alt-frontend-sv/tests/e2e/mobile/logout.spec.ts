import { expect, test } from "../fixtures/pomFixtures";
import { gotoMobileRoute } from "../helpers/navigation";

const FEEDS_RPC = "/api/v2/alt.feeds.v2.FeedService/GetAllFeeds";
const DELETE_SUBSCRIPTION_RPC =
	"/api/v2/alt.push.v1.PushService/DeleteSubscription";

// The mock Kratos is on another port, which `form-action 'self'` refuses.
// In production it shares the app's origin.
test.use({ bypassCSP: true });

test("a reader logs out from the menu", async ({ page }) => {
	await gotoMobileRoute(page, "menu");

	await page.getByRole("button", { name: "Log out" }).click();

	await expect(page.getByText("Not Logged In")).toBeVisible();
	const response = await page.request.post(FEEDS_RPC, { data: {} });
	expect(response.status()).toBe(401);
});

test("a phone that gets notifications stops getting them before the session ends", async ({
	page,
}) => {
	await page.addInitScript(() => {
		const subscription = {
			endpoint: "https://push.example.com/this-phone",
			unsubscribe: async () => true,
		};
		navigator.serviceWorker.getRegistration = async () =>
			({
				pushManager: { getSubscription: async () => subscription },
			}) as unknown as ServiceWorkerRegistration;
	});
	const order: string[] = [];
	page.on("request", (request) => {
		const { pathname } = new URL(request.url());
		if (pathname === DELETE_SUBSCRIPTION_RPC || pathname === "/logout") {
			order.push(pathname);
		}
	});
	await page.route(`**${DELETE_SUBSCRIPTION_RPC}`, (route) =>
		route.fulfill({ contentType: "application/json", body: "{}" }),
	);
	await gotoMobileRoute(page, "menu");

	await page.getByRole("button", { name: "Log out" }).click();

	await expect(page.getByText("Not Logged In")).toBeVisible();
	expect(order).toEqual([DELETE_SUBSCRIPTION_RPC, "/logout"]);
});
