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

	for (const [name, terminal] of [
		["fallback", { case: "fallbackCode", value: "insufficient_context" }],
		["error", { case: "errorMessage", value: "The model is not answering" }],
	] as const) {
		it(`does not complete with the partial answer after a ${name}`, async () => {
			emits([
				{ kind: "delta", payload: { case: "delta", value: "Half of an" } },
				{ kind: name, payload: terminal },
			]);

			const onComplete = vi.fn();
			const onFallback = vi.fn();
			const onError = vi.fn();
			streamAugurChat(
				transport,
				options,
				undefined,
				undefined,
				undefined,
				onComplete,
				onFallback,
				onError,
			);
			await settle();

			expect(onFallback.mock.calls.length + onError.mock.calls.length).toBe(1);
			expect(onComplete).not.toHaveBeenCalled();
		});
	}

	it("does not report a connection dropped after the fallback", async () => {
		streamChat.mockImplementation(async function* () {
			yield {
				kind: "fallback",
				payload: { case: "fallbackCode", value: "insufficient_context" },
			};
			throw new Error("network connection lost");
		});

		const onFallback = vi.fn();
		const onError = vi.fn();
		streamAugurChat(
			transport,
			options,
			undefined,
			undefined,
			undefined,
			undefined,
			onFallback,
			onError,
		);
		await settle();

		expect(onFallback).toHaveBeenCalledTimes(1);
		expect(onError).not.toHaveBeenCalled();
	});

	it("still completes a stream that ends without any terminal event", async () => {
		emits([{ kind: "delta", payload: { case: "delta", value: "All of it." } }]);

		const onComplete = vi.fn();
		streamAugurChat(
			transport,
			options,
			undefined,
			undefined,
			undefined,
			onComplete,
		);
		await settle();

		expect(onComplete).toHaveBeenCalledTimes(1);
		expect(onComplete.mock.calls[0]?.[0]).toMatchObject({
			answer: "All of it.",
		});
	});
});

describe("streamAugurChat done citations", () => {
	// The passages in `meta` are what was searched; `done` says what was cited, and stored turns keep only that.
	it("takes an empty list from done as nothing cited", async () => {
		emits([
			{
				kind: "meta",
				payload: {
					case: "meta",
					value: { citations: [{ url: "", title: "Searched", kind: 2 }] },
				},
			},
			{
				kind: "done",
				payload: {
					case: "done",
					value: { answer: "Hello.", citations: [], relatedCitations: [] },
				},
			},
		]);

		const onComplete = vi.fn();
		streamAugurChat(
			transport,
			options,
			undefined,
			undefined,
			undefined,
			onComplete,
		);
		await settle();

		expect(onComplete).toHaveBeenCalledWith({
			answer: "Hello.",
			citations: [],
			relatedCitations: [],
		});
	});
});
