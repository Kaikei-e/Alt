import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
}));

const mockGetLatestLetter = vi.fn();
const mockGetLetterByDate = vi.fn();
const mockGetLetterSources = vi.fn();
const mockRegenerateLatestLetter = vi.fn();

const mockGetLetterEnrichment = vi.fn().mockResolvedValue([]);

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	getLatestLetter: (...args: unknown[]) => mockGetLatestLetter(...args),
	getLetterByDate: (...args: unknown[]) => mockGetLetterByDate(...args),
	getLetterSources: (...args: unknown[]) => mockGetLetterSources(...args),
	getLetterEnrichment: (...args: unknown[]) => mockGetLetterEnrichment(...args),
	regenerateLatestLetter: (...args: unknown[]) =>
		mockRegenerateLatestLetter(...args),
}));

import { goto } from "$app/navigation";
import { useMorningLetter } from "./useMorningLetter.svelte";

const fakeLetter = {
	id: "letter-001",
	targetDate: "2026-04-07",
	editionTimezone: "Asia/Tokyo",
	isDegraded: false,
	body: {
		lead: "Today's key developments...",
		sections: [{ key: "top3", title: "Top Stories", bullets: ["A", "B"] }],
	},
};

const fakeSources = [
	{
		letterId: "letter-001",
		sectionKey: "top3",
		articleId: "art-1",
		sourceType: 1,
		position: 0,
	},
];

