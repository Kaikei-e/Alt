import { beforeEach, describe, expect, it, vi } from "vitest";
import { page, userEvent } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import {
	getDetailedFeedStatsClient,
	getUnreadCountClient,
} from "#lib/api/client/feeds.js";
import { getTrendStats } from "#lib/api/client/stats.js";
import {
	type StreamingFeedStats,
	streamFeedStats,
} from "#lib/connect/feeds.js";
import { listRSSFeedLinks } from "#lib/connect/rss.js";
import { useFeedStats } from "#lib/hooks/useFeedStats.svelte.js";

// Spy-mode automocks keep every export bound and let each test override only
// the network calls.
vi.mock("#lib/api/client/feeds.js", { spy: true });
vi.mock("#lib/api/client/stats.js", { spy: true });
vi.mock("#lib/connect/feeds.js", { spy: true });
vi.mock("#lib/hooks/useFeedStats.svelte.js", { spy: true });
vi.mock("#lib/connect/rss.js", { spy: true });

import type { TrendDataResponse } from "#lib/schema/stats.js";
import Page from "./+page.svelte";

const PORTRAIT = { width: 820, height: 1180 };
const LANDSCAPE = { width: 1180, height: 820 };

function feed(healthStatus: string) {
	return {
		id: healthStatus,
		url: `https://example.com/${healthStatus}.xml`,
		healthStatus,
		consecutiveFailures: 0,
		lastFailureReason: "",
		isActive: true,
	};
}

const live = {
	feedAmount: 214,
	unsummarizedArticlesAmount: 127,
	totalArticlesAmount: 48302,
	isConnected: true,
	hasReceivedStats: true,
	retryCount: 0,
	reconnect: () => {},
};

/** The media query listener fires off a browser event, so yield a frame. */
async function settle() {
	await new Promise((resolve) => setTimeout(resolve, 80));
}

