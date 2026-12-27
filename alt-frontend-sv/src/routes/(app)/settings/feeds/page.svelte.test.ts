import { Code, ConnectError } from "@connectrpc/connect";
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
		importOPMLClient: vi.fn(),
		listFeedLinksClient: vi.fn(),
		listSubscriptionsClient: vi.fn(),
		registerRssFeedClient: vi.fn(),
		setSubscriptionDailyCapClient: vi.fn(),
		subscribeClient: vi.fn(),
		unsubscribeClient: vi.fn(),
	};
});

import {
	deleteFeedLinkClient,
	getFeedInflowStatsClient,
	importOPMLClient,
	listFeedLinksClient,
	listSubscriptionsClient,
	registerRssFeedClient,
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

	describe("when requests overlap", () => {
		const SECOND_LINK = {
			...FEED_LINKS[0],
			id: "22222222-2222-4222-8222-222222222222",
			url: "https://example.com/second.xml",
		};
		const SECOND = {
			...SUBSCRIBED,
			id: SECOND_LINK.id,
			url: SECOND_LINK.url,
		};
		const LINKS = [...FEED_LINKS, SECOND_LINK] as typeof FEED_LINKS;
		type Subscriptions = (typeof SUBSCRIBED)[];

		/** The next request for the subscriptions stays open until the test answers it. */
		function heldSubscriptions() {
			let resolve: (subscriptions: Subscriptions) => void = () => {};
			let reject: (reason: Error) => void = () => {};
			vi.mocked(listSubscriptionsClient).mockImplementationOnce(
				() =>
					new Promise((res, rej) => {
						resolve = res;
						reject = rej;
					}),
			);
			return {
				answer: (subscriptions: Subscriptions) => resolve(subscriptions),
				fail: () => reject(new Error("upstream")),
			};
		}

		const settle = () => new Promise((resolve) => setTimeout(resolve, 80));
		const switchOf = (index: number) => page.getByRole("switch").nth(index);
		const off = (subscription: typeof SUBSCRIBED) => ({
			...subscription,
			isSubscribed: false,
		});

		beforeEach(async () => {
			vi.mocked(listSubscriptionsClient).mockResolvedValueOnce([
				SUBSCRIBED,
				SECOND,
			]);
			await page.viewport(1280, 800);
		});

		it.each(["an older list", "a failure"])(
			"keeps the newest subscriptions when an earlier reload brings %s late",
			async (late) => {
				vi.mocked(unsubscribeClient).mockRejectedValue(new Error("upstream"));
				const earlier = heldSubscriptions();
				vi.mocked(listSubscriptionsClient).mockResolvedValueOnce([
					SUBSCRIBED,
					off(SECOND),
				]);

				await render(Page, { data: { feedLinks: LINKS } });
				await switchOf(0).click();
				await switchOf(1).click();
				await expect.element(switchOf(1)).not.toBeChecked();

				if (late === "a failure") earlier.fail();
				else earlier.answer([SUBSCRIBED, SECOND]);
				await settle();

				expect(subscriptionAlert().elements()).toHaveLength(0);
				await expect.element(switchOf(0)).toBeChecked();
				await expect.element(switchOf(1)).not.toBeChecked();
			},
		);

		it("keeps a change that succeeded while the reload after a failed one was open", async () => {
			vi.mocked(unsubscribeClient)
				.mockRejectedValueOnce(new Error("upstream"))
				.mockResolvedValueOnce("ok");
			const reload = heldSubscriptions();
			vi.mocked(listSubscriptionsClient).mockResolvedValue([
				SUBSCRIBED,
				off(SECOND),
			]);

			await render(Page, { data: { feedLinks: LINKS } });
			await switchOf(0).click();
			await switchOf(1).click();
			await expect.element(switchOf(1)).not.toBeChecked();

			reload.answer([SUBSCRIBED, SECOND]);
			await settle();

			await expect.element(switchOf(0)).toBeChecked();
			await expect.element(switchOf(1)).not.toBeChecked();
		});
	});

	it.each(VIEWPORTS)(
		"announces a failed change, and drops the message once the change goes through on $name",
		async ({ width, height }) => {
			vi.mocked(listSubscriptionsClient).mockResolvedValue([SUBSCRIBED]);
			vi.mocked(unsubscribeClient)
				.mockRejectedValueOnce(new Error("The change was not saved."))
				.mockResolvedValueOnce("ok");

			await page.viewport(width, height);
			await render(Page, { data: { feedLinks: FEED_LINKS } });
			await page.getByRole("switch", { name: "Unsubscribe" }).click();

			await expect
				.element(page.getByText("The change was not saved."))
				.toBeInTheDocument();
			const announced = page
				.getByRole("alert")
				.filter({ hasText: "The change was not saved." })
				.elements().length;

			await page.getByRole("switch", { name: "Unsubscribe" }).click();
			await expect
				.element(page.getByRole("switch", { name: "Subscribe", exact: true }))
				.toBeInTheDocument();

			expect.soft(announced).toBe(1);
			expect(
				page.getByText("The change was not saved.").elements(),
			).toHaveLength(0);
		},
	);
});

