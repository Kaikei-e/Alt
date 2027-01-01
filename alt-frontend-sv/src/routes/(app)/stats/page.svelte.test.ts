import { Chart } from "chart.js";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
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
import { useFeedStats } from "#lib/hooks/useFeedStats.svelte.js";

// Spy-mode automocks keep every export bound and let each test override only
// the network calls.
vi.mock("#lib/api/client/feeds.js", { spy: true });
vi.mock("#lib/api/client/stats.js", { spy: true });
vi.mock("#lib/connect/feeds.js", { spy: true });
vi.mock("#lib/hooks/useFeedStats.svelte.js", { spy: true });

import type { TrendDataResponse } from "#lib/schema/stats.js";
import Page from "./+page.svelte";

const PORTRAIT = { width: 820, height: 1180 };
const LANDSCAPE = { width: 1180, height: 820 };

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

	it("fetches only the figures the opening viewport actually shows", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await settle();

		expect(getTrendStats).toHaveBeenCalledTimes(1);
		expect(getDetailedFeedStatsClient).not.toHaveBeenCalled();
	});

	it("fills in the phone ledger when the tablet is rotated upright", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await settle();

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle();

		// The two viewports show different figures from different endpoints, and
		// `onMount` fetched exactly one set — so rotating used to land on a
		// ledger that stayed on "Loading…" for good.
		await expect
			.element(page.getByTestId("stat-total-articles"))
			.toMatchTextContent("345");
		await expect
			.element(page.getByTestId("stat-unread-count"))
			.toMatchTextContent("7");
	});

	it("fills in the trend charts when a phone ledger is turned into landscape", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle();
		expect(getTrendStats).not.toHaveBeenCalled();

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle();

		expect(getTrendStats).toHaveBeenCalledTimes(1);
	});

	it("does not re-fetch a side it has already loaded", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await settle();

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle();
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle();

		// Rotation is cheap and repeatable; a reader flipping the phone must not
		// spend a request each way.
		expect(getTrendStats).toHaveBeenCalledTimes(1);
		expect(getDetailedFeedStatsClient).toHaveBeenCalledTimes(1);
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

	/** The axis labels of the first chart on screen, or null without a chart. */
	function axisLabels(): unknown[] | null {
		const canvas = document.querySelector("canvas");
		return (canvas && Chart.getChart(canvas)?.data.labels) ?? null;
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

		await page.getByRole("button", { name: "7D" }).click();
		await expect
			.element(page.getByText("Trend request failed"))
			.toBeInTheDocument();
		expect(axisLabels()).toBeNull();

		await page.getByRole("button", { name: "Retry" }).click();
		await vi.waitFor(() => expect(axisLabels()).toHaveLength(8));
		expect(getTrendStats).toHaveBeenLastCalledWith("7d");
		expect(page.getByText("Trend request failed").elements()).toHaveLength(0);
	});

	it("does not say there is no data when the first load fails, and loads it again", async () => {
		vi.mocked(getTrendStats)
			.mockRejectedValueOnce(new Error("Trend request failed"))
			.mockResolvedValueOnce(trend("hourly", 24));

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);

		await expect
			.element(page.getByText("Trend request failed"))
			.toBeInTheDocument();
		await settle();
		expect(page.getByText("No data available").elements()).toHaveLength(0);

		await page.getByRole("button", { name: "Retry" }).click();
		await vi.waitFor(() => expect(axisLabels()).toHaveLength(24));
	});

	it("says there is no data when the window is empty", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);

		await expect
			.element(page.getByText("No data available").first())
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

		await page.getByRole("button", { name: "4H", exact: true }).click();
		await page.getByRole("button", { name: "7D" }).click();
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
			await page.getByRole("button", { name: "4H", exact: true }).click();
			await page.getByRole("button", { name: "7D" }).click();
			await page.getByRole("button", { name: "4H", exact: true }).click();
			await vi.waitFor(() => expect(axisLabels()).toHaveLength(4));

			if (late === "answer") {
				deliverOld(trend("hourly", 5));
			} else {
				failOld(new Error("Trend request failed"));
			}
			await settle();

			expect(page.getByText("Trend request failed").elements()).toHaveLength(0);
			expect(axisLabels()).toHaveLength(4);
		},
	);

	it("shows zero on the phone when a live counter falls to zero", async () => {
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

		// Connected, but no counter has arrived: the ledger's own figure stands.
		await expect.element(page.getByText("Live")).toBeInTheDocument();
		await expect.element(unsummarized).toMatchTextContent("6");

		frame(3);
		await expect.element(unsummarized).toMatchTextContent("3");
		frame(0, true);
		await settle();
		await expect.element(unsummarized).toMatchTextContent("3");

		frame(0);
		await expect.element(unsummarized).toMatchTextContent("0");
	});
});
