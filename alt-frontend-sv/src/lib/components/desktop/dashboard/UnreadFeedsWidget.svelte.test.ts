import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { MOCK_FEEDS } from "./dashboard-fixtures";
import UnreadFeedsWidget from "./UnreadFeedsWidget.svelte";

const ready = { feeds: MOCK_FEEDS, isLoading: false, error: null };

describe("UnreadFeedsWidget", () => {
	it("lists the new articles as links to their source", async () => {
		await render(UnreadFeedsWidget, { props: ready });

		await expect
			.element(page.getByRole("heading", { name: "New and unread" }))
			.toBeInTheDocument();
		const row = page.getByRole("link", { name: /TSMC Expands 3nm/ });
		await expect
			.element(row)
			.toHaveAttribute("href", "https://example.com/tsmc-3nm");
		await expect.element(row).toHaveAttribute("target", "_blank");
		await expect.element(row).toMatchTextContent(/Reuters/);
		await expect
			.element(page.getByRole("link", { name: /OpenAI Releases GPT-5/ }))
			.toBeInTheDocument();
	});

	it("leads on to the Library", async () => {
		await render(UnreadFeedsWidget, { props: ready });

		await expect
			.element(page.getByRole("link", { name: "See all" }))
			.toHaveAttribute("href", "/feeds");
	});

	it("says in words that it is loading", async () => {
		await render(UnreadFeedsWidget, {
			props: { feeds: [], isLoading: true, error: null },
		});

		await expect
			.element(page.getByRole("status"))
			.toHaveTextContent("Loading new articles…");
	});

	it("says there is nothing unread", async () => {
		await render(UnreadFeedsWidget, {
			props: { feeds: [], isLoading: false, error: null },
		});

		await expect
			.element(page.getByText("No unread articles."))
			.toBeInTheDocument();
	});

	it("says it could not load the articles, without the server's words, and retries", async () => {
		const onRetry = vi.fn();
		await render(UnreadFeedsWidget, {
			props: {
				feeds: [],
				isLoading: false,
				error: new Error("Network failure"),
				onRetry,
			},
		});

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent(/Could not load new articles\./);
		expect(page.getByText("Network failure").elements()).toHaveLength(0);
		await page.getByRole("button", { name: "Retry" }).click();
		expect(onRetry).toHaveBeenCalledOnce();
	});
});
