import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

const client = vi.hoisted(() => ({
	createBrowserSubscription: vi.fn(),
	currentBrowserSubscription: vi.fn(),
	deleteSubscription: vi.fn(),
	dropBrowserSubscription: vi.fn(),
	ensurePermission: vi.fn(),
	fetchPushConfig: vi.fn(),
	pushSupported: () => true,
	registerSubscription: vi.fn(),
	updatePreferences: vi.fn(),
}));

vi.mock("#lib/push/client.js", () => client);
vi.mock("#lib/push/install-state.js", () => ({ isInstalled: () => true }));

import Page from "./+page.svelte";

const config = (on: boolean) => ({
	vapidPublicKey: "key",
	hasSubscription: true,
	preferences: {
		summary_ready: true,
		acolyte_report_ready: false,
		recap_ready: on,
		today_entrance_ready: true,
	},
});
const toggle = (name: string) => page.getByRole("switch", { name });

describe("/settings/notifications", () => {
	beforeEach(() => {
		client.currentBrowserSubscription.mockReset().mockResolvedValue(null);
		client.fetchPushConfig.mockReset().mockResolvedValue(config(true));
		client.updatePreferences.mockReset().mockResolvedValue(undefined);
	});

	it("is named as the menu names it and lists the four kinds, Today first", async () => {
		await render(Page);

		await expect
			.element(page.getByRole("heading", { level: 1, name: "Notifications" }))
			.toBeInTheDocument();
		await expect.element(toggle("Today is ready")).toBeInTheDocument();
		expect(
			page
				.getByRole("switch")
				.elements()
				.map((e) => e.getAttribute("aria-label")),
		).toEqual([
			"Today is ready",
			"Summary finished",
			"Recap finished",
			"Acolyte report finished",
		]);
		expect(document.title).toBe("Notifications - Alt");
	});

	it("names what did not change, and tries it again on Retry", async () => {
		client.updatePreferences.mockRejectedValueOnce(new Error("upstream"));
		await render(Page);

		await toggle("Recap finished").click();

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent(
				"Could not confirm that Recap finished was turned off.",
			);
		await expect.element(toggle("Recap finished")).toBeChecked();

		await page.getByRole("button", { name: "Retry" }).click();

		await expect.element(toggle("Recap finished")).not.toBeChecked();
		expect(page.getByRole("alert").elements()).toHaveLength(0);
		expect(client.updatePreferences).toHaveBeenCalledTimes(2);
	});

	it("loads again after the settings could not be read", async () => {
		client.fetchPushConfig.mockRejectedValueOnce(new Error("upstream"));
		await render(Page);

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Could not load your notification settings.");
		expect(page.getByRole("switch").elements()).toHaveLength(0);

		await page.getByRole("button", { name: "Retry" }).click();

		await expect.element(toggle("Recap finished")).toBeChecked();
	});

	it("says it in the row of the switch, in view above the tab bar", async () => {
		await page.viewport(390, 420);
		client.updatePreferences.mockRejectedValueOnce(new Error("upstream"));
		await render(Page);

		await toggle("Acolyte report finished").click();

		const alert = page.getByRole("alert");
		await expect.element(alert).toBeInViewport();
		expect(alert.element().closest("li")?.textContent).toContain(
			"Acolyte report finished",
		);
	});
});