describe("useMorningLetter", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it("uses initialLetter immediately without loading flash", () => {
		const ml = useMorningLetter(fakeLetter as never);

		expect(ml.letter).toEqual(fakeLetter);
		expect(ml.letterLoading).toBe(false);
	});

	it("starts with letterLoading=true when no initial data (undefined)", () => {
		const ml = useMorningLetter();

		expect(ml.letter).toBeNull();
		expect(ml.letterLoading).toBe(true);
	});

	it("starts with letterLoading=false when initial is null (NotFound)", () => {
		const ml = useMorningLetter(null);

		expect(ml.letter).toBeNull();
		expect(ml.letterLoading).toBe(false);
	});

	it("fetches latest letter when no initial and fetchLetter is called", async () => {
		mockGetLatestLetter.mockResolvedValue(fakeLetter);
		mockGetLetterSources.mockResolvedValue(fakeSources);

		const ml = useMorningLetter();
		await ml.fetchLetter();

		expect(ml.letter).toEqual(fakeLetter);
		expect(ml.letterLoading).toBe(false);
		expect(mockGetLatestLetter).toHaveBeenCalledTimes(1);
	});

	it("sets error on fetch failure", async () => {
		mockGetLatestLetter.mockRejectedValue(new Error("network error"));

		const ml = useMorningLetter();
		await ml.fetchLetter();

		expect(ml.letter).toBeNull();
		expect(ml.error).toBeInstanceOf(Error);
		expect(ml.letterLoading).toBe(false);
	});

	it("fetches letter by date", async () => {
		mockGetLetterByDate.mockResolvedValue(fakeLetter);
		mockGetLetterSources.mockResolvedValue([]);

		const ml = useMorningLetter();
		await ml.fetchByDate("2026-04-07");

		expect(ml.letter).toEqual(fakeLetter);
		expect(mockGetLetterByDate).toHaveBeenCalledWith(
			expect.anything(),
			"2026-04-07",
		);
		expect(mockGetLatestLetter).not.toHaveBeenCalled();
	});

	it("handles null letter (not found)", async () => {
		mockGetLatestLetter.mockResolvedValue(null);

		const ml = useMorningLetter();
		await ml.fetchLetter();

		expect(ml.letter).toBeNull();
		expect(ml.letterLoading).toBe(false);
		expect(ml.error).toBeNull();
	});

	it("loads sources lazily after letter", async () => {
		mockGetLatestLetter.mockResolvedValue(fakeLetter);
		mockGetLetterSources.mockResolvedValue(fakeSources);

		const ml = useMorningLetter();
		await ml.fetchLetter();

		// Sources should be loaded after letter
		expect(ml.sources).toEqual(fakeSources);
		expect(mockGetLetterSources).toHaveBeenCalledWith(
			expect.anything(),
			"letter-001",
		);
	});

	it("separates letterLoading and sourcesLoading", async () => {
		// Make sources slower than letter
		let resolveSourcesFn: (v: unknown) => void = () => {};
		const sourcesPromise = new Promise((resolve) => {
			resolveSourcesFn = resolve;
		});
		mockGetLatestLetter.mockResolvedValue(fakeLetter);
		mockGetLetterSources.mockReturnValue(sourcesPromise);

		const ml = useMorningLetter();
		await ml.fetchLetter();

		// Letter loaded, sources still loading
		expect(ml.letter).toEqual(fakeLetter);
		expect(ml.letterLoading).toBe(false);
		expect(ml.sourcesLoading).toBe(true);

		// Resolve sources
		resolveSourcesFn?.(fakeSources);
		await sourcesPromise;
		// Wait a tick for state to update
		await new Promise((r) => setTimeout(r, 0));

		expect(ml.sources).toEqual(fakeSources);
		expect(ml.sourcesLoading).toBe(false);
	});

	it("retrySources keeps letter and only retries sources", async () => {
		mockGetLatestLetter.mockResolvedValue(fakeLetter);
		mockGetLetterSources
			.mockRejectedValueOnce(new Error("source error"))
			.mockResolvedValueOnce(fakeSources);

		const ml = useMorningLetter();
		await ml.fetchLetter();

		// First attempt failed sources
		expect(ml.sources).toEqual([]);

		// Retry sources only
		await ml.retrySources();

		expect(ml.letter).toEqual(fakeLetter); // letter unchanged
		expect(ml.sources).toEqual(fakeSources);
		expect(mockGetLatestLetter).toHaveBeenCalledTimes(1); // not re-fetched
		expect(mockGetLetterSources).toHaveBeenCalledTimes(2);
	});

	describe("when an older request answers after a newer one", () => {
		const newerLetter = {
			...fakeLetter,
			id: "letter-002",
			targetDate: "2026-04-06",
		};

		function heldOnce(rpc: typeof mockGetLetterByDate) {
			let resolve: (value: unknown) => void = () => {};
			let reject: (reason: Error) => void = () => {};
			rpc.mockImplementationOnce(
				() =>
					new Promise((res, rej) => {
						resolve = res;
						reject = rej;
					}),
			);
			return {
				answer: (how: "failure" | "success", value: unknown) =>
					how === "failure" ? reject(new Error("late")) : resolve(value),
			};
		}

		const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

		beforeEach(() => {
			mockGetLetterSources.mockResolvedValue([]);
		});

		it.each(["failure", "success"] as const)(
			"keeps the newer letter after a late %s",
			async (how) => {
				const older = heldOnce(mockGetLetterByDate);
				mockGetLetterByDate.mockResolvedValueOnce(newerLetter);
				const ml = useMorningLetter();
				void ml.fetchByDate("2026-04-07");
				await ml.fetchByDate("2026-04-06");

				older.answer(how, fakeLetter);
				await settle();

				expect(ml.letter).toEqual(newerLetter);
				expect(ml.error).toBeNull();
			},
		);

		it("keeps loading while the newer request is still open", async () => {
			const older = heldOnce(mockGetLetterByDate);
			heldOnce(mockGetLetterByDate);
			const ml = useMorningLetter();
			void ml.fetchByDate("2026-04-07");
			void ml.fetchByDate("2026-04-06");

			older.answer("failure", null);
			await settle();

			expect(ml.letterLoading).toBe(true);
			expect(ml.error).toBeNull();
		});

		it.each(["failure", "success"] as const)(
			"keeps the newer letter's sources after a late %s",
			async (how) => {
				const newerSources = [{ ...fakeSources[0], letterId: "letter-002" }];
				const older = heldOnce(mockGetLetterSources);
				mockGetLetterSources.mockResolvedValueOnce(newerSources);
				mockGetLetterByDate
					.mockResolvedValueOnce(fakeLetter)
					.mockResolvedValueOnce(newerLetter);
				const ml = useMorningLetter();
				await ml.fetchByDate("2026-04-07");
				await ml.fetchByDate("2026-04-06");
				await settle();

				older.answer(how, fakeSources);
				await settle();

				expect(ml.sources).toEqual(newerSources);
				expect(ml.sourcesError).toBe(false);
			},
		);

		it.each(["failure", "success"] as const)(
			"keeps the newer letter's related stories after a late %s",
			async (how) => {
				const newerStories = [{ articleId: "art-2" }];
				const older = heldOnce(mockGetLetterEnrichment);
				mockGetLetterEnrichment.mockResolvedValueOnce(newerStories);
				mockGetLetterByDate
					.mockResolvedValueOnce(fakeLetter)
					.mockResolvedValueOnce(newerLetter);
				const ml = useMorningLetter();
				await ml.fetchByDate("2026-04-07");
				await ml.fetchByDate("2026-04-06");
				await settle();

				older.answer(how, [{ articleId: "art-1" }]);
				await settle();

				expect(ml.enrichments).toEqual(newerStories);
				expect(ml.enrichmentsError).toBe(false);
			},
		);

		it("does not show one letter's sources and related stories under the next", async () => {
			mockGetLetterSources.mockResolvedValueOnce(fakeSources);
			mockGetLetterEnrichment.mockResolvedValueOnce([{ articleId: "art-1" }]);
			mockGetLetterByDate
				.mockResolvedValueOnce(fakeLetter)
				.mockResolvedValueOnce(newerLetter);
			const ml = useMorningLetter();
			await ml.fetchByDate("2026-04-07");
			await settle();
			heldOnce(mockGetLetterSources);
			heldOnce(mockGetLetterEnrichment);
			await ml.fetchByDate("2026-04-06");
			await settle();

			expect(ml.sources).toEqual([]);
			expect(ml.enrichments).toEqual([]);
		});
	});

	it("regenerate() sets letter and surfaces cooldown when rate-limited", async () => {
		const fakeLetter = { id: "fresh", targetDate: "2026-04-13" };

		mockRegenerateLatestLetter.mockResolvedValueOnce({
			letter: fakeLetter,
			regenerated: true,
			retryAfterSeconds: 0,
		});

		const ml = useMorningLetter(null);
		const first = await ml.regenerate();
		expect(first.regenerated).toBe(true);
		expect(ml.letter).toEqual(fakeLetter);
		expect(ml.regenerateCooldownMsg).toBeNull();

		mockRegenerateLatestLetter.mockResolvedValueOnce({
			letter: fakeLetter,
			regenerated: false,
			retryAfterSeconds: 600,
		});
		const second = await ml.regenerate();
		expect(second.regenerated).toBe(false);
		expect(ml.regenerateCooldownMsg).toMatch(/10 minutes/);
	});

	it("leaves the reader on the screen when the session has ended", async () => {
		const unauthError = Object.assign(new Error("unauthenticated"), {
			code: 16,
			name: "ConnectError",
		});
		mockGetLatestLetter.mockRejectedValue(unauthError);

		const ml = useMorningLetter();
		await ml.fetchLetter();

		expect(goto).not.toHaveBeenCalled();
		expect(ml.error).toBe(unauthError);
	});
});
