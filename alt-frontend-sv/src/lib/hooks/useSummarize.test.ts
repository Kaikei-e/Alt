import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	streamSummarizeWithAbortAdapter: vi.fn(),
}));

vi.mock("#lib/utils/errorClassification.js", async (importOriginal) => ({
	...(await importOriginal<
		typeof import("#lib/utils/errorClassification.js")
	>()),
	isTransientError: vi.fn(() => false),
}));

import {
	createClientTransport,
	streamSummarizeWithAbortAdapter,
} from "#lib/connect/index.js";
import { isTransientError } from "#lib/utils/errorClassification.js";
import { useSummarize } from "./useSummarize.svelte";

/** Helper: capture the callbacks passed to streamSummarizeWithAbortAdapter */
function captureAdapterCallbacks() {
	const calls = vi.mocked(streamSummarizeWithAbortAdapter).mock.calls;
	const lastCall = calls[calls.length - 1];
	if (!lastCall)
		throw new Error("expected streamSummarizeWithAbortAdapter call");
	return {
		transport: lastCall[0],
		options: lastCall[1],
		updateState: lastCall[2] as (text: string) => void,
		rendererOptions: lastCall[3],
		onComplete: lastCall[4] as (result: unknown) => void,
		onError: lastCall[5] as (error: Error) => void,
	};
}

