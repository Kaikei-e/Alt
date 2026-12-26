import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
}));

vi.mock("#lib/api/client/index.js", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		deleteFeedLinkClient: vi.fn(),
		getFeedInflowStatsClient: vi.fn(),
		listFeedLinksClient: vi.fn(),
		listSubscriptionsClient: vi.fn(),
		registerRssFeedClient: vi.fn(),
		setSubscriptionDailyCapClient: vi.fn(),
		subscribeClient: vi.fn(),
		unsubscribeClient: vi.fn(),
	};
});

import {
	getFeedInflowStatsClient,
	listSubscriptionsClient,
	setSubscriptionDailyCapClient,
	subscribeClient,
	unsubscribeClient,
} from "#lib/api/client/index.js";
import Page from "./+page.svelte";

const FEED_LINKS = [
	{
		id: "11111111-1111-4111-8111-111111111111",
		url: "https://example.com/feed.xml",
		healthStatus: "healthy" as const,
		consecutiveFailures: 0,
		lastFailureReason: "",
		isActive: true,
	},
];

describe("/settings/feeds page inflow integration", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(listSubscriptionsClient).mockResolvedValue([]);
	});

	it("loads inflow stats on mount and supports setting and clearing daily cap", async () => {
		vi.mocked(getFeedInflowStatsClient).mockResolvedValue({
			windowDays: 30,
			stats: [
				{
					feedLinkId: "11111111-1111-4111-8111-111111111111",
					url: "https://example.com/feed.xml",
					dailyCap: undefined,
					inflowCount: 250,
					readCount: 25,
					openedCountLegacy: 0,
					readRate: 0.1,
				},
			],
		});
		vi.mocked(setSubscriptionDailyCapClient)
			.mockResolvedValueOnce({ message: "Daily cap updated", dailyCap: 12 })
			.mockResolvedValueOnce({
				message: "Daily cap cleared",
				dailyCap: undefined,
			});

		await render(Page, {
			data: {
				feedLinks: FEED_LINKS,
			},
		});

		await expect
			.element(page.getByRole("heading", { name: "Inflow, last 30 days" }))
			.toBeVisible();
		const row = page.getByTestId("inflow-row").first();
		await expect.element(row).toBeVisible();
		await expect
			.element(row.getByTestId("inflow-cap-value"))
			.toHaveTextContent("No cap");

		await row.getByTestId("inflow-cap-edit").click();
		await row.getByTestId("inflow-cap-input").fill("12");
		await row.getByTestId("inflow-cap-save").click();

		expect(setSubscriptionDailyCapClient).toHaveBeenCalledWith(
			"11111111-1111-4111-8111-111111111111",
			12,
		);
		await expect
			.element(row.getByTestId("inflow-cap-value"))
			.toHaveTextContent("12 per day");

		await row.getByTestId("inflow-cap-edit").click();
		await row.getByTestId("inflow-cap-clear").click();

		expect(setSubscriptionDailyCapClient).toHaveBeenCalledWith(
			"11111111-1111-4111-8111-111111111111",
			undefined,
		);
		await expect
			.element(row.getByTestId("inflow-cap-value"))
			.toHaveTextContent("No cap");
	});
});

describe("/settings/feeds page when subscriptions cannot be loaded", () => {
	const SUBSCRIBED = {
		id: "11111111-1111-4111-8111-111111111111",
		url: "https://example.com/feed.xml",
		title: "Example Feed",
		isSubscribed: true,
		createdAt: "2026-04-01T00:00:00Z",
	};
	const VIEWPORTS = [
		{ name: "desktop", width: 1280, height: 800 },
		{ name: "mobile", width: 393, height: 851 },
	];

	beforeEach(() => {
		vi.mocked(listSubscriptionsClient).mockReset();
		vi.mocked(subscribeClient).mockReset();
		vi.mocked(unsubscribeClient).mockReset();
		vi.mocked(getFeedInflowStatsClient).mockReset();
		vi.mocked(getFeedInflowStatsClient).mockResolvedValue({
			windowDays: 30,
			stats: [],
		});
	});

	function subscriptionAlert() {
		return page
			.getByRole("alert")
			.filter({ hasText: "Could not load subscriptions." });
	}

	it.each(VIEWPORTS)(
		"does not show a followed feed as unfollowed on $name",
		async ({ width, height }) => {
			vi.mocked(listSubscriptionsClient)
				.mockRejectedValueOnce(new Error("upstream"))
				.mockResolvedValueOnce([SUBSCRIBED]);

			await page.viewport(width, height);
			await render(Page, { data: { feedLinks: FEED_LINKS } });

			await expect.element(subscriptionAlert()).toBeInTheDocument();
			expect(page.getByRole("switch").elements()).toHaveLength(0);

			await subscriptionAlert().getByRole("button", { name: "Retry" }).click();

			await expect
				.element(page.getByRole("switch", { name: "Unsubscribe" }))
				.toBeInTheDocument();
			expect(subscriptionAlert().elements()).toHaveLength(0);
		},
	);

	it("does not offer the switch before the subscriptions have arrived", async () => {
		let deliver: (subscriptions: (typeof SUBSCRIBED)[]) => void = () => {};
		vi.mocked(listSubscriptionsClient).mockImplementationOnce(
			() => new Promise((resolve) => (deliver = resolve)),
		);

		await page.viewport(1280, 800);
		await render(Page, { data: { feedLinks: FEED_LINKS } });
		await expect
			.element(page.getByText("https://example.com/feed.xml").first())
			.toBeInTheDocument();
		expect(page.getByRole("switch").elements()).toHaveLength(0);

		deliver([SUBSCRIBED]);

		await expect
			.element(page.getByRole("switch", { name: "Unsubscribe" }))
			.toBeInTheDocument();
	});

	it("stops offering the switch when a failed change cannot be checked", async () => {
		vi.mocked(listSubscriptionsClient)
			.mockResolvedValueOnce([SUBSCRIBED])
			.mockRejectedValueOnce(new Error("upstream"));
		vi.mocked(unsubscribeClient).mockRejectedValueOnce(new Error("upstream"));

		await page.viewport(1280, 800);
		await render(Page, { data: { feedLinks: FEED_LINKS } });
		await page.getByRole("switch", { name: "Unsubscribe" }).click();

		await expect.element(subscriptionAlert()).toBeInTheDocument();
		expect(page.getByRole("switch").elements()).toHaveLength(0);
	});

	it("follows a feed that is missing from the loaded subscriptions", async () => {
		vi.mocked(listSubscriptionsClient).mockResolvedValue([]);
		vi.mocked(subscribeClient).mockResolvedValue("ok");

		await page.viewport(1280, 800);
		await render(Page, { data: { feedLinks: FEED_LINKS } });
		await page.getByRole("switch", { name: "Subscribe" }).click();

		await expect
			.element(page.getByRole("switch", { name: "Unsubscribe" }))
			.toBeInTheDocument();
		expect(subscribeClient).toHaveBeenCalledWith(SUBSCRIBED.id);
	});
});
