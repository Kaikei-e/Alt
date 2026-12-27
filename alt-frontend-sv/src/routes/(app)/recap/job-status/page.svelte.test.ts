import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

vi.mock("#lib/api/client/dashboard.js", { spy: true });

import { getJobProgress } from "#lib/api/client/dashboard.js";
import {
	createLoadingStore,
	LOADING_STORE_KEY,
} from "#lib/stores/loading.svelte.js";
import Page from "./+page.svelte";

describe("Job status page", () => {
	beforeEach(() => {
		vi.mocked(getJobProgress).mockReset();
	});

	it("keeps the jobs on a phone when a later request fails, and says so", async () => {
		vi.mocked(getJobProgress)
			.mockResolvedValueOnce({
				active_job: null,
				recent_jobs: [],
				stats: {
					success_rate_24h: 1,
					avg_duration_secs: 60,
					total_jobs_24h: 3,
					running_jobs: 0,
					failed_jobs_24h: 0,
				},
				user_context: null,
			})
			.mockRejectedValue(new Error("Failed to fetch job progress: 502"));

		await page.viewport(393, 851);
		await render(Page, {
			context: new Map([[LOADING_STORE_KEY, createLoadingStore()]]),
		});
		await page.getByRole("button", { name: "7d" }).click();

		await expect
			.element(page.getByText(/Failed to fetch job progress: 502/))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("button", { name: "7d" }))
			.toBeInTheDocument();
	});
});
