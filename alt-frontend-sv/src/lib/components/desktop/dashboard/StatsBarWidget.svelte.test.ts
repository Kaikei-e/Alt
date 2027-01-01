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

describe("StatsBarWidget", () => {
	it("shows the three figures under their names", async () => {
		await render(StatsBarWidget, { props: live });

		await expect
			.element(page.getByRole("heading", { name: "Alt so far" }))
			.toBeInTheDocument();
		for (const text of [
			"Feeds",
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
			props: { ...live, isConnected: false, hasReceivedStats: false },
		});

		await expect
			.element(page.getByRole("status"))
			.toHaveTextContent("Loading figures…");
		expect(page.getByText("127").elements()).toHaveLength(0);
	});

	it("offers to reconnect when no figures ever arrived", async () => {
		const onReconnect = vi.fn();
		await render(StatsBarWidget, {
			props: {
				...live,
				isConnected: false,
				hasReceivedStats: false,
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