describe("/settings/feeds page tells the reader what happened", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(listSubscriptionsClient).mockResolvedValue([]);
		vi.mocked(listFeedLinksClient).mockResolvedValue(FEED_LINKS);
		vi.mocked(getFeedInflowStatsClient).mockResolvedValue({
			windowDays: 30,
			stats: [],
		});
	});

	it("shows why a feed was refused without the protocol's code", async () => {
		vi.mocked(registerRssFeedClient).mockRejectedValue(
			new ConnectError("No feed was found at this URL (404).", Code.NotFound),
		);

		await page.viewport(1280, 800);
		await render(Page, { data: { feedLinks: FEED_LINKS } });
		await page
			.getByPlaceholder("https://example.com/feed.xml")
			.fill("https://example.com/releases.atom");
		await page.getByRole("button", { name: "Add Feed" }).click();

		await expect
			.element(page.getByRole("alert"))
			.toHaveTextContent("✕ Error: No feed was found at this URL (404).");
		expect(registerRssFeedClient).toHaveBeenCalledWith(
			"https://example.com/releases.atom",
		);
	});

	it.each([
		["desktop", 1280],
		["mobile", 390],
	])(
		"shows an import in every list and says where it stopped on %s",
		async (_name, width) => {
			vi.mocked(importOPMLClient).mockResolvedValue({
				total: 501,
				imported: 500,
				skipped: 0,
				failed: 1,
			});
			await page.viewport(width, 800);
			await render(Page, { data: { feedLinks: FEED_LINKS } });
			await vi.waitFor(() => {
				expect(listSubscriptionsClient).toHaveBeenCalled();
				expect(getFeedInflowStatsClient).toHaveBeenCalled();
			});
			vi.mocked(listSubscriptionsClient).mockClear();
			vi.mocked(getFeedInflowStatsClient).mockClear();

			await page
				.getByLabelText("Select OPML file")
				.upload(new File(["<opml/>"], "feeds.opml"));

			await expect
				.element(page.getByText(/Only the first 500 feeds of a file are read/))
				.toBeInTheDocument();
			expect(listFeedLinksClient).toHaveBeenCalled();
			expect(listSubscriptionsClient).toHaveBeenCalledTimes(1);
			expect(getFeedInflowStatsClient).toHaveBeenCalledTimes(1);
		},
	);

	it.each([
		["desktop", 1280],
		["mobile", 390],
	])("calls removing a feed unsubscribing on %s", async (_name, width) => {
		vi.mocked(deleteFeedLinkClient).mockResolvedValue();

		await page.viewport(width, 800);
		await render(Page, { data: { feedLinks: FEED_LINKS } });
		await page.getByRole("button", { name: "Unsubscribe from feed" }).click();

		await expect
			.element(page.getByText("The source stays in this list"))
			.toBeInTheDocument();
		expect(page.getByText(/cannot be undone/).elements()).toHaveLength(0);

		await page
			.getByRole("button", { name: "Unsubscribe", exact: true })
			.click();

		await expect
			.element(
				page.getByText("Unsubscribed. You can subscribe again from this list."),
			)
			.toBeInTheDocument();
		expect(deleteFeedLinkClient).toHaveBeenCalledWith(FEED_LINKS[0]?.id);
	});
});
