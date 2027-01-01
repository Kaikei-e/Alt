import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it, vi } from "vitest";
import { page, userEvent } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { FeedInflowStatItem } from "#lib/connect/feeds.js";
import type { FeedLink } from "#lib/schema/feedLink.js";
import FeedInflowSection from "./FeedInflowSection.svelte";
// Target sizes come from the tokens.
import "../../../routes/layout.css";

const FEED_LINKS: FeedLink[] = [
	{
		id: "11111111-1111-4111-8111-111111111111",
		url: "https://www.high-volume.example/feed.xml?fmt=rss",
		healthStatus: "healthy",
		consecutiveFailures: 0,
		lastFailureReason: "",
		isActive: true,
	},
	{
		id: "22222222-2222-4222-8222-222222222222",
		url: "https://quiet.example/rss",
		healthStatus: "healthy",
		consecutiveFailures: 0,
		lastFailureReason: "",
		isActive: true,
	},
	{
		id: "33333333-3333-4333-8333-333333333333",
		url: "https://alpha-well-read.example/atom.xml",
		healthStatus: "healthy",
		consecutiveFailures: 0,
		lastFailureReason: "",
		isActive: true,
	},
];

function makeStats(): FeedInflowStatItem[] {
	return [
		{
			feedLinkId: "11111111-1111-4111-8111-111111111111",
			url: "https://high-volume.example/feed.xml",
			dailyCap: undefined,
			inflowCount: 1200,
			readCount: 60,
			openedCountLegacy: 14,
			readRate: 0.05,
		},
		{
			feedLinkId: "22222222-2222-4222-8222-222222222222",
			url: "https://quiet.example/rss",
			dailyCap: undefined,
			inflowCount: 0,
			readCount: 0,
			openedCountLegacy: 0,
			readRate: 0,
		},
		{
			feedLinkId: "33333333-3333-4333-8333-333333333333",
			url: "https://alpha-well-read.example/atom.xml",
			dailyCap: 10,
			inflowCount: 100,
			readCount: 40,
			openedCountLegacy: 0,
			readRate: 0.4,
		},
	];
}

