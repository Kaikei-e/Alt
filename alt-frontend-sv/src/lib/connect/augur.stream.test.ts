import { beforeEach, describe, expect, it, vi } from "vitest";

const streamChat = vi.fn();

vi.mock("@connectrpc/connect", () => ({
	createClient: () => ({ streamChat }),
}));

import { streamAugurChat } from "./augur";

/** Feeds a fixed event list through the stream the client iterates. */
function emits(events: unknown[]) {
	streamChat.mockImplementation(async function* () {
		for (const event of events) {
			yield event;
		}
	});
}

/** Waits for the client's background async loop to drain. */
const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

const transport = {} as never;
const options = { messages: [{ role: "user" as const, content: "why" }] };

describe("streamAugurChat terminal events", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it("reports a fallback even when the server sends an empty code", async () => {
		// fallback and error are terminal: the usecase returns right after
		// emitting one, so no `done` follows to rescue the turn. Gating the
		// callback on a truthy payload therefore does not "skip an empty
		// notice" — it strands the caller with no callback at all, and the UI
		// spins forever on a request that already finished.
		emits([{ kind: "fallback", payload: { case: "fallbackCode", value: "" } }]);

		const onFallback = vi.fn();
		streamAugurChat(
			transport,
			options,
			undefined,
			undefined,
			undefined,
			undefined,
			onFallback,
		);
		await settle();

		expect(onFallback).toHaveBeenCalledTimes(1);
	});

	it("reports an error even when the server sends an empty message", async () => {
		emits([{ kind: "error", payload: { case: "errorMessage", value: "" } }]);

		const onError = vi.fn();
		streamAugurChat(
			transport,
			options,
			undefined,
			undefined,
			undefined,
			undefined,
			undefined,
			onError,
		);
		await settle();

		expect(onError).toHaveBeenCalledTimes(1);
		expect(onError.mock.calls[0]?.[0]).toBeInstanceOf(Error);
		expect((onError.mock.calls[0]?.[0] as Error | undefined)?.message).not.toBe(
			"",
		);
	});

	it("still passes a non-empty fallback code through unchanged", async () => {
		emits([
			{
				kind: "fallback",
				payload: { case: "fallbackCode", value: "no context returned" },
			},
		]);

		const onFallback = vi.fn();
		streamAugurChat(
			transport,
			options,
			undefined,
			undefined,
			undefined,
			undefined,
			onFallback,
		);
		await settle();

		expect(onFallback).toHaveBeenCalledWith("no context returned");
	});

	it("replaces provisional deltas with a differing done.answer after refining", async () => {
		emits([
			{
				kind: "delta",
				payload: { case: "delta", value: "Provisional first sentence. " },
			},
			{
				kind: "delta",
				payload: { case: "delta", value: "Provisional second sentence." },
			},
			{
				kind: "progress",
				payload: { case: "delta", value: "validating" },
			},
			{
				kind: "progress",
				payload: { case: "delta", value: "refining" },
			},
			{
				kind: "done",
				payload: {
					case: "done",
					value: {
						answer: "Authoritative refined answer.",
						citations: [],
						relatedCitations: [],
					},
				},
			},
		]);

		const onDelta = vi.fn();
		const onComplete = vi.fn();
		const onProgress = vi.fn();
		streamAugurChat(
			transport,
			options,
			onDelta,
			undefined,
			undefined,
			onComplete,
			undefined,
			undefined,
			onProgress,
		);
		await settle();

		expect(onDelta).toHaveBeenCalledTimes(2);
		expect(onDelta).toHaveBeenNthCalledWith(1, "Provisional first sentence. ");
		expect(onDelta).toHaveBeenNthCalledWith(2, "Provisional second sentence.");
		expect(onProgress.mock.calls).toEqual([["validating"], ["refining"]]);
		expect(onComplete).toHaveBeenCalledTimes(1);
		expect(onComplete).toHaveBeenCalledWith({
			answer: "Authoritative refined answer.",
			citations: [],
			relatedCitations: [],
		});
	});

	it("preserves and completes a clarification that includes a question", async () => {
		emits([
			{
				kind: "clarification",
				payload: { case: "delta", value: "Which topic?" },
			},
		]);

		const onDelta = vi.fn();
		const onComplete = vi.fn();
		streamAugurChat(
			transport,
			options,
			onDelta,
			undefined,
			undefined,
			onComplete,
		);
		await settle();

		expect(onDelta).toHaveBeenCalledTimes(1);
		expect(onDelta).toHaveBeenCalledWith("Which topic?");
		expect(onComplete).toHaveBeenCalledTimes(1);
		expect(onComplete).toHaveBeenCalledWith({
			answer: "Which topic?",
			citations: [],
			relatedCitations: [],
		});
	});

	it("completes with a default question when clarification delta is empty", async () => {
		emits([
			{
				kind: "clarification",
				payload: { case: "delta", value: "" },
			},
		]);

		const onDelta = vi.fn();
		const onComplete = vi.fn();
		streamAugurChat(
			transport,
			options,
			onDelta,
			undefined,
			undefined,
			onComplete,
		);
		await settle();

		expect(onDelta).toHaveBeenCalledTimes(1);
		const text = String(onDelta.mock.calls[0]?.[0] ?? "");
		expect(text.trim().length).toBeGreaterThan(0);
		expect(onComplete).toHaveBeenCalledTimes(1);
		expect(onComplete).toHaveBeenCalledWith({
			answer: text,
			citations: [],
			relatedCitations: [],
		});
	});

	it("completes with a default question when clarification delta is whitespace", async () => {
		emits([
			{
				kind: "clarification",
				payload: { case: "delta", value: "   " },
			},
		]);

		const onDelta = vi.fn();
		const onComplete = vi.fn();
		streamAugurChat(
			transport,
			options,
			onDelta,
			undefined,
			undefined,
			onComplete,
		);
		await settle();

		expect(onDelta).toHaveBeenCalledTimes(1);
		const text = String(onDelta.mock.calls[0]?.[0] ?? "");
		expect(text.trim().length).toBeGreaterThan(0);
		expect(onComplete).toHaveBeenCalledTimes(1);
		expect(onComplete).toHaveBeenCalledWith({
			answer: text,
			citations: [],
			relatedCitations: [],
		});
	});

	it("completes with a default question when clarification has no delta payload", async () => {
		emits([
			{
				kind: "clarification",
				payload: { case: undefined },
			},
		]);

		const onDelta = vi.fn();
		const onComplete = vi.fn();
		streamAugurChat(
			transport,
			options,
			onDelta,
			undefined,
			undefined,
			onComplete,
		);
		await settle();

		expect(onDelta).toHaveBeenCalledTimes(1);
		const text = String(onDelta.mock.calls[0]?.[0] ?? "");
		expect(text.trim().length).toBeGreaterThan(0);
		expect(onComplete).toHaveBeenCalledTimes(1);
		expect(onComplete).toHaveBeenCalledWith({
			answer: text,
			citations: [],
			relatedCitations: [],
		});
	});
});
