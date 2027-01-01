/**
 * The Ask Augur consultation, at both the widths it is read at.
 *
 * These cover what the phone-only `ChatWindow` used to assert on its own, plus
 * the promises that only became statable once there was a single component:
 * one question is asked once, and the stream stops when the component does.
 */
import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

type StreamCall = {
	options: {
		messages: { role: string; content: string }[];
		conversationId?: string;
	};
	controller: AbortController;
	onDelta?: (text: string) => void;
	onComplete?: (result: {
		answer: string;
		citations: never[];
		relatedCitations: never[];
	}) => void;
	onMeta?: (citations: unknown[]) => void;
	onFallback?: (code: string) => void;
	onError?: (error: Error) => void;
	onProgress?: (stage: string) => void;
	onConversationId?: (id: string) => void;
};

const { streamCalls, streamAugurChat } = vi.hoisted(() => {
	const streamCalls: unknown[] = [];
	return {
		streamCalls,
		streamAugurChat: vi.fn(
			(
				_transport: unknown,
				options: unknown,
				onDelta?: unknown,
				_onThinking?: unknown,
				onMeta?: unknown,
				onComplete?: unknown,
				onFallback?: unknown,
				onError?: unknown,
				onProgress?: unknown,
				onConversationId?: unknown,
			) => {
				const controller = new AbortController();
				streamCalls.push({
					options,
					controller,
					onDelta,
					onMeta,
					onComplete,
					onFallback,
					onError,
					onProgress,
					onConversationId,
				});
				return controller;
			},
		),
	};
});

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	streamAugurChat,
}));

const { curateThemeItem, listTakeaways, resolveTakeawayQuestion } = vi.hoisted(
	() => ({
		curateThemeItem: vi.fn(),
		listTakeaways: vi.fn(),
		resolveTakeawayQuestion: vi.fn(),
	}),
);

vi.mock("#lib/connect/reading.js", async (importOriginal) => ({
	...(await importOriginal<typeof import("#lib/connect/reading.js")>()),
	curateThemeItem,
	listTakeaways,
	resolveTakeawayQuestion,
}));

import { AnnotationStance } from "#lib/connect/reading.js";
import AugurChat from "./AugurChat.svelte";

const takeaway = (annotationId: string, note: string, extra = {}) => ({
	annotationId,
	articleId: "11111111-1111-4111-8111-111111111111",
	stance: AnnotationStance.QUESTION,
	excerpt: "",
	note,
	createdAt: new Date(),
	articleTitle: "Stopping plugins",
	articleUrl: "",
	themeIds: [],
	hiddenAt: null,
	resolvedAt: null,
	resolutionNote: "",
	...extra,
});

beforeEach(() => {
	listTakeaways.mockReset().mockResolvedValue({ items: [], nextPageToken: "" });
	resolveTakeawayQuestion.mockReset().mockResolvedValue(undefined);
});

const PHONE = { width: 393, height: 851 };
const DESKTOP = { width: 1280, height: 900 };

const calls = () => streamCalls as StreamCall[];
const input = () => page.getByRole("textbox");
const submit = () => page.getByRole("button", { name: "Ask", exact: true });
const link = (name: string) => page.getByRole("link", { name, exact: true });
// parseMarkdown terminates each block with "\n"; trim so the comparison sees
// only the answer text itself.
const assistantProse = () =>
	(
		document.querySelector('[data-role="assistant"] .entry-prose')
			?.textContent ?? ""
	).trim();

async function settle() {
	await new Promise((resolve) => setTimeout(resolve, 50));
}

