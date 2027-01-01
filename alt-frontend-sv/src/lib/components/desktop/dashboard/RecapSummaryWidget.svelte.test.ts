import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { MOCK_RECAP } from "./dashboard-fixtures";
import RecapSummaryWidget from "./RecapSummaryWidget.svelte";

const ready = { recapData: MOCK_RECAP, isLoading: false, error: null };

describe("RecapSummaryWidget", () => {
	it("leads with the first genre and offers one way into the recap", async () => {
		await render(RecapSummaryWidget, { props: ready });

		await expect
			.element(page.getByRole("heading", { level: 2, name: "Technology" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByText(/^3-day recap · Apr 10.* · 45 articles$/))
			.toBeInTheDocument();
		await expect
			.element(page.getByText(/AI infrastructure spending continues/))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Open recap" }))
			.toHaveAttribute("href", "/recap");
	});

	it("lists the other genres with their article counts", async () => {
		await render(RecapSummaryWidget, { props: ready });

		await expect
			.element(page.getByRole("heading", { name: "Also in the recap" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: /Policy & Regulation/ }))
			.toMatchTextContent(/28 articles/);
		await expect
			.element(page.getByRole("link", { name: /Research/ }))
			.toHaveAttribute("href", "/recap");
	});

	it("says in words that it is loading", async () => {
		await render(RecapSummaryWidget, {
			props: { recapData: null, isLoading: true, error: null },
		});

		await expect
			.element(page.getByRole("status"))
			.toHaveTextContent("Loading the recap…");
	});

	it("says there is no recap yet", async () => {
		await render(RecapSummaryWidget, {
			props: { recapData: null, isLoading: false, error: null },
		});

		await expect.element(page.getByText("No recap yet.")).toBeInTheDocument();
	});

	it("says it could not load the recap, without the server's words, and retries", async () => {
		const onRetry = vi.fn();
		await render(RecapSummaryWidget, {
			props: {
				recapData: null,
				isLoading: false,
				error: new Error("Service unavailable"),
				onRetry,
			},
		});

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent(/Could not load the recap\./);
		expect(page.getByText("Service unavailable").elements()).toHaveLength(0);
		await page.getByRole("button", { name: "Retry" }).click();
		expect(onRetry).toHaveBeenCalledOnce();
	});
});
