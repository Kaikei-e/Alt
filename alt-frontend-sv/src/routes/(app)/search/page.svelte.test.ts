import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { GlobalSearchResult } from "#lib/connect/global_search.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";

const { pageState } = vi.hoisted(() => {
	const value: { url: URL } = {
		url: new URL("http://localhost/search?q=consensus"),
	};
	return {
		pageState: {
			get url() {
				return value.url;
			},
			set url(next: URL) {
				value.url = next;
			},
			state: {},
		},
	};
});

vi.mock("$app/state", () => ({ page: pageState }));

const { gotoMock, searchEverythingMock, createClientTransportMock } =
	vi.hoisted(() => ({
		gotoMock: vi.fn(),
		searchEverythingMock: vi.fn(),
		createClientTransportMock: vi.fn(() => ({})),
	}));

vi.mock("$app/navigation", () => ({
	goto: gotoMock,
}));

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: createClientTransportMock,
}));

vi.mock("#lib/connect/global_search.js", () => ({
	searchEverything: searchEverythingMock,
}));

import Page from "./+page.svelte";

const SEARCH_RESULT: GlobalSearchResult = {
	query: "consensus",
	searchedAt: "2026-04-07T00:00:00Z",
	articleSection: {
		hits: [
			{
				id: "art-1",
				title: "Raft Consensus Paper",
				snippet: "Understandable distributed consensus",
				link: "https://example.com/raft",
				tags: ["raft"],
				matchedFields: ["title"],
			},
		],
		estimatedTotal: 1,
		hasMore: false,
	},
	recapSection: {
		hits: [],
		estimatedTotal: 0,
		hasMore: false,
	},
	tagSection: {
		hits: [],
		total: 0,
	},
	degradedSections: [],
};

const NOTHING: GlobalSearchResult = {
	...SEARCH_RESULT,
	articleSection: { hits: [], estimatedTotal: 0, hasMore: false },
};

const box = () => page.getByRole("searchbox");
const focused = () => document.activeElement?.getAttribute("type");