describe.each([
	["a phone", PHONE],
	["a desktop", DESKTOP],
])("AugurChat on %s", (_name, viewport) => {
	beforeEach(async () => {
		streamCalls.length = 0;
		streamAugurChat.mockClear();
		await page.viewport(viewport.width, viewport.height);
	});

	it("opens on a field for the question and the way to past ones", async () => {
		await render(AugurChat);

		await expect
			.element(page.getByRole("heading", { level: 1, name: "Ask Augur" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("textbox", { name: "Your question" }))
			.toHaveAttribute("placeholder", "What would you like to know?");
		await expect
			.element(link("History"))
			.toHaveAttribute("href", "/augur/history");
		expect(document.querySelector("img")).toBeNull();
		expect(link("New question").elements()).toHaveLength(0);

		await submit().click();

		expect(calls()).toHaveLength(0);
		await expect.element(input()).toHaveFocus();
	});

	it("names the field for a follow-up once there is a thread", async () => {
		await render(AugurChat, { props: { initialQuestion: "Why?" } });
		calls()[0]?.onComplete?.({
			answer: "Because.",
			citations: [],
			relatedCitations: [],
		});

		await expect
			.element(page.getByRole("textbox", { name: "Ask a follow-up" }))
			.toBeEnabled();
		const back = viewport === PHONE ? "Ask Augur" : "New question";
		await expect.element(link(back)).toHaveAttribute("href", "/augur");
		await expect
			.element(
				page.getByRole("heading", {
					level: viewport === PHONE ? 1 : 2,
					name: "Why?",
				}),
			)
			.toBeInTheDocument();
	});

	it("starts over by itself when the server has not named the conversation", async () => {
		const onNew = vi.fn();
		await render(AugurChat, { props: { initialQuestion: "Why?", onNew } });
		calls()[0]?.onError?.(new Error("down"));

		await link(viewport === PHONE ? "Ask Augur" : "New question").click();

		expect(onNew).toHaveBeenCalledTimes(1);
	});

	it("stops on request and keeps what had arrived", async () => {
		await render(AugurChat);
		await input().fill("Long one");
		await submit().click();
		calls()[0]?.onDelta?.("The first half");

		await page.getByRole("button", { name: "Stop" }).click();

		expect(calls()[0]?.controller.signal.aborted).toBe(true);
		await expect.element(page.getByText("The first half")).toBeInTheDocument();
		await expect.element(page.getByText(/^Stopped\./)).toBeInTheDocument();
		await expect.element(input()).toHaveFocus();
		expect(page.getByRole("button", { name: "Stop" }).elements()).toHaveLength(
			0,
		);
	});

	// The server saves a stopped answer only when it is done, after whatever was asked next.
	it("asks what comes after Stop in a conversation of its own", async () => {
		const onConversationIdChange = vi.fn();
		await render(AugurChat, { props: { onConversationIdChange } });
		await input().fill("First");
		await submit().click();
		calls()[0]?.onConversationId?.("conv-1");
		calls()[0]?.onDelta?.("Half");
		await page.getByRole("button", { name: "Stop" }).click();
		await expect
			.element(page.getByText(/Your next question starts a new conversation/))
			.toBeInTheDocument();

		await input().fill("Second");
		await submit().click();

		expect(calls()[1]?.options).toEqual({
			messages: [{ role: "user", content: "Second" }],
			conversationId: "",
		});
		expect(
			page.getByRole("heading", { name: "First" }).elements(),
		).toHaveLength(0);
		calls()[1]?.onConversationId?.("conv-2");
		expect(onConversationIdChange).toHaveBeenLastCalledWith("conv-2", true);
	});

	it.each([
		["stopped", () => page.getByRole("button", { name: "Stop" }).click()],
		["failed", async () => calls()[0]?.onError?.(new Error("down"))],
	])(
		"keeps the envelope of a question out of the box when it is %s",
		async (_, end) => {
			const wrapped =
				"Regarding the article: Plugins [articleId: 11111111-1111-4111-8111-111111111111]\n\nQuestion:\nWhy?";
			await render(AugurChat, { props: { initialQuestion: wrapped } });
			await expect
				.element(page.getByRole("button", { name: "Stop" }))
				.toBeInTheDocument();

			await end();
			await settle();

			await expect.element(input()).toHaveValue("");
			await page.getByRole("button", { name: "Retry" }).click();
			expect(calls()[1]?.options.messages.at(-1)?.content).toBe(wrapped);
		},
	);

	it("asks again on Retry, with the question only once", async () => {
		await render(AugurChat);
		await input().fill("Why?");
		await submit().click();
		calls()[0]?.onError?.(new Error("upstream unavailable"));

		await page.getByRole("button", { name: "Retry" }).click();

		expect(calls()[1]?.options.messages).toEqual([
			{ role: "user", content: "Why?" },
		]);
		expect(page.getByRole("heading", { name: "Why?" }).elements()).toHaveLength(
			1,
		);
		await expect.element(input()).toHaveValue("");
		expect(page.getByRole("button", { name: "Retry" }).elements()).toHaveLength(
			0,
		);
		await expect
			.element(page.getByRole("button", { name: "Stop" }))
			.toHaveFocus();

		calls()[1]?.onComplete?.({
			answer: "Because.",
			citations: [],
			relatedCitations: [],
		});

		await expect
			.element(page.getByRole("article", { name: "Augur's answer" }))
			.toHaveFocus();
	});

	it("keeps half an answer when the stream breaks", async () => {
		await render(AugurChat);
		await input().fill("Why?");
		await submit().click();
		calls()[0]?.onDelta?.("Half of it");
		calls()[0]?.onError?.(new Error("connection lost"));

		await expect.element(page.getByText("Half of it")).toBeInTheDocument();
		await expect
			.element(page.getByText("Could not finish the answer."))
			.toBeInTheDocument();
	});

	it("says when there was too little to answer from", async () => {
		await render(AugurChat);
		await input().fill("Why?");
		await submit().click();
		calls()[0]?.onFallback?.("RETRIEVAL_EMPTY");

		await expect
			.element(page.getByText(/Not enough indexed evidence/))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("button", { name: "Retry" }))
			.toBeInTheDocument();
	});

	it("sends what was typed and shows it in the thread", async () => {
		await render(AugurChat);

		await input().fill("Hello Augur");
		await submit().click();

		await expect.element(input()).toHaveValue("");
		await expect.element(page.getByText("Hello Augur")).toBeInTheDocument();
		expect(calls()).toHaveLength(1);
	});

	it("asks the question the URL arrived with, exactly once", async () => {
		await render(AugurChat, {
			props: {
				initialQuestion:
					"Context:\nAI chip summary\n\nQuestion:\nWhat changed?",
			},
		});

		await expect.element(page.getByText("What changed?")).toBeInTheDocument();
		await settle();
		expect(calls()).toHaveLength(1);
	});

	it("hydrates a stored conversation instead of the empty state", async () => {
		await render(AugurChat, {
			props: {
				initialMessages: [
					{
						id: "user-0",
						role: "user" as const,
						message: "Tell me about quantum chips",
						timestamp: "",
					},
					{
						id: "assistant-1",
						role: "assistant" as const,
						message: "Quantum chips use qubits to perform computations.",
						timestamp: "",
					},
				],
			},
		});

		await expect
			.element(page.getByText("Tell me about quantum chips"))
			.toBeInTheDocument();
		await expect
			.element(
				page.getByText("Quantum chips use qubits to perform computations."),
			)
			.toBeInTheDocument();
	});

	it("threads a follow-up onto the conversation it was given", async () => {
		await render(AugurChat, {
			props: {
				initialMessages: [
					{
						id: "user-0",
						role: "user" as const,
						message: "first",
						timestamp: "",
					},
				],
				initialConversationId: "conv-abc-123",
			},
		});

		await input().fill("follow-up");
		await submit().click();

		expect(calls()[0]?.options.conversationId).toBe("conv-abc-123");
	});

	it("hands the persisted conversation id back to the page", async () => {
		const onConversationIdChange = vi.fn();
		await render(AugurChat, { props: { onConversationIdChange } });

		await input().fill("What changed today?");
		await submit().click();

		calls()[0]?.onConversationId?.("conv-42");

		expect(onConversationIdChange).toHaveBeenCalledWith("conv-42");
	});

	it("does not send on Enter while an IME is composing", async () => {
		await render(AugurChat);

		await input().fill("こんにちは");
		const textarea =
			document.querySelector<HTMLTextAreaElement>("#augur-input");
		expect(textarea).not.toBeNull();
		textarea?.dispatchEvent(
			new CompositionEvent("compositionstart", { bubbles: true }),
		);
		const enter = new KeyboardEvent("keydown", {
			key: "Enter",
			bubbles: true,
			cancelable: true,
		});
		Object.defineProperty(enter, "isComposing", { value: true });
		textarea?.dispatchEvent(enter);
		await settle();

		expect(calls()).toHaveLength(0);
		await expect.element(input()).toHaveValue("こんにちは");
	});

	it("closes the input while the answer is being written", async () => {
		await render(AugurChat);

		await input().fill("Test question");
		await submit().click();

		await expect.element(input()).toBeDisabled();
	});

	it("says what went wrong when the stream fails", async () => {
		await render(AugurChat);

		await input().fill("Test question");
		await submit().click();

		calls()[0]?.onError?.(new Error("upstream unavailable"));

		await expect
			.element(
				page.getByText("Could not get an answer. Your question is still here."),
			)
			.toBeInTheDocument();
		await expect.element(page.getByText("Details")).toBeInTheDocument();
		await expect
			.element(page.getByText("upstream unavailable"))
			.not.toBeVisible();
	});

	// The stream is billed for as long as it runs. Nothing keeps paying for an
	// answer with nowhere to land.
	it("stops the stream when it is destroyed", async () => {
		const { unmount } = await render(AugurChat);

		await input().fill("Test question");
		await submit().click();
		expect(calls()).toHaveLength(1);

		await unmount();

		expect(calls()[0]?.controller.signal.aborted).toBe(true);
	});

	// ===== Typewriter reveal (ADR-000985 restoration) =====

	it("reveals the answer progressively rather than in one jump", async () => {
		await render(AugurChat);

		await input().fill("Stream please");
		await submit().click();

		const full = "word ".repeat(40).trim();
		calls()[0]?.onDelta?.(full);

		// Watch the rendered prose: at least one strictly partial, non-empty
		// prefix must be observed before the whole answer is on screen.
		let sawPartial = false;
		let text = "";
		for (let i = 0; i < 120; i++) {
			await new Promise((resolve) => setTimeout(resolve, 25));
			text = assistantProse();
			if (
				text.length > 0 &&
				text.length < full.length &&
				full.startsWith(text)
			) {
				sawPartial = true;
			}
			if (text === full) break;
		}

		expect(sawPartial).toBe(true);
		expect(text).toBe(full);
	});

	// DesktopAugurPage.waitForResponse() considers the turn over as soon as the
	// loading pulse clears; the full answer must be there at that moment, not
	// after the crawl would have finished on its own.
	it("shows the whole answer as soon as the stream completes", async () => {
		await render(AugurChat);

		await input().fill("Complete quickly");
		await submit().click();

		// Long enough that the paced reveal alone would take seconds.
		const answer = "final answer text ".repeat(40).trim();
		calls()[0]?.onDelta?.("provisional draft");
		calls()[0]?.onComplete?.({
			answer,
			citations: [],
			relatedCitations: [],
		});

		const deadline = Date.now() + 500;
		let text = "";
		while (Date.now() < deadline) {
			text = assistantProse();
			if (text === answer) break;
			await new Promise((resolve) => setTimeout(resolve, 20));
		}

		expect(text).toBe(answer);
	});

	it("replaces multiple provisional deltas with a differing done.answer and clears the refining indicator", async () => {
		await render(AugurChat);

		await input().fill("Summarize streaming improvements");
		await submit().click();

		calls()[0]?.onDelta?.("Provisional first sentence. ");
		calls()[0]?.onDelta?.("Provisional second sentence.");
		calls()[0]?.onProgress?.("refining");

		await expect
			.element(page.getByText("Refining answer…"))
			.toBeInTheDocument();

		const refined = "Authoritative refined answer.";
		calls()[0]?.onComplete?.({
			answer: refined,
			citations: [],
			relatedCitations: [],
		});

		await expect.element(page.getByText(refined)).toBeInTheDocument();
		await expect
			.element(page.getByText("Refining answer…"))
			.not.toBeInTheDocument();
		expect(assistantProse()).toBe(refined);
		expect(document.querySelector(".stage-hint")).toBeNull();
	});

	// The regression ADR-000985 records: the old ChatWindow's typewriter was
	// never cancelled on destroy and kept writing after unmount.
	it("cancels every animation frame it requested when destroyed", async () => {
		const rafSpy = vi.spyOn(window, "requestAnimationFrame");
		const cafSpy = vi.spyOn(window, "cancelAnimationFrame");
		try {
			const { unmount } = await render(AugurChat);

			await input().fill("Doomed question");
			await submit().click();
			calls()[0]?.onDelta?.("x".repeat(2000));

			await unmount();

			const requested = rafSpy.mock.results.map((r) => r.value as number);
			const cancelled = cafSpy.mock.calls.map((c) => c[0]);
			expect(requested.length).toBeGreaterThan(0);
			// The reveal keeps exactly one frame outstanding; whichever frame was
			// requested last must have been handed to cancelAnimationFrame.
			expect(cancelled).toContain(requested.at(-1));
		} finally {
			rafSpy.mockRestore();
			cafSpy.mockRestore();
		}
	});
});

describe("AugurChat and the text that was not sent", () => {
	const QUESTION = "How do these two reports disagree?";

	beforeEach(() => {
		streamCalls.length = 0;
	});

	it("gives the text back when the page opens again", async () => {
		const first = await render(AugurChat);
		await input().fill(QUESTION);
		await settle();
		await first.unmount();

		await render(AugurChat);

		await expect.element(input()).toHaveValue(QUESTION);
	});

	it("forgets the text once it is sent", async () => {
		const first = await render(AugurChat);
		await input().fill(QUESTION);
		await submit().click();
		await settle();
		await first.unmount();

		await render(AugurChat);

		await expect.element(input()).toHaveValue("");
	});

	it("puts the question back when nothing came of it, and asks it only once again", async () => {
		await render(AugurChat);
		await input().fill(QUESTION);
		await submit().click();
		await settle();
		calls()[0]?.onError?.(new Error("[unauthenticated] HTTP 401"));

		await expect.element(input()).toHaveValue(QUESTION);
		await submit().click();
		await settle();

		expect(calls()[1]?.options.messages).toEqual([
			{ role: "user", content: QUESTION },
		]);
	});

	it("keeps the box empty when part of the answer arrived", async () => {
		await render(AugurChat);
		await input().fill(QUESTION);
		await submit().click();
		await settle();
		calls()[0]?.onDelta?.("They");
		calls()[0]?.onError?.(new Error("connection lost"));
		await settle();

		await expect.element(input()).toHaveValue("");
	});

	it("keeps an unsent text with the article it was opened for", async () => {
		const view = await render(AugurChat, {
			props: { initialContext: "About arena allocators: " },
		});
		await input().fill("About arena allocators: who frees them?");
		await settle();

		await view.rerender({ initialContext: "About chip supply: " });
		await expect.element(input()).toHaveValue("About chip supply: ");

		await view.rerender({ initialContext: "" });
		await expect.element(input()).toHaveValue("");

		await view.rerender({ initialContext: "About arena allocators: " });
		await expect
			.element(input())
			.toHaveValue("About arena allocators: who frees them?");
	});

	describe.each([
		[
			"has no room left",
			() =>
				vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
					throw new DOMException("No room", "QuotaExceededError");
				}),
		],
		[
			"keeps nothing at all",
			() =>
				vi.spyOn(window, "sessionStorage", "get").mockImplementation(() => {
					throw new DOMException("Denied", "SecurityError");
				}),
		],
	])("in a browser that %s", (_name, refuse) => {
		afterEach(() => vi.restoreAllMocks());

		it("still takes the text and sends it", async () => {
			refuse();
			await render(AugurChat);

			await input().fill(QUESTION);
			await settle();
			await expect.element(input()).toHaveValue(QUESTION);
			await submit().click();
			await settle();

			expect(calls()[0]?.options.messages).toEqual([
				{ role: "user", content: QUESTION },
			]);
			await expect.element(input()).toHaveValue("");
		});
	});
});

