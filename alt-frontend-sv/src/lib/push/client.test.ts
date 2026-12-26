import { afterEach, describe, expect, it, vi } from "vitest";
import { createBrowserSubscription } from "./client";

const VAPID_PUBLIC_KEY =
	"BA1Hxzyi1RUM1b5wjxsn7nGxAszw2u61m164i3MrAIxHF6YK5h4SDYic-dRuU_RCPCfA5aq9ojSwk5Y2EmClBPs";

function subscriptionAt(endpoint: string, unsubscribe = async () => true) {
	return { endpoint, unsubscribe, toJSON: () => ({ endpoint }) };
}

function browserHolding(
	existing: ReturnType<typeof subscriptionAt> | null,
): void {
	vi.stubGlobal("navigator", {
		serviceWorker: {
			ready: Promise.resolve({
				pushManager: {
					getSubscription: async () => existing,
					subscribe: async () => subscriptionAt("https://push.test/new"),
				},
			}),
		},
	});
}

describe("createBrowserSubscription", () => {
	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it("replaces a subscription left by the previous reader", async () => {
		const unsubscribe = vi.fn(async () => true);
		browserHolding(subscriptionAt("https://push.test/previous", unsubscribe));

		const created = await createBrowserSubscription(VAPID_PUBLIC_KEY);

		expect(created.endpoint).toBe("https://push.test/new");
		expect(unsubscribe).toHaveBeenCalledTimes(1);
	});

	it("keeps the current subscription when there is no server key to subscribe with", async () => {
		const unsubscribe = vi.fn(async () => true);
		browserHolding(subscriptionAt("https://push.test/current", unsubscribe));

		await expect(createBrowserSubscription("")).rejects.toThrow();

		expect(unsubscribe).not.toHaveBeenCalled();
	});

	it("subscribes a browser that holds nothing", async () => {
		browserHolding(null);

		const created = await createBrowserSubscription(VAPID_PUBLIC_KEY);

		expect(created.endpoint).toBe("https://push.test/new");
	});
});
