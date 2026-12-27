import { beforeEach, describe, expect, it, vi } from "vitest";
import { assertDefined } from "#lib/test-utils/assert.js";

// Mock #lib/connect
const mockStreamAugurChat = vi.fn();
vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	streamAugurChat: (...args: unknown[]) => mockStreamAugurChat(...args),
}));

// This project runs in node, which has no requestAnimationFrame: pin the
// typewriter reveal to its immediate (reduced-motion) mode so deltas land
// synchronously. The paced path is covered by typewriterReveal.test.ts with an
// injected scheduler and by the AugurChat client specs in a real browser.
vi.mock("#lib/stores/motion.svelte.js", () => ({
	prefersReducedMotion: () => true,
}));

import { useAugurPane } from "./useAugurPane.svelte";

describe("useAugurPane", () => {
	let capturedCallbacks: {
		onDelta?: (text: string) => void;
		onThinking?: (text: string) => void;
		onMeta?: (
			citations: Array<{ url: string; title: string; publishedAt: string }>,
		) => void;
		onComplete?: (result: {
			answer: string;
			citations: Array<{ url: string; title: string; publishedAt: string }>;
		}) => void;
		onFallback?: (code: string) => void;
		onError?: (error: Error) => void;
		onProgress?: (stage: string) => void;
		onConversationId?: (id: string) => void;
	};
	let mockAbortController: AbortController;

	beforeEach(() => {
		vi.clearAllMocks();
		capturedCallbacks = {};
		mockAbortController = new AbortController();

		mockStreamAugurChat.mockImplementation(
			(
				_transport: unknown,
				_options: unknown,
				onDelta?: (text: string) => void,
				onThinking?: (text: string) => void,
				onMeta?: (
					citations: Array<{ url: string; title: string; publishedAt: string }>,
				) => void,
				onComplete?: (result: {
					answer: string;
					citations: Array<{ url: string; title: string; publishedAt: string }>;
				}) => void,
				onFallback?: (code: string) => void,
				onError?: (error: Error) => void,
				onProgress?: (stage: string) => void,
				onConversationId?: (id: string) => void,
			) => {
				capturedCallbacks = {
					onDelta,
					onThinking,
					onMeta,
					onComplete,
					onFallback,
					onError,
					onProgress,
					onConversationId,
				};
				return mockAbortController;
			},
		);
	});

	describe("initial state", () => {
		it("starts with empty messages and idle state", () => {
			const pane = useAugurPane();
			expect(pane.messages).toEqual([]);
			expect(pane.isLoading).toBe(false);
			expect(pane.progressStage).toBe("");
		});
	});

	describe("reset()", () => {
		it("clears messages and UI state when no stream is in flight", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");
			capturedCallbacks.onComplete?.({ answer: "done", citations: [] });
			expect(pane.isLoading).toBe(false);

			pane.reset();
			expect(pane.messages).toEqual([]);
			expect(pane.isLoading).toBe(false);
			expect(pane.progressStage).toBe("");
		});

		it("does not abort an in-flight stream — deferred-abort semantics let the backend persist the partial turn", () => {
			const pane = useAugurPane();
			const abortSpy = vi.spyOn(mockAbortController, "abort");

			pane.sendMessage("Hello");
			pane.reset();

			expect(abortSpy).not.toHaveBeenCalled();
		});
	});

	describe("sendMessage()", () => {
		it("adds user message and assistant placeholder", () => {
			const pane = useAugurPane();
			pane.sendMessage("What is RSS?");

			expect(pane.messages).toHaveLength(2);
			const userMsg = assertDefined(pane.messages[0]);
			const assistantMsg = assertDefined(pane.messages[1]);
			expect(userMsg.role).toBe("user");
			expect(userMsg.message).toBe("What is RSS?");
			expect(assistantMsg.role).toBe("assistant");
			expect(assistantMsg.message).toBe("");
		});

		it("sets isLoading to true", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");
			expect(pane.isLoading).toBe(true);
		});

		it("calls streamAugurChat with correct message history", () => {
			const pane = useAugurPane();
			pane.sendMessage("What is RSS?");

			expect(mockStreamAugurChat).toHaveBeenCalledWith(
				expect.anything(), // transport
				{
					messages: [{ role: "user", content: "What is RSS?" }],
					conversationId: "",
				},
				expect.any(Function), // onDelta
				expect.any(Function), // onThinking
				expect.any(Function), // onMeta
				expect.any(Function), // onComplete
				expect.any(Function), // onFallback
				expect.any(Function), // onError
				expect.any(Function), // onProgress
				expect.any(Function), // onConversationId
			);
		});

		it("aborts previous stream before starting new one", () => {
			const firstAbort = new AbortController();
			const secondAbort = new AbortController();
			const abortSpy = vi.spyOn(firstAbort, "abort");

			mockStreamAugurChat
				.mockReturnValueOnce(firstAbort)
				.mockReturnValueOnce(secondAbort);

			const pane = useAugurPane();
			pane.sendMessage("First question");
			pane.sendMessage("Second question");

			expect(abortSpy).toHaveBeenCalled();
		});

		it("builds correct history for multi-turn conversation", () => {
			const pane = useAugurPane();

			// First turn
			pane.sendMessage("What is RSS?");
			// Simulate completion
			capturedCallbacks.onComplete?.({
				answer: "RSS is a web feed format.",
				citations: [],
			});

			// Second turn
			pane.sendMessage("Tell me more");

			// The second call should include full history (excluding the empty placeholder)
			const secondCall = assertDefined(mockStreamAugurChat.mock.calls[1]);
			const options = secondCall[1] as {
				messages: Array<{ role: string; content: string }>;
				conversationId: string;
			};
			expect(options.messages).toEqual([
				{ role: "user", content: "What is RSS?" },
				{ role: "assistant", content: "RSS is a web feed format." },
				{ role: "user", content: "Tell me more" },
			]);
			expect(options.conversationId).toBe("");
		});

		it("does not replay a failed turn as assistant history", () => {
			// A fallback or error bubble is our own apology text, not something the
			// model produced. Sending it back as an assistant turn teaches the model
			// that declining to answer is the expected shape of a reply, so one
			// infrastructure failure degrades every later turn in the conversation.
			const pane = useAugurPane();

			pane.sendMessage("What is RSS?");
			capturedCallbacks.onFallback?.("no context returned from retrieval");

			pane.sendMessage("Tell me more");

			const secondCall = assertDefined(mockStreamAugurChat.mock.calls[1]);
			const options = secondCall[1] as {
				messages: Array<{ role: string; content: string }>;
			};
			expect(options.messages).toEqual([
				{ role: "user", content: "What is RSS?" },
				{ role: "user", content: "Tell me more" },
			]);
		});

		it("does not replay an errored turn as assistant history", () => {
			const pane = useAugurPane();

			pane.sendMessage("What is RSS?");
			capturedCallbacks.onError?.(new Error("stream aborted"));

			pane.sendMessage("Tell me more");

			const secondCall = assertDefined(mockStreamAugurChat.mock.calls[1]);
			const options = secondCall[1] as {
				messages: Array<{ role: string; content: string }>;
			};
			expect(options.messages).toEqual([
				{ role: "user", content: "What is RSS?" },
				{ role: "user", content: "Tell me more" },
			]);
		});
	});

	describe("abort()", () => {
		it("calls AbortController.abort()", () => {
			const pane = useAugurPane();
			const abortSpy = vi.spyOn(mockAbortController, "abort");

			pane.sendMessage("Hello");
			pane.abort();

			expect(abortSpy).toHaveBeenCalled();
		});

		it("sets isLoading to false", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");
			expect(pane.isLoading).toBe(true);

			pane.abort();
			expect(pane.isLoading).toBe(false);
		});

		it("does nothing when no stream is active", () => {
			const pane = useAugurPane();
			expect(() => pane.abort()).not.toThrow();
			// A no-op abort() must not fabricate a loading state or invoke the
			// underlying transport's controller.
			expect(pane.isLoading).toBe(false);
			expect(mockStreamAugurChat).not.toHaveBeenCalled();
		});

		// The reveal writes the bubble text; once the pane is aborted its reveal
		// is stopped, so a straggler delta from the dying stream must not keep
		// mutating the thread (the post-teardown writes ADR-000985 records).
		it("ignores a delta that arrives after abort()", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onDelta?.("live ");
			expect(assertDefined(pane.messages[1]).message).toBe("live ");

			pane.abort();
			capturedCallbacks.onDelta?.("ghost");

			expect(assertDefined(pane.messages[1]).message).toBe("live ");
		});
	});

	describe("streaming callbacks", () => {
		it("onDelta accumulates text in assistant message", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onDelta?.("RSS ");
			capturedCallbacks.onDelta?.("is ");
			capturedCallbacks.onDelta?.("great.");

			expect(assertDefined(pane.messages[1]).message).toBe("RSS is great.");
		});

		it("onComplete finalizes assistant message and clears isLoading", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onDelta?.("partial");
			capturedCallbacks.onComplete?.({
				answer: "Final answer text",
				citations: [
					{
						url: "https://example.com",
						title: "Example",
						publishedAt: "2026-01-01",
					},
				],
			});

			const assistantMsg = assertDefined(pane.messages[1]);
			expect(assistantMsg.message).toBe("Final answer text");
			expect(assistantMsg.citations).toEqual([
				{
					URL: "https://example.com",
					Title: "Example",
					PublishedAt: "2026-01-01",
				},
			]);
			expect(pane.isLoading).toBe(false);
			expect(pane.progressStage).toBe("");
		});

		it("onMeta updates citations on assistant message", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onMeta?.([
				{ url: "https://a.com", title: "A", publishedAt: "2026-01-01" },
			]);

			expect(assertDefined(pane.messages[1]).citations).toEqual([
				{ URL: "https://a.com", Title: "A", PublishedAt: "2026-01-01" },
			]);
		});

		it("onError sets error message in assistant message", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onError?.(
				new Error("The request took too long. Please try again."),
			);

			expect(assertDefined(pane.messages[1]).message).toBe(
				"Error: The request took too long. Please try again.",
			);
			expect(pane.isLoading).toBe(false);
		});

		it("onFallback sets fallback message for insufficient context", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onFallback?.("insufficient_context");

			expect(assertDefined(pane.messages[1]).message).toContain(
				"Not enough indexed evidence",
			);
			expect(pane.isLoading).toBe(false);
		});

		it("onProgress updates progressStage", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onProgress?.("searching");
			expect(pane.progressStage).toBe("searching");

			capturedCallbacks.onProgress?.("generating");
			expect(pane.progressStage).toBe("generating");
		});
	});

	describe("timeout", () => {
		it("auto-recovers after 180 seconds if onComplete never fires", () => {
			vi.useFakeTimers();
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			// Simulate partial delta but no onComplete
			capturedCallbacks.onDelta?.("Partial text");
			expect(pane.isLoading).toBe(true);

			// Advance 180 seconds
			vi.advanceTimersByTime(180_000);

			expect(pane.isLoading).toBe(false);
			expect(assertDefined(pane.messages[1]).message).toContain("Partial text");

			vi.useRealTimers();
		});

		it("keeps the recovery notice when a delta straggles in after the timeout", () => {
			vi.useFakeTimers();
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onDelta?.("Partial text");
			vi.advanceTimersByTime(180_000);
			expect(assertDefined(pane.messages[1]).message).toContain("Partial text");

			// The stream the timeout gave up on is still wired to this pane's
			// callbacks; its late delta must not resurrect the dead turn.
			capturedCallbacks.onDelta?.(" that arrived too late");

			expect(assertDefined(pane.messages[1]).message).not.toContain("too late");

			vi.useRealTimers();
		});

		it("timeout is cleared when onComplete fires normally", () => {
			vi.useFakeTimers();
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onComplete?.({ answer: "Done", citations: [] });
			expect(pane.isLoading).toBe(false);

			// Advance past timeout — should NOT change anything
			vi.advanceTimersByTime(180_000);
			expect(assertDefined(pane.messages[1]).message).toBe("Done");

			vi.useRealTimers();
		});
	});

	describe("provisional state", () => {
		it("onDelta sets isProvisional to true", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");
			expect(pane.isProvisional).toBe(false);

			capturedCallbacks.onDelta?.("Draft text");
			expect(pane.isProvisional).toBe(true);
		});

		it("onComplete clears isProvisional", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onDelta?.("Draft");
			expect(pane.isProvisional).toBe(true);

			capturedCallbacks.onComplete?.({
				answer: "Final answer",
				citations: [],
			});
			expect(pane.isProvisional).toBe(false);
		});

		it("onFallback clears isProvisional", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onDelta?.("Draft");
			expect(pane.isProvisional).toBe(true);

			capturedCallbacks.onFallback?.("insufficient_context");
			expect(pane.isProvisional).toBe(false);
		});

		it("replaces multiple provisional deltas with a differing done.answer and clears refining state", () => {
			const pane = useAugurPane();
			pane.sendMessage("Summarize streaming improvements");

			capturedCallbacks.onDelta?.("Provisional first sentence. ");
			capturedCallbacks.onDelta?.("Provisional second sentence.");
			expect(assertDefined(pane.messages[1]).message).toBe(
				"Provisional first sentence. Provisional second sentence.",
			);
			expect(pane.isProvisional).toBe(true);

			capturedCallbacks.onProgress?.("validating");
			capturedCallbacks.onProgress?.("refining");
			expect(pane.progressStage).toBe("refining");
			expect(pane.statusText).toBe("Refining answer...");

			capturedCallbacks.onComplete?.({
				answer: "Authoritative refined answer.",
				citations: [],
			});

			expect(assertDefined(pane.messages[1]).message).toBe(
				"Authoritative refined answer.",
			);
			expect(pane.isProvisional).toBe(false);
			expect(pane.progressStage).toBe("");
			expect(pane.statusText).toBe("");
			expect(pane.isLoading).toBe(false);
		});
	});

	describe("statusText from thinking", () => {
		it("onThinking updates statusText", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onThinking?.("Analyzing context...");
			expect(pane.statusText).toBe("Analyzing context...");
		});

		it("refining progress updates statusText", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onProgress?.("refining");
			expect(pane.progressStage).toBe("refining");
			expect(pane.statusText).toBe("Refining answer...");
		});

		it("onComplete clears statusText", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onThinking?.("Thinking...");
			capturedCallbacks.onComplete?.({ answer: "Done", citations: [] });
			expect(pane.statusText).toBe("");
		});
	});

	describe("onConversationIdChange option", () => {
		it("fires the callback exactly once when the server assigns a new conversation id", () => {
			const onConversationIdChange = vi.fn();
			const pane = useAugurPane({ onConversationIdChange });

			pane.sendMessage("What is RSS?");

			// Server confirms the persisted id
			capturedCallbacks.onConversationId?.(
				"11111111-1111-1111-1111-111111111111",
			);

			expect(onConversationIdChange).toHaveBeenCalledTimes(1);
			expect(onConversationIdChange).toHaveBeenCalledWith(
				"11111111-1111-1111-1111-111111111111",
			);
			expect(pane.conversationId).toBe("11111111-1111-1111-1111-111111111111");
		});

		it("does not re-fire the callback when the same id is echoed by follow-up meta events", () => {
			const onConversationIdChange = vi.fn();
			const pane = useAugurPane({ onConversationIdChange });

			pane.sendMessage("Hi");
			capturedCallbacks.onConversationId?.(
				"22222222-2222-2222-2222-222222222222",
			);
			capturedCallbacks.onConversationId?.(
				"22222222-2222-2222-2222-222222222222",
			);

			expect(onConversationIdChange).toHaveBeenCalledTimes(1);
		});

		it("does not fire when resuming an existing conversation via initialConversationId", () => {
			const onConversationIdChange = vi.fn();
			const pane = useAugurPane({
				initialConversationId: "33333333-3333-3333-3333-333333333333",
				onConversationIdChange,
			});

			pane.sendMessage("follow up");
			capturedCallbacks.onConversationId?.(
				"33333333-3333-3333-3333-333333333333",
			);

			expect(onConversationIdChange).not.toHaveBeenCalled();
		});
	});

	describe("reset() while loading", () => {
		it("defers abort until the stream finalizes so backend persistence can complete", () => {
			const pane = useAugurPane();
			const abortSpy = vi.spyOn(mockAbortController, "abort");

			pane.sendMessage("Hello");
			expect(pane.isLoading).toBe(true);

			// User closes the sheet mid-stream. Historically this aborted the
			// Connect stream and caused rag-orchestrator to lose the partial
			// assistant turn; the hook must now defer abort until the stream
			// finalizes on its own.
			pane.reset();

			expect(abortSpy).not.toHaveBeenCalled();

			// Stream finalizes normally — only NOW should the abort controller
			// be torn down (if still held) and state be reset.
			capturedCallbacks.onComplete?.({
				answer: "Final answer",
				citations: [],
			});

			expect(pane.isLoading).toBe(false);
			expect(pane.messages).toEqual([]);
		});

		it("abort() still aborts immediately when called explicitly", () => {
			const pane = useAugurPane();
			const abortSpy = vi.spyOn(mockAbortController, "abort");

			pane.sendMessage("Hello");
			pane.abort();

			expect(abortSpy).toHaveBeenCalled();
			expect(pane.isLoading).toBe(false);
		});
	});

	describe("fallback messages", () => {
		it("shows article-specific message for insufficient context", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onFallback?.(
				"retrieval quality insufficient: context relevance too low",
			);

			expect(assertDefined(pane.messages[1]).message).toContain(
				"Not enough indexed evidence",
			);
		});

		it("shows generic message for technical fallback codes", () => {
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onFallback?.("validation failed");

			expect(assertDefined(pane.messages[1]).message).toContain(
				"I couldn't find enough information",
			);
		});

		it("explains a weak causal trail from the code, not from the script the reason was written in", () => {
			// This used to be selected by testing the reason text for CJK
			// characters, so any Japanese reason — including infrastructure
			// failures — became a causal-explanation notice. The server now names
			// the case explicitly.
			const pane = useAugurPane();
			pane.sendMessage("Hello");

			capturedCallbacks.onFallback?.("CAUSAL_TRAIL_INSUFFICIENT");

			expect(assertDefined(pane.messages[1]).message).toContain(
				"I couldn't establish a consistent enough evidence trail",
			);
		});
	});
});
