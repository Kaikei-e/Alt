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
			.element(page.getByRole("heading", { level: 1, name: "Feeds" }))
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
	const subscribe = () =>
		page.getByRole("button", { name: "Subscribe to feed" });
	const unsubscribe = () =>
		page.getByRole("button", { name: "Unsubscribe from feed" });
	const UNFOLLOWED = { ...SUBSCRIBED, isSubscribed: false };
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
			expect(subscribe().elements()).toHaveLength(0);

			await subscriptionAlert().getByRole("button", { name: "Retry" }).click();

			await expect.element(unsubscribe()).toBeInTheDocument();
			expect(subscriptionAlert().elements()).toHaveLength(0);
		},
	);

	it("does not offer to subscribe before the subscriptions have arrived", async () => {
		let deliver: (subscriptions: (typeof SUBSCRIBED)[]) => void = () => {};
		vi.mocked(listSubscriptionsClient).mockImplementationOnce(
			() => new Promise((resolve) => (deliver = resolve)),
		);

		await page.viewport(1280, 800);
		await render(Page, { data: { feedLinks: FEED_LINKS } });
		await expect
			.element(page.getByText("example.com").first())
			.toBeInTheDocument();
		expect(subscribe().elements()).toHaveLength(0);

		deliver([UNFOLLOWED]);

		await expect.element(subscribe()).toBeInTheDocument();
	});

	it("stops offering to subscribe when a failed change cannot be checked", async () => {
		vi.mocked(listSubscriptionsClient)
			.mockResolvedValueOnce([UNFOLLOWED])
			.mockRejectedValueOnce(new Error("upstream"));
		vi.mocked(subscribeClient).mockRejectedValueOnce(new Error("upstream"));

		await page.viewport(1280, 800);
		await render(Page, { data: { feedLinks: FEED_LINKS } });
		await subscribe().click();

		await expect.element(subscriptionAlert()).toBeInTheDocument();
		expect(subscribe().elements()).toHaveLength(0);
	});

	it("follows a feed that is missing from the loaded subscriptions", async () => {
		vi.mocked(listSubscriptionsClient).mockResolvedValue([]);
		vi.mocked(subscribeClient).mockResolvedValue("ok");

		await page.viewport(1280, 800);
		await render(Page, { data: { feedLinks: FEED_LINKS } });
		await subscribe().click();

		await expect.element(unsubscribe()).toBeInTheDocument();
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
		const rowOf = (index: number) => page.getByTestId("inflow-row").nth(index);
		const followed = (index: number) =>
			rowOf(index).getByRole("button", { name: "Unsubscribe from feed" });
		const offered = (index: number) =>
			rowOf(index).getByRole("button", { name: "Subscribe to feed" });
		const off = (subscription: typeof SUBSCRIBED) => ({
			...subscription,
			isSubscribed: false,
		});
		const on = (subscription: typeof SUBSCRIBED) => ({
			...subscription,
			isSubscribed: true,
		});

		beforeEach(async () => {
			vi.mocked(listSubscriptionsClient).mockResolvedValueOnce([
				off(SUBSCRIBED),
				off(SECOND),
			]);
			await page.viewport(1280, 800);
		});

		it.each(["an older list", "a failure"])(
			"keeps the newest subscriptions when an earlier reload brings %s late",
			async (late) => {
				vi.mocked(subscribeClient).mockRejectedValue(new Error("upstream"));
				const earlier = heldSubscriptions();
				vi.mocked(listSubscriptionsClient).mockResolvedValueOnce([
					off(SUBSCRIBED),
					on(SECOND),
				]);

				await render(Page, { data: { feedLinks: LINKS } });
				await offered(0).click();
				await offered(1).click();
				await expect.element(followed(1)).toBeInTheDocument();

				if (late === "a failure") earlier.fail();
				else earlier.answer([off(SUBSCRIBED), off(SECOND)]);
				await settle();

				expect(subscriptionAlert().elements()).toHaveLength(0);
				await expect.element(offered(0)).toBeInTheDocument();
				await expect.element(followed(1)).toBeInTheDocument();
			},
		);

		it("keeps a change that succeeded while the reload after a failed one was open", async () => {
			vi.mocked(subscribeClient)
				.mockRejectedValueOnce(new Error("upstream"))
				.mockResolvedValueOnce("ok");
			const reload = heldSubscriptions();
			vi.mocked(listSubscriptionsClient).mockResolvedValue([
				off(SUBSCRIBED),
				on(SECOND),
			]);

			await render(Page, { data: { feedLinks: LINKS } });
			await offered(0).click();
			await offered(1).click();
			await expect.element(followed(1)).toBeInTheDocument();

			reload.answer([off(SUBSCRIBED), off(SECOND)]);
			await settle();

			await expect.element(offered(0)).toBeInTheDocument();
			await expect.element(followed(1)).toBeInTheDocument();
		});
	});

	it.each(VIEWPORTS)(
		"announces a failed change, and drops the message once the change goes through on $name",
		async ({ width, height }) => {
			vi.mocked(listSubscriptionsClient).mockResolvedValue([UNFOLLOWED]);
			vi.mocked(subscribeClient)
				.mockRejectedValueOnce(new Error("The change was not saved."))
				.mockResolvedValueOnce("ok");

			await page.viewport(width, height);
			await render(Page, { data: { feedLinks: FEED_LINKS } });
			await subscribe().click();

			await expect
				.element(page.getByText("The change was not saved."))
				.toBeInTheDocument();
			const announced = page
				.getByRole("alert")
				.filter({ hasText: "The change was not saved." })
				.elements().length;

			await subscribe().click();
			await expect.element(unsubscribe()).toBeInTheDocument();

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
		await page.getByRole("button", { name: "Add feed" }).click();

		const field = page.getByRole("textbox", { name: "Add a feed" });
		await expect
			.element(field)
			.toHaveAccessibleDescription(
				expect.stringContaining(
					"Could not add the feed. No feed was found at this URL (404).",
				),
			);
		await expect.element(field).toHaveFocus();
		expect(registerRssFeedClient).toHaveBeenCalledWith(
			"https://example.com/releases.atom",
		);
	});

	it.each([
		["desktop", 1280],
		["mobile", 390],
	])("calls removing a feed unsubscribing on %s", async (_name, width) => {
		vi.mocked(deleteFeedLinkClient).mockResolvedValue();
		vi.mocked(listSubscriptionsClient).mockResolvedValue([
			{
				id: "11111111-1111-4111-8111-111111111111",
				url: "https://example.com/feed.xml",
				title: "Example Feed",
				isSubscribed: true,
				createdAt: "2026-04-01T00:00:00Z",
			},
		]);

		await page.viewport(width, 800);
		await render(Page, { data: { feedLinks: FEED_LINKS } });
		await page.getByRole("button", { name: "Unsubscribe from feed" }).click();

		await expect
			.element(page.getByText("The source stays in this list"))
			.toBeInTheDocument();
		expect(page.getByText(/cannot be undone/).elements()).toHaveLength(0);
		await expect
			.element(page.getByRole("button", { name: "Keep it" }))
			.toHaveFocus();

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

	const two = [
		FEED_LINKS[0],
		{
			...FEED_LINKS[0],
			id: "22222222-2222-4222-8222-222222222222",
			url: "https://example.com/second.xml",
		},
	] as typeof FEED_LINKS;
	const followed = two.map((link) => ({
		id: link.id,
		url: link.url,
		title: link.url,
		isSubscribed: true,
		createdAt: "",
	}));
	const row = (index: number) => page.getByTestId("inflow-row").nth(index);

	it("says on the row what could not be done to it", async () => {
		vi.mocked(listSubscriptionsClient).mockResolvedValue(followed);
		vi.mocked(deleteFeedLinkClient).mockRejectedValue(
			new ConnectError("The service is down.", Code.Unavailable),
		);
		await page.viewport(390, 844);
		await render(Page, { data: { feedLinks: two } });

		await row(1).getByRole("button", { name: "Unsubscribe from feed" }).click();
		await page
			.getByRole("button", { name: "Unsubscribe", exact: true })
			.click();

		await expect
			.element(row(1).getByRole("alert"))
			.toMatchTextContent("Could not unsubscribe. The service is down.");
		expect(page.getByRole("alert").elements()).toHaveLength(1);
	});

	it("leaves a second question open when the first removal ends", async () => {
		vi.mocked(listSubscriptionsClient).mockResolvedValue(followed);
		vi.mocked(listFeedLinksClient).mockResolvedValue(two);
		let finish = () => {};
		vi.mocked(deleteFeedLinkClient).mockImplementation(
			() => new Promise((resolve) => (finish = () => resolve())),
		);
		await page.viewport(1280, 800);
		await render(Page, { data: { feedLinks: two } });

		await row(0).getByRole("button", { name: "Unsubscribe from feed" }).click();
		await page
			.getByRole("button", { name: "Unsubscribe", exact: true })
			.click();
		await row(1).getByRole("button", { name: "Unsubscribe from feed" }).click();
		finish();
		await expect.element(page.getByText(/^Unsubscribed\./)).toBeInTheDocument();

		await expect
			.element(row(1).getByRole("button", { name: "Keep it" }))
			.toBeInTheDocument();
	});

	it("claims no count of feeds that could not be loaded", async () => {
		await page.viewport(390, 844);
		await render(Page, {
			data: { feedLinks: [], error: "Could not load your feeds." },
		});

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Could not load your feeds.");
		expect(page.getByText("0 feeds").elements()).toHaveLength(0);
	});

	it("counts the feeds that need a look on a phone too", async () => {
		vi.mocked(listSubscriptionsClient).mockResolvedValue(followed);
		await page.viewport(390, 844);
		await render(Page, {
			data: {
				feedLinks: [
					{ ...FEED_LINKS[0], healthStatus: "error" },
				] as unknown as typeof FEED_LINKS,
			},
		});

		await expect
			.element(page.getByText("1 feed · 1 needs a look"))
			.toBeInTheDocument();
	});

	it("keeps what failed on each row until Refresh", async () => {
		vi.mocked(listSubscriptionsClient).mockResolvedValue(
			followed.map((s) => ({ ...s, isSubscribed: false })),
		);
		vi.mocked(listFeedLinksClient).mockResolvedValue(two);
		vi.mocked(subscribeClient).mockRejectedValue(new Error("upstream"));
		await page.viewport(1280, 800);
		await render(Page, { data: { feedLinks: two } });

		await row(0).getByRole("button", { name: "Subscribe to feed" }).click();
		await row(1).getByRole("button", { name: "Subscribe to feed" }).click();

		await expect.element(row(0).getByRole("alert")).toBeInTheDocument();
		await expect.element(row(1).getByRole("alert")).toBeInTheDocument();

		await page.getByRole("button", { name: "Refresh feed list" }).click();

		await expect.poll(() => page.getByRole("alert").elements().length).toBe(0);
	});

	it("leaves the page where the reader has gone while it was being followed", async () => {
		const answer = Promise.withResolvers<string>();
		vi.mocked(subscribeClient).mockReturnValue(answer.promise);
		await render(Page, { data: { feedLinks: FEED_LINKS } });
		const button = page.getByRole("button", { name: /^Subscribe/ });
		await button.click();
		const below = document.createElement("div");
		below.style.height = "4000px";
		document.body.append(below);
		window.scrollTo(0, 3000);

		answer.resolve("ok");
		await expect
			.element(page.getByRole("button", { name: /^Unsubscribe/ }))
			.toHaveFocus();
		const { scrollY } = window;
		below.remove();
		expect(scrollY).toBe(3000);
	});

	it("puts the focus on the row after following it", async () => {
		vi.mocked(listSubscriptionsClient).mockResolvedValue(
			followed.map((s) => ({ ...s, isSubscribed: false })),
		);
		vi.mocked(subscribeClient).mockResolvedValue("ok");
		await page.viewport(1280, 800);
		await render(Page, { data: { feedLinks: two } });

		await row(1).getByRole("button", { name: "Subscribe to feed" }).click();

		await expect
			.element(row(1).getByRole("button", { name: "Unsubscribe from feed" }))
			.toHaveFocus();
	});
});
