import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
}));

vi.mock("$app/state", () => ({
	page: { url: new URL("http://localhost/recap") },
}));

vi.mock("#lib/connect/index.js", { spy: true });

import { getThreeDayRecap } from "#lib/connect/index.js";
import {
	createLoadingStore,
	LOADING_STORE_KEY,
} from "#lib/stores/loading.svelte.js";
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

/** The root layout provides this store to every page. */
const layoutContext = () =>
	new Map([[LOADING_STORE_KEY, createLoadingStore()]]);

describe("Recap page", () => {
	beforeEach(() => {
		vi.mocked(getThreeDayRecap).mockReset();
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
});
