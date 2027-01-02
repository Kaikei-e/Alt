import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import StatsBarWidget from "./StatsBarWidget.svelte";

const live = {
	feedAmount: 127,
	totalArticlesAmount: 4231,
	unsummarizedArticlesAmount: 341,
	isConnected: true,
	hasReceivedStats: true,
};

/** What the stream holds before it has delivered anything. */
const nothing = {
	feedAmount: 0,
	totalArticlesAmount: 0,
	unsummarizedArticlesAmount: 0,
	isConnected: false,
	hasReceivedStats: false,
};

describe("StatsBarWidget", () => {
	it("shows the three figures under their names", async () => {
		await render(StatsBarWidget, { props: live });

		await expect
			.element(page.getByRole("heading", { name: "Alt so far" }))
			.toBeInTheDocument();
		for (const text of [
			"Feed entries",
			"127",
			"Articles",
			"4,231",
			"Summarized",
			"3,890",
			"Live",
		]) {
			await expect
				.element(page.getByText(text, { exact: true }))
				.toBeInTheDocument();
		}
	});

	it("says in words when the figures have stopped arriving", async () => {
		await render(StatsBarWidget, { props: { ...live, isConnected: false } });

		await expect
			.element(page.getByText("Offline", { exact: true }))
			.toBeInTheDocument();
	});

	it("shows no zeros before the first figures arrive", async () => {
		await render(StatsBarWidget, {
			props: nothing,
		});

		await expect
			.element(page.getByRole("status"))
			.toHaveTextContent("Loading figures…");
		expect(page.getByText("0", { exact: true }).elements()).toHaveLength(0);
	});

	for (const [when, retryCount] of [
		["is being retried", 1],
		["has run out of retries", 5],
	] as const) {
		it(`keeps the figures it has while a dropped stream ${when}`, async () => {
			const onReconnect = vi.fn();
			const view = await render(StatsBarWidget, { props: live });
			await view.rerender({
				...live,
				isConnected: false,
				hasReceivedStats: false,
				retryCount,
				onReconnect,
			});

			await expect
				.element(page.getByText("4,231", { exact: true }))
				.toBeInTheDocument();
			await expect
				.element(page.getByText("Offline", { exact: true }))
				.toBeInTheDocument();
			expect(page.getByRole("alert").elements()).toHaveLength(0);
			await page.getByRole("button", { name: "Retry" }).click();
			expect(onReconnect).toHaveBeenCalledOnce();
		});
	}

	it("stays Offline while a new connection has delivered nothing yet", async () => {
		await render(StatsBarWidget, {
			props: { ...live, hasReceivedStats: false, retryCount: 1 },
		});

		await expect
			.element(page.getByText("Offline", { exact: true }))
			.toBeInTheDocument();
		expect(page.getByText("Live", { exact: true }).elements()).toHaveLength(0);
		await expect
			.element(page.getByRole("button", { name: "Retry" }))
			.toBeInTheDocument();
	});

	it("offers a retry when no figures ever arrived", async () => {
		const onReconnect = vi.fn();
		await render(StatsBarWidget, {
			props: {
				...nothing,
				retryCount: 2,
				onReconnect,
			},
		});

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent(/Could not load figures\./);
		await page.getByRole("button", { name: "Retry" }).click();
		expect(onReconnect).toHaveBeenCalledOnce();
	});
});