describe("AugurChat and the reader's open questions", () => {
	const answer = () =>
		calls()[0]?.onComplete?.({
			answer: "Because.",
			citations: [],
			relatedCitations: [],
		});

	beforeEach(async () => {
		streamCalls.length = 0;
		await page.viewport(PHONE.width, PHONE.height);
		let now = 0;
		vi.spyOn(performance, "now").mockImplementation(() => (now += 1000));
		listTakeaways.mockResolvedValue({
			items: [
				takeaway("q-1", "Why both?"),
				takeaway("q-2", "Settled already", { resolvedAt: new Date() }),
				takeaway("n-1", "Just a note", {
					stance: AnnotationStance.INSIGHT,
				}),
			],
			nextPageToken: "",
		});
	});

	it("offers only the questions still open, on the start screen", async () => {
		await render(AugurChat);

		await expect
			.element(page.getByRole("link", { name: /Why both/ }))
			.toBeInTheDocument();
		expect(document.body.textContent).not.toContain("Settled already");
		expect(document.body.textContent).not.toContain("Just a note");
	});

	it("resolves the question the thread was opened from", async () => {
		await render(AugurChat, {
			props: { initialQuestion: "Why both?", resolvesId: "q-1" },
		});
		answer();

		await page.getByRole("button", { name: "Resolve question" }).click();
		await page.getByRole("button", { name: "Save" }).click();

		await expect
			.element(page.getByText("Question resolved."))
			.toBeInTheDocument();
		await expect.element(input()).toHaveFocus();
		expect(
			page.getByRole("button", { name: "Resolve question" }).elements(),
		).toHaveLength(0);
	});

	it("offers no Resolve for a question that is no longer open", async () => {
		await render(AugurChat, {
			props: { initialQuestion: "Why both?", resolvesId: "q-2" },
		});
		answer();

		await expect.element(page.getByText("Because.")).toBeInTheDocument();
		await expect.element(input()).toBeEnabled();
		expect(
			page.getByRole("button", { name: "Resolve question" }).elements(),
		).toHaveLength(0);
	});

	it("never sends a question from the address into a stored conversation", async () => {
		const view = await render(AugurChat, {
			props: { initialConversationId: "conv-1" },
		});

		await view.rerender({ initialQuestion: "Why both?" });
		await settle();

		expect(calls()).toHaveLength(0);
	});
});

