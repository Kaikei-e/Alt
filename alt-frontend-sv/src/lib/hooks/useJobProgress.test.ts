import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("svelte", () => ({ onDestroy: () => {} }));
vi.mock("#lib/api/client/dashboard.js", () => ({ getJobProgress: vi.fn() }));

import { getJobProgress } from "#lib/api/client/dashboard.js";
import { type JobProgressEvent, TIME_WINDOWS } from "#lib/schema/dashboard.js";
import { useJobProgress } from "./useJobProgress.svelte";

const answer = (jobs: number) =>
	({ stats: { total_jobs_24h: jobs } }) as JobProgressEvent;

/** Answers each request only when the test says so, by its window. */
function heldAnswers() {
	const held = new Map<
		number | undefined,
		(progress: JobProgressEvent) => void
	>();
	vi.mocked(getJobProgress).mockImplementation(
		(_fetch, options) =>
			new Promise((resolve) => held.set(options?.windowSeconds, resolve)),
	);
	return held;
}

describe("useJobProgress", () => {
	beforeEach(() => {
		vi.mocked(getJobProgress).mockReset();
		vi.spyOn(console, "error").mockImplementation(() => {});
	});

	afterEach(() => {
		vi.useRealTimers();
		vi.restoreAllMocks();
	});

	it("shows the window chosen last, whichever answer comes last", async () => {
		const held = heldAnswers();
		const jobs = useJobProgress({ pollInterval: 0 });
		const day = jobs.fetchData("24h");
		const week = jobs.fetchData("7d");

		held.get(TIME_WINDOWS["7d"])?.(answer(7));
		await week;
		expect(jobs.loading).toBe(false);
		held.get(TIME_WINDOWS["24h"])?.(answer(24));
		await day;

		expect(jobs.currentWindow).toBe("7d");
		expect(jobs.data?.stats.total_jobs_24h).toBe(7);
	});

	it("goes back to the first window while the second is still loading", async () => {
		const held = heldAnswers();
		const jobs = useJobProgress({ pollInterval: 0 });
		jobs.setWindow("7d");
		jobs.setWindow("24h");

		held.get(TIME_WINDOWS["24h"])?.(answer(24));
		held.get(TIME_WINDOWS["7d"])?.(answer(7));
		await vi.waitFor(() => expect(jobs.loading).toBe(false));

		expect(jobs.currentWindow).toBe("24h");
		expect(jobs.data?.stats.total_jobs_24h).toBe(24);
	});

	it("says when polling fails, until a poll succeeds again", async () => {
		vi.useFakeTimers();
		vi.mocked(getJobProgress)
			.mockRejectedValueOnce(new Error("Failed to fetch job progress: 502"))
			.mockResolvedValueOnce(answer(1));
		const jobs = useJobProgress({ pollInterval: 1000 });
		jobs.startPolling();

		await vi.advanceTimersByTimeAsync(1000);
		expect(jobs.error).toBe("Failed to fetch job progress: 502");

		await vi.advanceTimersByTimeAsync(1000);
		expect(jobs.error).toBeNull();
		expect(jobs.data?.stats.total_jobs_24h).toBe(1);
		jobs.stopPolling();
	});
});
