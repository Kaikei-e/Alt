import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page, userEvent } from "vitest/browser";
import { render } from "vitest-browser-svelte";

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
}));

vi.mock("$app/state", async () => {
	const { SvelteURL } = await import("svelte/reactivity");
	return {
		page: { url: new SvelteURL("http://localhost/recap"), state: {} },
	};
});

vi.mock("#lib/connect/index.js", { spy: true });

import {
	getThreeDayRecap,
	type RecapSearchResultItem,
	searchRecaps,
} from "#lib/connect/index.js";
import {
	createLoadingStore,
	LOADING_STORE_KEY,
} from "#lib/stores/loading.svelte.js";
import { goto } from "$app/navigation";
import { page as appPage } from "$app/state";
import Page from "./+page.svelte";

const VIEWPORTS = [
	{ name: "desktop", width: 1280, height: 800 },
	{ name: "mobile", width: 393, height: 851 },
];

const RECAP = {
	jobId: "job-1",
	executedAt: "2026-04-07T06:00:00Z",
	windowStart: "2026-04-04T06:00:00Z",
	windowEnd: "2026-04-07T06:00:00Z",
	totalArticles: 12,
	genres: [
		{
			genre: "Technology",
			summary: "Compilers got faster.",
			topTerms: [],
			articleCount: 3,
			clusterCount: 1,
			evidenceLinks: [],
			bullets: [],
			references: [],
		},
	],
};

/** What `goto` moves; the app itself only ever reads it. */
const address = appPage.url as unknown as URL;

/** The root layout provides this store to every page. */
const layoutContext = () =>
	new Map([[LOADING_STORE_KEY, createLoadingStore()]]);