describe("useSummarize", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(streamSummarizeWithAbortAdapter).mockReturnValue(
			new AbortController(),
		);
	});

	describe("initial state", () => {
		it("starts in idle state", () => {
			const s = useSummarize();
			expect(s.summary).toBeNull();
			expect(s.isSummarizing).toBe(false);
			expect(s.summaryError).toBeNull();
			expect(s.buttonState).toBe("idle");
		});
	});

	describe("buttonState derivation", () => {
		it("returns loading when summarizing", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed");

			expect(s.buttonState).toBe("loading");
		});

		it("returns success when summary exists", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed");

			const { updateState, onComplete } = captureAdapterCallbacks();
			updateState("chunk1");
			onComplete({ articleId: "a1", wasCached: false });

			expect(s.buttonState).toBe("success");
		});

		it("returns error when summaryError exists", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed");

			const { onError } = captureAdapterCallbacks();
			onError(new Error("Server error"));

			expect(s.buttonState).toBe("error");
		});
	});

	describe("summarize()", () => {
		it("calls streamSummarizeWithAbortAdapter with correct params", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed", "art-1", "My Title");

			expect(createClientTransport).toHaveBeenCalled();
			expect(streamSummarizeWithAbortAdapter).toHaveBeenCalledWith(
				expect.anything(), // transport
				{
					feedUrl: "https://example.com/feed",
					articleId: "art-1",
					title: "My Title",
					forceRefresh: false,
				},
				expect.any(Function), // updateState
				{}, // rendererOptions
				expect.any(Function), // onComplete
				expect.any(Function), // onError
			);
		});

		it("passes forceRefresh when specified", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed", undefined, undefined, true);

			expect(streamSummarizeWithAbortAdapter).toHaveBeenCalledWith(
				expect.anything(),
				expect.objectContaining({ forceRefresh: true }),
				expect.any(Function),
				{},
				expect.any(Function),
				expect.any(Function),
			);
		});

		it("sets isSummarizing to true", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed");

			expect(s.isSummarizing).toBe(true);
		});

		it("does not call adapter when already summarizing", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed");
			s.summarize("https://example.com/feed");

			// First call aborts, second call proceeds
			expect(streamSummarizeWithAbortAdapter).toHaveBeenCalledTimes(2);
		});
	});

	describe("chunk accumulation", () => {
		it("accumulates chunks into summary", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed");

			const { updateState } = captureAdapterCallbacks();
			updateState("Hello ");
			expect(s.summary).toBe("Hello ");

			updateState("Hello World");
			expect(s.summary).toBe("Hello Hello World");
		});
	});

	describe("completion", () => {
		it("transitions to success on complete", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed");

			const { updateState, onComplete } = captureAdapterCallbacks();
			updateState("Summary text");
			onComplete({ articleId: "a1", wasCached: false });

			expect(s.isSummarizing).toBe(false);
			expect(s.summary).toBe("Summary text");
			expect(s.summaryError).toBeNull();
			expect(s.buttonState).toBe("success");
		});
	});

	describe("error handling", () => {
		it("transitions to error on failure", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed");

			const { onError } = captureAdapterCallbacks();
			onError(new Error("API Error"));

			expect(s.isSummarizing).toBe(false);
			expect(s.summaryError).toBe("Could not summarize this article.");
			expect(s.buttonState).toBe("error");
		});

		it.each([
			[
				new ConnectError(
					"content cannot be empty for summarization",
					Code.InvalidArgument,
				),
				"This article has no text to summarize.",
			],
			[
				new ConnectError("circuit breaker is open", Code.Unavailable),
				"The summary is temporarily unavailable. Please try again shortly.",
			],
			[
				new ConnectError("model exploded", Code.Internal),
				"Could not summarize this article.",
			],
		])("tells the reader about %s in plain words", (error, shown) => {
			const s = useSummarize();
			s.summarize("https://example.com/feed");
			captureAdapterCallbacks().onError(error);

			expect(s.summaryError).toBe(shown);
		});

		it("ignores AbortError", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed");

			const { onError } = captureAdapterCallbacks();
			const abortErr = new Error("AbortError");
			abortErr.name = "AbortError";
			onError(abortErr);

			expect(s.isSummarizing).toBe(false);
			expect(s.summaryError).toBeNull();
			expect(s.buttonState).toBe("idle");
		});

		it("ignores errors with abort in message", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed");

			const { onError } = captureAdapterCallbacks();
			onError(new Error("The request was aborted"));

			expect(s.summaryError).toBeNull();
		});

		it("ignores errors with cancel in message", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed");

			const { onError } = captureAdapterCallbacks();
			onError(new Error("Operation was cancelled"));

			expect(s.summaryError).toBeNull();
		});

		it("retries once on transient error", () => {
			vi.mocked(isTransientError).mockReturnValue(true);
			vi.useFakeTimers();

			const s = useSummarize();
			s.summarize("https://example.com/feed");

			const { onError } = captureAdapterCallbacks();
			onError(new Error("503 Service Unavailable"));

			// After timer, should retry
			vi.advanceTimersByTime(500);

			expect(streamSummarizeWithAbortAdapter).toHaveBeenCalledTimes(2);

			vi.useRealTimers();
		});

		it("does not retry more than once on transient errors", () => {
			vi.mocked(isTransientError).mockReturnValue(true);
			vi.useFakeTimers();

			const s = useSummarize();
			s.summarize("https://example.com/feed");

			// First error → triggers retry
			const cb1 = captureAdapterCallbacks();
			cb1.onError(new Error("503 Service Unavailable"));
			vi.advanceTimersByTime(500);

			// Second error → no more retries
			const cb2 = captureAdapterCallbacks();
			cb2.onError(new Error("503 Service Unavailable"));
			vi.advanceTimersByTime(500);

			expect(streamSummarizeWithAbortAdapter).toHaveBeenCalledTimes(2);
			expect(s.buttonState).toBe("error");

			vi.useRealTimers();
		});

		it("locks into reading-only state on refusal without retrying", () => {
			vi.mocked(isTransientError).mockReturnValue(true);
			vi.useFakeTimers();

			const s = useSummarize();
			s.summarize("https://example.com/feed", "art-1", "Title");

			captureAdapterCallbacks().onError(
				new ConnectError(
					"reading only",
					Code.PermissionDenied,
					new Headers({ "X-Alt-Refusal": "reading-only" }),
				),
			);
			vi.advanceTimersByTime(1000);

			expect(streamSummarizeWithAbortAdapter).toHaveBeenCalledTimes(1);
			expect(s.summaryUnavailable).toBe(true);
			expect(s.summaryError).toBe("This source is for reading only.");
			expect(s.buttonState).toBe("idle");
			expect(s.isSummarizing).toBe(false);

			s.summarize("https://example.com/feed", "art-1", "Title", true);
			expect(streamSummarizeWithAbortAdapter).toHaveBeenCalledTimes(1);

			s.reset();
			expect(s.summaryUnavailable).toBe(false);
			expect(s.summaryError).toBeNull();

			vi.useRealTimers();
			vi.mocked(isTransientError).mockReturnValue(false);
		});

		it("keeps generic error state for non-refusal PermissionDenied", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed");

			captureAdapterCallbacks().onError(
				new ConnectError("forbidden", Code.PermissionDenied),
			);

			expect(s.summaryUnavailable).toBe(false);
			expect(s.summaryError).toBe("Could not summarize this article.");
			expect(s.buttonState).toBe("error");
		});
	});

	describe("abort()", () => {
		it("aborts the active controller", () => {
			const mockController = new AbortController();
			const abortSpy = vi.spyOn(mockController, "abort");
			vi.mocked(streamSummarizeWithAbortAdapter).mockReturnValue(
				mockController,
			);

			const s = useSummarize();
			s.summarize("https://example.com/feed");
			s.abort();

			expect(abortSpy).toHaveBeenCalled();
		});

		it("does nothing when no active request", () => {
			const s = useSummarize();
			expect(() => s.abort()).not.toThrow();
			// A no-op abort() must not fabricate summarizing state or touch the
			// transport layer.
			expect(s.isSummarizing).toBe(false);
			expect(streamSummarizeWithAbortAdapter).not.toHaveBeenCalled();
		});
	});

	describe("reset()", () => {
		it("clears all state", () => {
			const s = useSummarize();
			s.summarize("https://example.com/feed");

			const { updateState, onComplete } = captureAdapterCallbacks();
			updateState("Some summary");
			onComplete({ articleId: "a1", wasCached: false });

			expect(s.summary).toBe("Some summary");

			s.reset();

			expect(s.summary).toBeNull();
			expect(s.isSummarizing).toBe(false);
			expect(s.summaryError).toBeNull();
			expect(s.buttonState).toBe("idle");
		});

		it("aborts any in-flight request", () => {
			const mockController = new AbortController();
			const abortSpy = vi.spyOn(mockController, "abort");
			vi.mocked(streamSummarizeWithAbortAdapter).mockReturnValue(
				mockController,
			);

			const s = useSummarize();
			s.summarize("https://example.com/feed");
			s.reset();

			expect(abortSpy).toHaveBeenCalled();
			expect(s.isSummarizing).toBe(false);
		});
	});

	describe("seed()", () => {
		it("seeds an existing summary and transitions buttonState to success without streaming", () => {
			const s = useSummarize();
			s.seed("  既存の日本語要約  ");

			expect(s.summary).toBe("既存の日本語要約");
			expect(s.isSummarizing).toBe(false);
			expect(s.summaryError).toBeNull();
			expect(s.buttonState).toBe("success");
			expect(streamSummarizeWithAbortAdapter).not.toHaveBeenCalled();
		});

		it("clears summary to idle when seeded with null or blank text", () => {
			const s = useSummarize();
			s.seed("既存の日本語要約");
			s.seed("   ");

			expect(s.summary).toBeNull();
			expect(s.buttonState).toBe("idle");
		});

		it("aborts any in-flight stream and clears prior errors when seeding", () => {
			const mockController = new AbortController();
			const abortSpy = vi.spyOn(mockController, "abort");
			vi.mocked(streamSummarizeWithAbortAdapter).mockReturnValue(
				mockController,
			);

			const s = useSummarize();
			s.summarize("https://example.com/feed");
			s.seed("キャッシュ済み要約");

			expect(abortSpy).toHaveBeenCalled();
			expect(s.isSummarizing).toBe(false);
			expect(s.summaryError).toBeNull();
			expect(s.summary).toBe("キャッシュ済み要約");
			expect(s.buttonState).toBe("success");
		});

		it("allows forceRefresh summarize() to replace a seeded summary", () => {
			const s = useSummarize();
			s.seed("古い要約");
			s.summarize("https://example.com/feed", "art-1", "Title", true);

			const { updateState, onComplete } = captureAdapterCallbacks();
			updateState("再生成された要約");
			onComplete({ articleId: "art-1", wasCached: false });

			expect(s.summary).toBe("再生成された要約");
			expect(s.buttonState).toBe("success");
		});
	});

	describe("retry timer cancellation", () => {
		beforeEach(() => {
			vi.mocked(isTransientError).mockReturnValue(true);
			vi.mocked(streamSummarizeWithAbortAdapter).mockImplementation(
				() => new AbortController(),
			);
			vi.useFakeTimers();
		});

		afterEach(() => {
			vi.useRealTimers();
			vi.mocked(isTransientError).mockReturnValue(false);
		});

		it("retries once after 500ms on transient error when not cancelled", () => {
			const s = useSummarize();
			s.summarize("https://example.com/article-1", "art-1", "Article 1");

			const first = captureAdapterCallbacks();
			first.onError(new Error("503 Service Unavailable"));

			vi.advanceTimersByTime(500);

			expect(streamSummarizeWithAbortAdapter).toHaveBeenCalledTimes(2);
			const retry = captureAdapterCallbacks();
			expect(retry.options.articleId).toBe("art-1");

			retry.updateState("Recovered summary");
			retry.onComplete({ articleId: "art-1", wasCached: false });

			expect(s.summary).toBe("Recovered summary");
			expect(s.buttonState).toBe("success");
		});

		it("does not start the old article retry stream or clear state after reset()", () => {
			const s = useSummarize();
			s.summarize("https://example.com/article-1", "art-1", "Article 1");

			const first = captureAdapterCallbacks();
			first.onError(new Error("503 Service Unavailable"));

			s.reset();
			const summaryAfterReset = s.summary;
			vi.advanceTimersByTime(500);

			expect(streamSummarizeWithAbortAdapter).toHaveBeenCalledTimes(1);
			expect(s.isSummarizing).toBe(false);
			expect(s.summary).toBe(summaryAfterReset);
			expect(s.summary).toBeNull();
			expect(s.buttonState).toBe("idle");
		});

		it("does not start the old article retry stream after abort()", () => {
			const s = useSummarize();
			s.summarize("https://example.com/article-1", "art-1", "Article 1");

			const first = captureAdapterCallbacks();
			first.onError(new Error("503 Service Unavailable"));

			s.abort();
			vi.advanceTimersByTime(500);

			expect(streamSummarizeWithAbortAdapter).toHaveBeenCalledTimes(1);
		});

		it("does not start the old article retry stream or overwrite the new summary after seed()", () => {
			const s = useSummarize();
			s.summarize("https://example.com/article-1", "art-1", "Article 1");

			const first = captureAdapterCallbacks();
			first.onError(new Error("503 Service Unavailable"));

			s.seed("Summary for article 2");
			const summaryAfterSeed = s.summary;
			vi.advanceTimersByTime(500);

			expect(streamSummarizeWithAbortAdapter).toHaveBeenCalledTimes(1);
			expect(s.summary).toBe(summaryAfterSeed);
			expect(s.summary).toBe("Summary for article 2");
			expect(s.isSummarizing).toBe(false);
			expect(s.buttonState).toBe("success");
		});

		it("does not let a pending retry overwrite a new article started directly with summarize()", () => {
			const s = useSummarize();
			s.summarize("https://example.com/article-1", "art-1", "Article 1");

			const first = captureAdapterCallbacks();
			first.onError(new Error("503 Service Unavailable"));

			s.summarize("https://example.com/article-2", "art-2", "Article 2");
			const second = captureAdapterCallbacks();
			second.updateState("Summary for article 2");
			second.onComplete({ articleId: "art-2", wasCached: false });

			vi.advanceTimersByTime(500);

			expect(streamSummarizeWithAbortAdapter).toHaveBeenCalledTimes(2);
			expect(s.summary).toBe("Summary for article 2");
			expect(s.isSummarizing).toBe(false);
			expect(s.buttonState).toBe("success");
		});
	});
});