describe("FeedInflowSection", () => {
	it("renders heading, help text, figures, en-dash for zero inflow, and legacy opened count only when > 0", async () => {
		await render(FeedInflowSection, {
			stats: makeStats(),
			feedLinks: FEED_LINKS,
			isLoading: false,
			error: null,
			onRetry: vi.fn(),
			onSaveCap: vi.fn(),
		});

		await expect
			.element(
				page.getByText(
					"A cap limits how many articles from a feed reach Swipe and Gallery each day. Search still finds the rest.",
				),
			)
			.toBeVisible();

		const rows = page.getByTestId("inflow-row").elements();
		expect(rows).toHaveLength(3);

		await userEvent.selectOptions(
			page.getByTestId("inflow-sort-select"),
			"most-inflow",
		);
		rows.splice(0, 3, ...page.getByTestId("inflow-row").elements());
		// Hostname strips leading www. and path + query sits on the second line
		expect(rows[0]?.textContent).toContain("high-volume.example");
		expect(rows[0]?.textContent).not.toContain("www.high-volume.example");
		expect(rows[0]?.textContent).toContain("/feed.xml?fmt=rss");
		expect(
			rows[0]?.querySelector(
				"[title='https://www.high-volume.example/feed.xml?fmt=rss']",
			),
		).not.toBeNull();
		expect(rows[0]?.textContent).toContain("1,200");
		expect(rows[0]?.textContent).toContain("60");
		expect(rows[0]?.textContent).toContain("5%");
		expect(rows[0]?.textContent).toContain("Opened (older): 14");
		expect(rows[0]?.textContent).toContain("No cap");

		expect(rows[1]?.textContent).toContain("alpha-well-read.example");
		expect(rows[1]?.textContent).toContain("/atom.xml");
		expect(rows[1]?.textContent).toContain("40%");
		expect(rows[1]?.textContent).toContain("10 per day");
		expect(rows[1]?.textContent).not.toContain("Opened (older)");

		expect(rows[2]?.textContent).toContain("quiet.example");
		expect(rows[2]?.textContent).toContain("/rss");
		expect(rows[2]?.textContent).toContain("–");
		expect(rows[2]?.textContent).not.toContain("Opened (older)");
	});

	it("sorts client-side by Most inflow, Lowest read rate (zero inflow last), and Name", async () => {
		await render(FeedInflowSection, {
			stats: makeStats(),
			feedLinks: FEED_LINKS,
			isLoading: false,
			error: null,
			onRetry: vi.fn(),
			onSaveCap: vi.fn(),
		});

		const select = page.getByTestId("inflow-sort-select");
		await userEvent.selectOptions(select, "lowest-read-rate");

		let rows = page.getByTestId("inflow-row").elements();
		expect(rows.map((r) => r.getAttribute("data-feed-link-id"))).toEqual([
			"11111111-1111-4111-8111-111111111111", // 5%
			"33333333-3333-4333-8333-333333333333", // 40%
			"22222222-2222-4222-8222-222222222222", // 0 inflow -> last
		]);

		await userEvent.selectOptions(select, "name");
		rows = page.getByTestId("inflow-row").elements();
		expect(rows.map((r) => r.getAttribute("data-feed-link-id"))).toEqual([
			"33333333-3333-4333-8333-333333333333", // alpha
			"11111111-1111-4111-8111-111111111111", // high-volume
			"22222222-2222-4222-8222-222222222222", // quiet
		]);
	});

	it("optimistically updates daily cap and rolls back with role=alert on failure", async () => {
		let rejectSave!: (err: Error) => void;
		const onSaveCap = vi.fn(
			() =>
				new Promise<number | undefined>((_resolve, reject) => {
					rejectSave = reject;
				}),
		);

		await render(FeedInflowSection, {
			stats: makeStats(),
			feedLinks: FEED_LINKS,
			isLoading: false,
			error: null,
			onRetry: vi.fn(),
			onSaveCap,
		});

		const firstRow = page
			.getByTestId("inflow-row")
			.filter({ hasText: "high-volume.example" });
		const editBtn = firstRow.getByTestId("inflow-cap-edit");
		expect(
			editBtn.element().getBoundingClientRect().height,
		).toBeGreaterThanOrEqual(44);
		await editBtn.click();

		const input = firstRow.getByTestId("inflow-cap-input");
		await expect.element(input).toHaveAttribute("inputmode", "numeric");
		await expect.element(input).toHaveAttribute("min", "1");
		await expect.element(input).toHaveAttribute("max", "500");
		const inputRect = input.element().getBoundingClientRect();
		expect(inputRect.width).toBeLessThanOrEqual(110);
		expect(inputRect.height).toBeGreaterThanOrEqual(44);
		await input.fill("25");

		await firstRow.getByTestId("inflow-cap-save").click();

		// Optimistic update shows 25 per day immediately
		await expect
			.element(firstRow.getByTestId("inflow-cap-value"))
			.toHaveTextContent("25 per day");

		// Reject -> rolls back to No cap and shows inline role=alert error
		rejectSave(new Error("Could not save daily cap."));
		await expect
			.element(firstRow.getByTestId("inflow-cap-value"))
			.toHaveTextContent("No cap");
		await expect.element(firstRow.getByRole("alert")).toBeVisible();
	});

	it("validates cap range (1..500 integer) before calling onSaveCap", async () => {
		const onSaveCap = vi.fn();

		await render(FeedInflowSection, {
			stats: makeStats(),
			feedLinks: FEED_LINKS,
			isLoading: false,
			error: null,
			onRetry: vi.fn(),
			onSaveCap,
		});

		const firstRow = page
			.getByTestId("inflow-row")
			.filter({ hasText: "high-volume.example" });
		await firstRow.getByTestId("inflow-cap-edit").click();
		await firstRow.getByTestId("inflow-cap-input").fill("0");
		await firstRow.getByTestId("inflow-cap-save").click();

		expect(onSaveCap).not.toHaveBeenCalled();
		await expect.element(firstRow.getByRole("alert")).toBeVisible();
	});

	it("renders loading, error with Retry, and empty states", async () => {
		const onRetry = vi.fn();
		const { rerender } = await render(FeedInflowSection, {
			stats: [],
			feedLinks: [],
			isLoading: true,
			error: null,
			onRetry,
			onSaveCap: vi.fn(),
		});

		await expect.element(page.getByTestId("inflow-loading")).toBeVisible();

		await rerender({
			stats: [],
			feedLinks: [],
			isLoading: false,
			error: "Network error",
			onRetry,
			onSaveCap: vi.fn(),
		});
		await expect.element(page.getByTestId("inflow-error")).toBeVisible();
		const retryBtn = page.getByRole("button", { name: "Retry" });
		expect(
			retryBtn.element().getBoundingClientRect().height,
		).toBeGreaterThanOrEqual(44);
		await retryBtn.click();
		expect(onRetry).toHaveBeenCalledTimes(1);

		await rerender({
			stats: [],
			feedLinks: [],
			isLoading: false,
			error: null,
			onRetry,
			onSaveCap: vi.fn(),
		});
		await expect.element(page.getByText("No feeds yet.")).toBeVisible();
	});

	const props = (extra = {}) => ({
		stats: makeStats(),
		feedLinks: FEED_LINKS,
		isLoading: false,
		error: null,
		onRetry: vi.fn(),
		onSaveCap: vi.fn(),
		...extra,
	});
	const ids = () =>
		page
			.getByTestId("inflow-row")
			.elements()
			.map((row) => row.getAttribute("data-feed-link-id")?.slice(0, 1));

	it("lists by name, the feeds that need a look first", async () => {
		await render(
			FeedInflowSection,
			props({
				feedLinks: FEED_LINKS.map((link) =>
					link.url.includes("quiet")
						? {
								...link,
								healthStatus: "error" as const,
								consecutiveFailures: 4,
								lastFailureReason: "404 Not Found",
							}
						: link,
				),
			}),
		);

		expect(ids()).toEqual(["2", "3", "1"]);
		const row = page.getByTestId("inflow-row").first();
		await expect.element(row.getByText("Failed")).toBeInTheDocument();
		await expect
			.element(row.getByText("4 failures in a row"))
			.toBeInTheDocument();
		await expect.element(row.getByText("404 Not Found")).not.toBeVisible();
	});

	it("lists a feed that has no figures, and finds feeds by name", async () => {
		await render(FeedInflowSection, props({ stats: makeStats().slice(0, 1) }));
		expect(ids()).toHaveLength(3);

		await page.viewport(1280, 800);
		await page.getByRole("textbox", { name: "Find a feed" }).fill("quiet");

		expect(ids()).toEqual(["2"]);
		await page.getByRole("textbox", { name: "Find a feed" }).fill("zzz");
		await expect
			.element(page.getByText("No feed matches that."))
			.toBeInTheDocument();
	});

	it("offers to subscribe only where it is known that the feed is not followed", async () => {
		const onSubscribe = vi.fn();
		const onUnsubscribe = vi.fn();
		const view = await render(
			FeedInflowSection,
			props({ subscriptions: null, onSubscribe, onUnsubscribe }),
		);
		const subscribe = page.getByRole("button", { name: "Subscribe to feed" });
		expect(subscribe.elements()).toHaveLength(0);

		await view.rerender({ subscriptions: [] });
		await subscribe.first().click();

		expect(onSubscribe).toHaveBeenCalledWith(FEED_LINKS[2]?.id);
		expect(onUnsubscribe).not.toHaveBeenCalled();
	});

	const failing = () =>
		FEED_LINKS.map((link) =>
			link.url.includes("quiet")
				? { ...link, healthStatus: "error" as const, consecutiveFailures: 4 }
				: link,
		);

	it("does not ask for a look at a feed the reader has left", async () => {
		await render(
			FeedInflowSection,
			props({ feedLinks: failing(), subscriptions: [] }),
		);

		expect(ids()).toEqual(["3", "1", "2"]);
	});

	it("takes the focus into the cap field and gives it back", async () => {
		await render(FeedInflowSection, props());
		const row = page
			.getByTestId("inflow-row")
			.filter({ hasText: "high-volume.example" });

		await row.getByTestId("inflow-cap-edit").click();
		await expect.element(row.getByTestId("inflow-cap-input")).toHaveFocus();

		await row.getByRole("button", { name: "Cancel" }).click();
		await expect.element(row.getByTestId("inflow-cap-edit")).toHaveFocus();
	});

	it("says why a cap was not saved without the protocol's code", async () => {
		await render(
			FeedInflowSection,
			props({
				onSaveCap: vi.fn(async () => {
					throw new ConnectError("The service is down.", Code.Unavailable);
				}),
			}),
		);
		const row = page.getByTestId("inflow-row").first();

		await row.getByTestId("inflow-cap-edit").click();
		await row.getByTestId("inflow-cap-input").fill("5");
		await row.getByTestId("inflow-cap-save").click();

		await expect
			.element(row.getByRole("alert"))
			.toMatchTextContent(
				"Could not update the daily cap. The service is down.",
			);
		expect(row.element().textContent).not.toContain("[unavailable]");
	});

	it("names the value as a cap where there is no column to say so", async () => {
		await page.viewport(390, 844);
		await render(FeedInflowSection, props());

		await expect
			.element(page.getByTestId("inflow-cap-edit").first())
			.toMatchTextContent("Daily cap: 10 per day");
	});

	// A row that jumped to the other end of a long list would take the screen with it.
	it("keeps the order until asked to decide it again", async () => {
		const subscribed = (left: string[]) =>
			FEED_LINKS.map((link) => ({
				id: link.id,
				url: link.url,
				title: link.url,
				isSubscribed: !left.includes(link.id.slice(0, 1)),
				createdAt: "",
			}));
		const view = await render(
			FeedInflowSection,
			props({ feedLinks: failing(), subscriptions: subscribed([]) }),
		);
		expect(ids()).toEqual(["2", "3", "1"]);

		await view.rerender({ subscriptions: subscribed(["2"]) });
		expect(ids()).toEqual(["2", "3", "1"]);

		await view.rerender({ revision: 1 });
		expect(ids()).toEqual(["3", "1", "2"]);
	});

	it("keeps the figures it has while they are read again", async () => {
		await render(FeedInflowSection, props({ isLoading: true }));

		expect(page.getByTestId("inflow-loading").elements()).toHaveLength(0);
	});
});
