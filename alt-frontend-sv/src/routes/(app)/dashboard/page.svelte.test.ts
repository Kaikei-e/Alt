import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { getFeedsWithCursorClient } from "#lib/api/client/feeds.js";
import { createClientTransport, getThreeDayRecap } from "#lib/connect/index.js";
import { useFeedStats } from "#lib/hooks/useFeedStats.svelte.js";
import { goto } from "$app/navigation";

// Spy-mode automocks keep every export bound (a factory that enumerates a
// subset turns anything it omits into an import-time SyntaxError) and let each
// test override only what must not really run: navigation and the network.
vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
}));
vi.mock("#lib/api/client/feeds.js", { spy: true });
vi.mock("#lib/connect/index.js", { spy: true });
vi.mock("#lib/hooks/useFeedStats.svelte.js", { spy: true });

import Page from "./+page.svelte";

const PORTRAIT = { width: 820, height: 1180 };
const LANDSCAPE = { width: 1180, height: 820 };

/** The media query listener fires off a browser event, so yield a frame. */
async function settle() {
	await new Promise((resolve) => setTimeout(resolve, 50));
}

describe("Dashboard page", () => {
	beforeEach(() => {
		vi.mocked(goto).mockReset();
		vi.mocked(goto).mockImplementation(async () => {});
		vi.mocked(getFeedsWithCursorClient).mockReset();
		vi.mocked(getFeedsWithCursorClient).mockResolvedValue({
			data: [],
			next_cursor: undefined,
		} as unknown as Awaited<ReturnType<typeof getFeedsWithCursorClient>>);
		vi.mocked(createClientTransport).mockReturnValue(
			{} as ReturnType<typeof createClientTransport>,
		);
		vi.mocked(getThreeDayRecap).mockReset();
		vi.mocked(getThreeDayRecap).mockResolvedValue(
			null as unknown as Awaited<ReturnType<typeof getThreeDayRecap>>,
		);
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

	it.each([
		["a phone", PORTRAIT],
		["a desk", LANDSCAPE],
	])(
		"is read in place on %s, under the same name as the menu",
		async (_, size) => {
			await page.viewport(size.width, size.height);
			await render(Page);
			await settle();

			await expect
				.element(page.getByRole("heading", { level: 1, name: "Daily Pulse" }))
				.toBeInTheDocument();
			await expect
				.element(page.getByRole("heading", { name: "New and unread" }))
				.toBeInTheDocument();
			expect(getFeedsWithCursorClient).toHaveBeenCalledWith(undefined, 5);
			expect(getThreeDayRecap).toHaveBeenCalledOnce();
			expect(goto).not.toHaveBeenCalled();
			expect(document.title).toBe("Daily Pulse - Alt");
		},
	);

	it("asks for the recap again on Retry and keeps the other sections", async () => {
		vi.mocked(getThreeDayRecap).mockRejectedValueOnce(new Error("down"));
		await render(Page);
		await settle();

		await expect
			.element(page.getByRole("heading", { name: "Alt so far" }))
			.toBeInTheDocument();
		await page.getByRole("button", { name: "Retry" }).click();
		await expect.element(page.getByText("No recap yet.")).toBeInTheDocument();
	});
});