describe("Stats page", () => {
	beforeEach(() => {
		vi.mocked(getTrendStats).mockReset();
		vi.mocked(getTrendStats).mockResolvedValue({
			data_points: [],
			granularity: "hourly",
			window: "24h",
		});
		vi.mocked(getDetailedFeedStatsClient).mockReset();
		vi.mocked(getDetailedFeedStatsClient).mockResolvedValue({
			feed_amount: { amount: 12 },
			total_articles: { amount: 345 },
			unsummarized_articles: { amount: 6 },
		});
		vi.mocked(getUnreadCountClient).mockReset();
		vi.mocked(getUnreadCountClient).mockResolvedValue({ count: 7 });
		vi.mocked(listRSSFeedLinks).mockReset();
		vi.mocked(listRSSFeedLinks).mockResolvedValue({ links: [] });
		vi.mocked(useFeedStats).mockReturnValue({
			feedAmount: 0,
			unsummarizedArticlesAmount: 0,
			totalArticlesAmount: 0,
			isConnected: false,
			hasReceivedStats: false,
			retryCount: 0,
			reconnect: () => {},
		});
	});

	it("shows the same four figures on both widths and asks once", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await expect
			.element(page.getByTestId("stat-total-articles"))
			.toMatchTextContent("345");
		await expect
			.element(page.getByTestId("stat-unread-count"))
			.toMatchTextContent("7");

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle();
		await expect
			.element(page.getByTestId("stat-total-feeds"))
			.toMatchTextContent("12");
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle();

		expect(getTrendStats).toHaveBeenCalledTimes(1);
		expect(getDetailedFeedStatsClient).toHaveBeenCalledTimes(1);
		expect(getUnreadCountClient).toHaveBeenCalledTimes(1);
	});

	it("names the screen after its menu entry", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);

		await expect
			.element(page.getByRole("heading", { level: 1, name: "Statistics" }))
			.toBeInTheDocument();
		await expect.element(page.getByText("Connecting")).toBeInTheDocument();
		expect(page.getByText("Live").elements()).toHaveLength(0);
	});

	it("says which feed sources need a look", async () => {
		vi.mocked(listRSSFeedLinks).mockResolvedValue({
			links: [feed("healthy"), feed("warning"), feed("error")],
		});
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);

		await expect
			.element(page.getByText("2 sources need a look"))
			.toBeInTheDocument();
	});

	it("keeps the figures when the unread count fails, and asks again", async () => {
		vi.mocked(getUnreadCountClient).mockRejectedValueOnce(new Error("boom"));
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);

		await expect
			.element(page.getByText("Could not load the unread count."))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("stat-total-articles"))
			.toMatchTextContent("345");
		await page.getByRole("button", { name: "Retry" }).click();
		await expect
			.element(page.getByTestId("stat-unread-count"))
			.toMatchTextContent("7");
	});

	it("keeps the live figures and offers Retry once the stream is lost", async () => {
		const reconnect = vi.fn();
		vi.mocked(useFeedStats).mockReturnValue({
			...live,
			isConnected: false,
			retryCount: 2,
			reconnect,
		});
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);

		await expect.element(page.getByText("Offline")).toBeInTheDocument();
		await expect
			.element(page.getByTestId("stat-total-articles"))
			.toMatchTextContent("48,302");
		await page.getByRole("button", { name: "Retry" }).click();
		expect(reconnect).toHaveBeenCalledTimes(1);
	});

	function trend(
		granularity: "hourly" | "daily",
		points: number,
	): TrendDataResponse {
		const step = granularity === "hourly" ? 3600_000 : 24 * 3600_000;
		const start = new Date("2026-04-01T00:00:00Z").getTime();
		return {
			data_points: Array.from({ length: points }, (_, i) => ({
				timestamp: new Date(start + i * step).toISOString(),
				articles: i + 1,
				summarized: i,
				feed_activity: 1,
			})),
			granularity,
			window: "",
		};
	}

	/** The labels of the first chart on screen, or null without a chart. */
	function axisLabels(): string[] | null {
		const chart = document.querySelector('[data-testid="trend-chart"]');
		if (!chart) return null;
		return Array.from(
			chart.querySelectorAll("li"),
			(li) => li.textContent?.split(" — ")[0] ?? "",
		);
	}

	it.each([
		{ granularity: "hourly" as const, points: 5, label: /^\d{2}:\d{2}$/ },
		{ granularity: "hourly" as const, points: 24, label: /^\d{2}:\d{2}$/ },
		{ granularity: "daily" as const, points: 4, label: /^[^:]+$/ },
		{ granularity: "daily" as const, points: 8, label: /^[^:]+$/ },
	])(
		"labels $points $granularity points by the granularity the server sent",
		async ({ granularity, points, label }) => {
			vi.mocked(getTrendStats).mockResolvedValue(trend(granularity, points));

			await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
			await render(Page);

			await vi.waitFor(() => expect(axisLabels()).toHaveLength(points));
			for (const text of axisLabels() ?? []) {
				expect(text).toMatch(label);
			}
		},
	);

	it("replaces the charts with the error when another window fails, and loads that window again", async () => {
		vi.mocked(getTrendStats)
			.mockResolvedValueOnce(trend("hourly", 24))
			.mockRejectedValueOnce(new Error("Trend request failed"))
			.mockResolvedValueOnce(trend("daily", 8));

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await vi.waitFor(() => expect(axisLabels()).toHaveLength(24));

		await page.getByRole("button", { name: "7 d" }).click();
		await expect
			.element(page.getByText("Could not load trends."))
			.toBeInTheDocument();
		expect(axisLabels()).toBeNull();

		await page.getByRole("button", { name: "Retry" }).click();
		await vi.waitFor(() => expect(axisLabels()).toHaveLength(8));
		expect(getTrendStats).toHaveBeenLastCalledWith("7d");
		expect(page.getByText("Could not load trends.").elements()).toHaveLength(0);
	});

	it("does not say there is no data when the first load fails, and loads it again", async () => {
		vi.mocked(getTrendStats)
			.mockRejectedValueOnce(new Error("Trend request failed"))
			.mockResolvedValueOnce(trend("hourly", 24));

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);

		await expect
			.element(page.getByText("Could not load trends."))
			.toBeInTheDocument();
		await settle();
		expect(
			page.getByText("Nothing arrived in this window.").elements(),
		).toHaveLength(0);

		await page.getByRole("button", { name: "Retry" }).click();
		await vi.waitFor(() => expect(axisLabels()).toHaveLength(24));
	});

	it("says there is no data when the window is empty", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);

		await expect
			.element(page.getByText("Nothing arrived in this window.").first())
			.toBeInTheDocument();
		expect(page.getByRole("button", { name: "Retry" }).elements()).toEqual([]);
	});

	it("ignores a late answer for a window the reader has left", async () => {
		let deliverSlow: (value: TrendDataResponse) => void = () => {};
		vi.mocked(getTrendStats)
			.mockResolvedValueOnce(trend("hourly", 24))
			.mockImplementationOnce(
				() => new Promise((resolve) => (deliverSlow = resolve)),
			)
			.mockResolvedValueOnce(trend("daily", 8));

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await vi.waitFor(() => expect(axisLabels()).toHaveLength(24));

		await page.getByRole("button", { name: "4 h", exact: true }).click();
		await page.getByRole("button", { name: "7 d" }).click();
		await vi.waitFor(() => expect(axisLabels()).toHaveLength(8));

		deliverSlow(trend("hourly", 5));
		await settle();
		expect(axisLabels()).toHaveLength(8);
	});

	it.each(["answer", "failure"])(
		"ignores a late %s for the same window asked twice",
		async (late) => {
			let deliverOld: (value: TrendDataResponse) => void = () => {};
			let failOld: (reason: Error) => void = () => {};
			vi.mocked(getTrendStats)
				.mockResolvedValueOnce(trend("hourly", 24))
				.mockImplementationOnce(
					() =>
						new Promise((resolve, reject) => {
							deliverOld = resolve;
							failOld = reject;
						}),
				)
				.mockResolvedValueOnce(trend("daily", 8))
				.mockResolvedValueOnce(trend("hourly", 4));

			await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
			await render(Page);
			await vi.waitFor(() => expect(axisLabels()).toHaveLength(24));
			await page.getByRole("button", { name: "4 h", exact: true }).click();
			await page.getByRole("button", { name: "7 d" }).click();
			await page.getByRole("button", { name: "4 h", exact: true }).click();
			await vi.waitFor(() => expect(axisLabels()).toHaveLength(4));

			if (late === "answer") {
				deliverOld(trend("hourly", 5));
			} else {
				failOld(new Error("Trend request failed"));
			}
			await settle();

			expect(page.getByText("Could not load trends.").elements()).toHaveLength(
				0,
			);
			expect(axisLabels()).toHaveLength(4);
		},
	);

	it("says how the newest day compares, counting the days nothing arrived", async () => {
		const day = (offset: number, articles: number, summarized: number) => {
			const date = new Date();
			date.setUTCHours(0, 0, 0, 0);
			date.setUTCDate(date.getUTCDate() - offset);
			return {
				timestamp: date.toISOString(),
				articles,
				summarized,
				feed_activity: 1,
			};
		};
		vi.mocked(getTrendStats).mockResolvedValue({
			data_points: [day(3, 10, 5), day(0, 60, 80)],
			granularity: "daily",
			window: "7d",
		});
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await page.getByRole("button", { name: "7 d" }).click();

		await expect
			.element(page.getByText("today, 10 a day on average"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("today, more than arrived"))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("heading", { name: "Articles per day" }))
			.toBeInTheDocument();
		expect(axisLabels()).toHaveLength(4);
	});

	it("shows only the articles chart on the phone, with a figure on each bar", async () => {
		vi.mocked(getTrendStats).mockResolvedValue(trend("daily", 4));
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);

		await expect
			.poll(() =>
				Array.from(
					document.querySelectorAll(".bar__value"),
					(el) => el.textContent,
				),
			)
			.toEqual(["1", "2", "3", "4"]);
		expect(
			document.querySelectorAll('[data-testid="trend-chart"]'),
		).toHaveLength(1);
	});

	it("shows zero when a live counter falls to zero", async () => {
		vi.mocked(useFeedStats).mockReset();
		let send: (stats: StreamingFeedStats) => void = () => {};
		vi.mocked(streamFeedStats).mockImplementation(
			async (_transport, onData) => {
				send = onData;
				return new AbortController();
			},
		);
		const frame = (unsummarized: number, isHeartbeat = false) =>
			send({
				feedAmount: isHeartbeat ? 0 : 12,
				unsummarizedFeedAmount: unsummarized,
				totalArticles: isHeartbeat ? 0 : 345,
				isHeartbeat,
				timestamp: 0,
			});
		const unsummarized = page.getByTestId("stat-unsummarized");

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);

		// Connected, but no counter has arrived: the first answer stands, unclaimed as live.
		await expect.element(unsummarized).toMatchTextContent("6");

		expect(page.getByText("Live").elements()).toHaveLength(0);

		frame(3);
		await expect.element(unsummarized).toMatchTextContent("3");
		await expect.element(page.getByText("Live")).toBeInTheDocument();
		frame(0, true);
		await settle();
		await expect.element(unsummarized).toMatchTextContent("3");

		frame(0);
		await expect.element(unsummarized).toMatchTextContent("0");
	});

	/** A promise the test settles when it has looked at the waiting screen. */
	function held<T>() {
		let release: (value: T) => void = () => {};
		const promise = new Promise<T>((resolve) => (release = resolve));
		return { promise, release };
	}

	it("keeps each Retry under the focus until there is an answer", async () => {
		const unread = held<{ count: number }>();
		vi.mocked(getUnreadCountClient)
			.mockRejectedValueOnce(new Error("boom"))
			.mockReturnValueOnce(unread.promise);
		const trends = held<TrendDataResponse>();
		vi.mocked(getTrendStats)
			.mockRejectedValueOnce(new Error("boom"))
			.mockReturnValueOnce(trends.promise);
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);

		const retries = page.getByRole("button", { name: "Retry" });
		await expect.poll(() => retries.elements()).toHaveLength(2);
		for (const answer of [
			() => unread.release({ count: 7 }),
			() => trends.release(trend("hourly", 24)),
		]) {
			const button = retries.first();
			await button.click();
			await settle();
			const pressed = document.activeElement;
			expect(pressed?.getAttribute("aria-busy")).toBe("true");
			answer();
			await expect.poll(() => pressed?.isConnected).toBe(false);
			await expect
				.poll(() => document.activeElement !== document.body)
				.toBe(true);
		}
	});

	it("reads out a bar that is pressed, until it is pressed again", async () => {
		vi.mocked(getTrendStats).mockResolvedValue(trend("daily", 4));
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		const bar = page.getByRole("button", { name: /^Apr 2\b/ });

		await bar.click();
		await expect.element(page.getByText("on Apr 2")).toBeVisible();
		await bar.click();
		await expect.element(page.getByText("on Apr 2")).not.toBeInTheDocument();
	});

	it("puts each date under its own point", async () => {
		vi.mocked(getTrendStats).mockResolvedValue(trend("daily", 7));
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await expect.poll(() => axisLabels()).toHaveLength(7);

		const chart = document.querySelector('[data-testid="trend-chart"]');
		const centre = (el: Element) => {
			const box = el.getBoundingClientRect();
			return box.x + box.width / 2;
		};
		const points = [...(chart?.querySelectorAll("button") ?? [])];
		const dates = [...(chart?.querySelectorAll(".tick") ?? [])];
		expect(dates).toHaveLength(4);
		for (const [date, point] of [
			[1, 2],
			[2, 4],
		] as const) {
			const apart =
				centre(dates[date] as Element) - centre(points[point] as Element);
			expect(Math.abs(apart)).toBeLessThan(2);
		}
	});

	it("counts feed entries, and speaks of sources on their own line", async () => {
		vi.mocked(listRSSFeedLinks).mockResolvedValue({ links: [feed("error")] });
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);

		await expect
			.element(page.getByTestId("stat-total-feeds"))
			.toMatchTextContent("Feed entries");
		const note = page.getByText("1 source needs a look");
		await expect.element(note).toBeVisible();
		expect(
			page.getByTestId("stat-total-feeds").element().contains(note.element()),
		).toBe(false);
	});

	it("leaves the focus and the scroll alone on the first load", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await expect
			.element(page.getByTestId("stat-unread-count"))
			.toMatchTextContent("7");
		await settle();

		expect(document.activeElement).toBe(document.body);
	});

	it("is one stop per chart, moved within by the arrow keys", async () => {
		vi.mocked(getTrendStats).mockResolvedValue(trend("daily", 4));
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await expect.poll(() => axisLabels()).toHaveLength(4);
		const stops = () =>
			document.querySelectorAll('[data-testid="trend-chart"] [tabindex="0"]');
		expect(stops()).toHaveLength(3);

		(stops()[0] as HTMLElement).focus();
		await userEvent.keyboard("{ArrowLeft}");
		expect(document.activeElement?.getAttribute("aria-label")).toMatch(/: 3$/);
		await expect.element(page.getByText("on Apr 3, 2026")).toBeVisible();
		await userEvent.keyboard("{Home}");
		expect(document.activeElement?.getAttribute("aria-label")).toMatch(/: 1$/);
		expect(stops()).toHaveLength(3);

		// Alt and an arrow is the browser's own way back.
		const back = new KeyboardEvent("keydown", {
			key: "ArrowRight",
			altKey: true,
			bubbles: true,
			cancelable: true,
		});
		document.activeElement?.dispatchEvent(back);
		expect(back.defaultPrevented).toBe(false);
	});
});