describe("AugurChat after the first review", () => {
	const answer = () =>
		calls()[0]?.onComplete?.({
			answer: "Because.",
			citations: [],
			relatedCitations: [],
		});
	const turn = (role: "user" | "assistant", message: string, n: number) => ({
		id: `${role}-${n}`,
		role,
		message,
	});

	beforeEach(async () => {
		streamCalls.length = 0;
		curateThemeItem.mockReset();
		await page.viewport(PHONE.width, PHONE.height);
	});

	it("drops what was only searched when the answer cites nothing", async () => {
		await render(AugurChat, { props: { initialQuestion: "Why?" } });
		calls()[0]?.onMeta?.([{ url: "", title: "Searched", kind: "ARTICLE" }]);

		answer();

		await expect.element(page.getByText("Because.")).toBeInTheDocument();
		await expect.element(input()).toBeEnabled();
		expect(document.querySelector(".a-src")).toBeNull();
	});

	it("links History where it says a stopped answer stays", async () => {
		await render(AugurChat);
		await input().fill("Long one");
		await submit().click();
		await page.getByRole("button", { name: "Stop" }).click();

		const notice = page
			.getByRole("status")
			.filter({ hasText: "starts a new conversation" });
		await expect
			.element(notice.getByRole("link", { name: "History" }))
			.toHaveAttribute("href", "/augur/history");
	});

	// The server gives an answer ten minutes; until then it is still on its way, and would be filed after a follow-up.
	it.each([
		["a minute", 60_000, /The answer is still being written/, "", 1],
		["an hour", 3_600_000, /No answer was saved/, "conv-1", 2],
	])(
		"treats a question left unanswered for %s accordingly",
		async (_, age, notice, conversationId, turns) => {
			await render(AugurChat, {
				props: {
					initialMessages: [
						{
							...turn("user", "Why?", 0),
							createdAt: new Date(Date.now() - age),
						},
					],
					initialConversationId: "conv-1",
				},
			});
			await expect.element(page.getByText(notice)).toBeInTheDocument();

			await input().fill("And now?");
			await submit().click();

			expect(calls()[0]?.options.conversationId).toBe(conversationId);
			expect(calls()[0]?.options.messages).toHaveLength(turns);
		},
	);

	it("names the field for a new question after Stop", async () => {
		await render(AugurChat);
		await input().fill("First");
		await submit().click();
		await page.getByRole("button", { name: "Stop" }).click();

		await expect
			.element(page.getByRole("textbox", { name: "Ask a new question" }))
			.toBeInTheDocument();
	});

	it("keeps to the saved question when a stopped one is retried", async () => {
		const onConversationIdChange = vi.fn();
		await render(AugurChat, {
			props: {
				initialQuestion:
					"Regarding the article: Plugins [articleId: 11111111-1111-4111-8111-111111111111]\n\nQuestion:\nWhy?",
				onConversationIdChange,
			},
		});
		await page.getByRole("button", { name: "Stop" }).click();

		await page.getByRole("button", { name: "Retry" }).click();
		calls()[1]?.onConversationId?.("conv-2");

		expect(onConversationIdChange.mock.calls).toEqual([["conv-2"]]);
	});

	it("drops the still-writing notice once something else is asked", async () => {
		await render(AugurChat, {
			props: {
				// Two stored, and the thread that replaces them is two long as well.
				initialMessages: [
					turn("assistant", "Why this was picked.", 0),
					{ ...turn("user", "Why?", 1), createdAt: new Date() },
				],
				initialConversationId: "conv-1",
			},
		});

		await input().fill("And now?");
		await submit().click();

		await expect
			.element(page.getByRole("button", { name: "Stop" }))
			.toBeInTheDocument();
		calls()[0]?.onComplete?.({
			answer: "Because.",
			citations: [],
			relatedCitations: [],
		});
		await expect.element(page.getByText("Because.")).toBeInTheDocument();
		expect(
			page.getByText(/The answer is still being written/).elements(),
		).toHaveLength(0);
	});

	it("puts the reason of a refusal where it can be seen", async () => {
		await render(AugurChat);
		await input().fill("Third at once");
		await submit().click();
		calls()[0]?.onError?.(
			new ConnectError(
				"your earlier questions are still being answered",
				Code.ResourceExhausted,
			),
		);

		await expect
			.element(
				page.getByText(/Augur is still answering your earlier questions/),
			)
			.toBeVisible();
	});

	it("tells the page to drop the asked question when stopped before it has a name", async () => {
		const onStopUnnamed = vi.fn();
		await render(AugurChat, {
			props: { initialQuestion: "Why?", onStopUnnamed },
		});

		await page.getByRole("button", { name: "Stop" }).click();

		expect(onStopUnnamed).toHaveBeenCalledTimes(1);
	});

	it("makes the first question the heading when the thread starts with an answer", async () => {
		await render(AugurChat, {
			props: {
				initialMessages: [
					turn("assistant", "Why this was picked.", 0),
					turn("user", "Tell me more", 1),
				],
			},
		});

		await expect
			.element(page.getByRole("heading", { level: 1, name: "Tell me more" }))
			.toBeInTheDocument();
	});

	it("does not save on a press that lands as the answer finishes", async () => {
		vi.spyOn(performance, "now").mockReturnValue(5000);
		await render(AugurChat, {
			props: {
				themeId: "01938e82-7c00-7a7b-9b10-100000000001",
				initialQuestion: "Why?",
			},
		});
		answer();

		await page.getByTestId("augur-promote-to-theme").click();

		expect(curateThemeItem).not.toHaveBeenCalled();
		vi.restoreAllMocks();
	});
});