describe("Recap page", () => {
	beforeEach(() => {
		vi.mocked(getThreeDayRecap).mockReset();
		vi.mocked(searchRecaps).mockReset();
		address.href = "http://localhost/recap";
		vi.mocked(goto).mockImplementation(async (to) => {
			address.href = new URL(to, address).href;
		});
	});

	it.each(VIEWPORTS)(
		"says the request failed and loads the recap again on $name",
		async ({ width, height }) => {
			vi.mocked(getThreeDayRecap)
				.mockRejectedValueOnce(new ConnectError("upstream", Code.Internal))
				.mockResolvedValueOnce(RECAP);

			await page.viewport(width, height);
			await render(Page, { context: layoutContext() });

			await expect
				.element(page.getByText("Error loading recap"))
				.toBeInTheDocument();
			await expect
				.element(page.getByText("upstream", { exact: true }))
				.toBeInTheDocument();
			expect(
				page.getByText("No recap data available yet").elements(),
			).toHaveLength(0);

			await page.getByRole("button", { name: "Retry" }).click();

			await expect
				.element(page.getByText("Compilers got faster.").first())
				.toBeInTheDocument();
			expect(page.getByText("Error loading recap").elements()).toHaveLength(0);
		},
	);

	it("keeps the empty message when no recap job has finished yet", async () => {
		vi.mocked(getThreeDayRecap).mockRejectedValueOnce(
			new ConnectError("no recap", Code.NotFound),
		);

		await page.viewport(1280, 800);
		await render(Page, { context: layoutContext() });

		await expect
			.element(page.getByText("No recap data available"))
			.toBeInTheDocument();
		expect(page.getByText("Error loading recap").elements()).toHaveLength(0);
	});

	const found = (genre: string): RecapSearchResultItem => ({
		jobId: "job-1",
		genre,
		executedAt: "2026-04-07T06:00:00Z",
		windowDays: 3,
		summary: `What happened in ${genre}.`,
		topTerms: ["example"],
		bullets: [],
	});

	it.each(VIEWPORTS)(
		"shows what a link to a recap search found on $name",
		async ({ width, height }) => {
			address.href = "http://localhost/recap?q=compilers";
			vi.mocked(searchRecaps).mockResolvedValue([found("Technology")]);

			await page.viewport(width, height);
			await render(Page, { context: layoutContext() });

			await expect
				.element(page.getByText("What happened in Technology."))
				.toBeVisible();
			await expect.element(page.getByRole("textbox")).toHaveValue("compilers");
			expect(page.getByTestId("recap-skeleton-container").elements()).toEqual(
				[],
			);
			expect(getThreeDayRecap).not.toHaveBeenCalled();
		},
	);

	it.each(VIEWPORTS)(
		"keeps the search box while its words are deleted, and searches again, on $name",
		async ({ width, height }) => {
			address.href = "http://localhost/recap?q=compilers";
			vi.mocked(searchRecaps)
				.mockResolvedValueOnce([found("Technology")])
				.mockResolvedValueOnce([found("Science")]);
			await page.viewport(width, height);
			await render(Page, { context: layoutContext() });

			const box = page.getByRole("textbox");
			await box.fill("");
			await expect.element(box).toBeVisible();
			await box.fill("telescopes");
			await userEvent.keyboard("{Enter}");

			await expect
				.element(page.getByText("What happened in Science."))
				.toBeVisible();
			expect(
				vi.mocked(searchRecaps).mock.calls.map(([, words]) => words),
			).toEqual(["compilers", "telescopes"]);
			expect(address.search).toBe("?q=telescopes");
		},
	);

	it("asks again when the same words are sent after a failure", async () => {
		address.href = "http://localhost/recap?q=compilers";
		vi.mocked(searchRecaps)
			.mockRejectedValueOnce(new Error("The line dropped"))
			.mockResolvedValueOnce([found("Technology")]);
		await page.viewport(393, 851);
		await render(Page, { context: layoutContext() });
		await expect
			.element(page.getByText("Failed to search recaps."))
			.toBeVisible();

		await page.getByRole("textbox").click();
		await userEvent.keyboard("{Enter}");
		await expect
			.element(page.getByText("What happened in Technology."))
			.toBeVisible();
	});

	it("keeps the latest recap search when an older answer arrives last", async () => {
		address.href = "http://localhost/recap?q=older";
		const older = Promise.withResolvers<RecapSearchResultItem[]>();
		vi.mocked(searchRecaps)
			.mockReturnValueOnce(older.promise)
			.mockResolvedValueOnce([found("Newer")]);
		await page.viewport(1280, 800);
		await render(Page, { context: layoutContext() });

		await page.getByRole("textbox").fill("newer");
		await userEvent.keyboard("{Enter}");
		await expect
			.element(page.getByText("What happened in Newer."))
			.toBeVisible();

		older.resolve([found("Older")]);
		await new Promise((resolve) => setTimeout(resolve, 200));
		await expect
			.element(page.getByText("What happened in Newer."))
			.toBeVisible();
		expect(page.getByText("What happened in Older.").elements()).toEqual([]);
	});

	it.each(VIEWPORTS)(
		"goes back to the latest recap from a search on $name",
		async ({ width, height }) => {
			address.href = "http://localhost/recap?q=compilers";
			vi.mocked(searchRecaps).mockResolvedValue([found("Technology")]);
			vi.mocked(getThreeDayRecap).mockResolvedValue(RECAP);
			await page.viewport(width, height);
			await render(Page, { context: layoutContext() });

			await page.getByRole("button", { name: "Back to latest" }).click();
			await expect
				.element(page.getByText("Compilers got faster.").first())
				.toBeVisible();
			expect(getThreeDayRecap).toHaveBeenCalledTimes(1);
			expect(address.search).toBe("");
		},
	);

	it("takes the loading cover away when the phone is turned upright meanwhile", async () => {
		const answer = Promise.withResolvers<typeof RECAP>();
		vi.mocked(getThreeDayRecap).mockReturnValueOnce(answer.promise);
		const store = createLoadingStore();
		await page.viewport(851, 393);
		await render(Page, { context: new Map([[LOADING_STORE_KEY, store]]) });
		await expect.poll(() => store.isDesktopLoading).toBe(true);

		await page.viewport(393, 851);
		answer.resolve(RECAP);
		await expect
			.element(page.getByText("Compilers got faster.").first())
			.toBeVisible();
		expect(store.isDesktopLoading).toBe(false);
	});
});