describe("/search/+page.svelte", () => {
	beforeEach(() => {
		pageState.url = new URL("http://localhost/search?q=consensus");
		gotoMock.mockReset();
		searchEverythingMock.mockReset();
		searchEverythingMock.mockResolvedValue(SEARCH_RESULT);
		vi.restoreAllMocks();
		vi.spyOn(readTodayQueue, "refresh").mockResolvedValue(undefined);
	});

	it("is named Search and has one primary action", async () => {
		await render(Page);

		await expect
			.element(page.getByRole("heading", { level: 1, name: "Search" }))
			.toBeInTheDocument();
		await expect.element(page.getByText("Raft Consensus Paper")).toBeVisible();
		expect(
			document.querySelectorAll(
				".a-btn:not(.a-btn--quiet):not(.a-btn--secondary):not(.a-btn--danger)",
			),
		).toHaveLength(1);
	});

	it("searches ?q= on mount, and Clear empties the box, the results and the address", async () => {
		await render(Page);

		await expect.element(page.getByText("Raft Consensus Paper")).toBeVisible();
		expect(searchEverythingMock).toHaveBeenCalledWith(
			expect.anything(),
			"consensus",
			undefined,
		);

		await page.getByRole("button", { name: "Clear" }).click();

		expect(gotoMock).toHaveBeenCalledWith("/search", {
			replace: true,
			reset: false,
		});
		await expect.element(box()).toHaveValue("");
		await expect
			.element(page.getByText("Search your articles, recaps and tags."))
			.toBeVisible();
		await expect.poll(focused).toBe("search");
	});

	it("names what is unavailable and what is complete, and Retry asks again", async () => {
		searchEverythingMock.mockResolvedValueOnce({
			...SEARCH_RESULT,
			tagSection: undefined,
			degradedSections: ["tags"],
		});

		await render(Page);

		await expect
			.element(page.getByRole("status"))
			.toMatchTextContent(
				/Tags are unavailable\. Articles and recaps are complete\./,
			);
		await expect
			.element(page.getByText("No matching tags."))
			.not.toBeInTheDocument();

		await page.getByRole("button", { name: "Retry" }).click();

		await expect.poll(() => searchEverythingMock.mock.calls.length).toBe(2);
		await expect
			.element(page.getByText(/are unavailable/))
			.not.toBeInTheDocument();
		await expect.poll(focused).toBe("search");
	});

	it("keeps the results on screen while and after a Retry fails", async () => {
		searchEverythingMock.mockResolvedValueOnce({
			...SEARCH_RESULT,
			degradedSections: ["recaps", "tags"],
		});
		await render(Page);
		const retried = Promise.withResolvers<GlobalSearchResult>();
		searchEverythingMock.mockReturnValueOnce(retried.promise);

		await page.getByRole("button", { name: "Retry" }).click();
		await expect.element(page.getByText("Raft Consensus Paper")).toBeVisible();
		retried.reject(new ConnectError("Please try again.", Code.Unavailable));

		await expect.element(page.getByText("Could not search.")).toBeVisible();
		await expect.element(page.getByText("Raft Consensus Paper")).toBeVisible();
	});

	it("says it could not search, with the server's sentence and what is kept", async () => {
		searchEverythingMock.mockRejectedValueOnce(
			new ConnectError("Please try again.", Code.Unavailable),
		);
		await render(Page);

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent(
				/Could not search\.\s*Please try again\. Your words are kept\./,
			);
		await expect.element(box()).toHaveValue("consensus");

		await page.getByRole("button", { name: "Retry" }).click();

		await expect.element(page.getByText("Raft Consensus Paper")).toBeVisible();
		await expect.poll(focused).toBe("search");
	});

	it("says it is searching before the answer is in", async () => {
		searchEverythingMock.mockReturnValueOnce(new Promise(() => {}));
		await render(Page);

		await expect
			.element(page.getByRole("status"))
			.toHaveTextContent("Searching…");
	});

	it("says what was searched for when nothing matches, and offers Augur", async () => {
		pageState.url = new URL("http://localhost/search?q=fuel%20deadline");
		searchEverythingMock.mockResolvedValue(NOTHING);
		await render(Page);

		await expect
			.element(page.getByText("Nothing matches “fuel deadline”."))
			.toBeVisible();
		await expect
			.element(page.getByRole("link", { name: "Ask Augur instead" }))
			.toHaveAttribute("href", "/augur?q=fuel%20deadline");
	});

	it("searches the words in the box when Search is pressed, and puts them in the address", async () => {
		pageState.url = new URL("http://localhost/search");
		await render(Page);

		await box().fill("raft");
		await page.getByRole("button", { name: "Search", exact: true }).click();

		expect(gotoMock).toHaveBeenCalledWith("/search?q=raft", {
			replace: true,
			reset: false,
		});
		await expect.element(page.getByText("Raft Consensus Paper")).toBeVisible();
	});

	it("takes new words while the last ones are still on their way", async () => {
		pageState.url = new URL("http://localhost/search?q=slow");
		searchEverythingMock.mockReturnValueOnce(new Promise(() => {}));
		await render(Page);

		await box().fill("raft");
		await page.getByRole("button", { name: "Search", exact: true }).click();

		await expect.element(page.getByText("Raft Consensus Paper")).toBeVisible();
	});

	it("offers Clear as soon as words are typed, and while it searches", async () => {
		pageState.url = new URL("http://localhost/search");
		searchEverythingMock.mockReturnValue(new Promise(() => {}));
		await render(Page);
		const clear = page.getByRole("button", { name: "Clear" });
		await expect.element(clear).not.toBeInTheDocument();

		await box().fill("raft");
		await expect.element(clear).toBeVisible();
		await page.getByRole("button", { name: "Search", exact: true }).click();
		await box().fill("");
		await expect.element(clear).toBeVisible();
		await clear.click();

		await expect
			.element(page.getByText("Search your articles, recaps and tags."))
			.toBeVisible();
	});

	it("says it is searching during a Retry that has nothing to show yet", async () => {
		searchEverythingMock.mockRejectedValueOnce(
			new ConnectError("Please try again.", Code.Unavailable),
		);
		await render(Page);
		await expect.element(page.getByRole("alert")).toBeVisible();
		searchEverythingMock.mockReturnValueOnce(new Promise(() => {}));

		await page.getByRole("button", { name: "Retry" }).click();

		await expect.element(page.getByRole("status")).toHaveTextContent(
			"Searching…",
		);
		await expect
			.element(page.getByText("Search your articles, recaps and tags."))
			.not.toBeInTheDocument();
		await expect.poll(focused).toBe("search");
	});

	it("marks a hit that is already in Read today", async () => {
		vi.spyOn(readTodayQueue, "isQueued").mockImplementation(
			(id) => id === "art-1",
		);
		await render(Page);

		await expect
			.element(page.getByText(/in Read today/))
			.toBeInTheDocument();
		expect(readTodayQueue.refresh).toHaveBeenCalledTimes(1);
	});
});
