/**
 * A conversation loaded from the server is the reader's own past. Turning the
 * phone must not throw it away — which it did, because the page mounted one of
 * two separately written chats depending on the width, and the loaded messages
 * lived inside whichever one happened to be alive.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

const CONVERSATION_ID = "conv-77";

let openConversation = $state(CONVERSATION_ID);

vi.mock("$app/state", () => ({
	page: {
		data: {},
		url: new URL("http://localhost/augur/conv-77"),
		get params() {
			return { conversationId: openConversation };
		},
	},
}));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

import { goto } from "$app/navigation";

type StreamCall = {
	options: { conversationId?: string };
	onComplete?: (result: {
		answer: string;
		citations: never[];
		relatedCitations: never[];
	}) => void;
	onConversationId?: (id: string) => void;
};

const { getAugurConversation, streamCalls, streamAugurChat } = vi.hoisted(
	() => {
		const streamCalls: unknown[] = [];
		return {
			getAugurConversation: vi.fn(),
			streamCalls,
			streamAugurChat: vi.fn(
				(
					_transport: unknown,
					options: unknown,
					_onDelta?: unknown,
					_onThinking?: unknown,
					_onMeta?: unknown,
					onComplete?: unknown,
					_onFallback?: unknown,
					_onError?: unknown,
					_onProgress?: unknown,
					onConversationId?: unknown,
				) => {
					streamCalls.push({ options, onComplete, onConversationId });
					return new AbortController();
				},
			),
		};
	},
);

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	getAugurConversation,
	streamAugurChat,
}));

vi.mock("#lib/connect/reading.js", async (importOriginal) => ({
	...(await importOriginal<typeof import("#lib/connect/reading.js")>()),
	listTakeaways: async () => ({ items: [], nextPageToken: "" }),
}));

import Page from "./+page.svelte";

const PORTRAIT = { width: 820, height: 1180 };
const LANDSCAPE = { width: 1180, height: 820 };

const calls = () => streamCalls as StreamCall[];

async function settle() {
	await new Promise((resolve) => setTimeout(resolve, 50));
}

describe("Augur conversation page", () => {
	beforeEach(() => {
		streamCalls.length = 0;
		openConversation = CONVERSATION_ID;
		getAugurConversation
			.mockReset()
			.mockImplementation(async (_transport, id) => ({
				id,
				title: "Tell me about quantum chips",
				createdAt: null,
				messages: [
					{
						role: "user",
						content: "Tell me about quantum chips",
						createdAt: null,
						citations: [],
						relatedCitations: [],
					},
					{
						role: "assistant",
						content: "Quantum chips use qubits.",
						createdAt: null,
						citations: [],
						relatedCitations: [],
					},
				],
			}));
	});

	afterEach(() => {
		vi.clearAllMocks();
	});

	it("keeps a turn taken since the load through a rotation", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);

		const input = page.getByRole("textbox");
		await expect.element(input).toBeInTheDocument();

		// The turns the server sent survived a rotation even before, because
		// both chats were handed the same stored messages. What was lost was
		// everything said since — which is the part nothing can restore.
		await input.fill("And the error rates?");
		await page.getByRole("button", { name: "Ask", exact: true }).click();
		calls()[0]?.onComplete?.({
			answer: "About one in a thousand.",
			citations: [],
			relatedCitations: [],
		});
		await expect
			.element(page.getByText("About one in a thousand."))
			.toBeInTheDocument();

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle();
		await expect
			.element(page.getByText("And the error rates?"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("About one in a thousand."))
			.toBeInTheDocument();

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle();
		await expect
			.element(page.getByText("About one in a thousand."))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Quantum chips use qubits."))
			.toBeInTheDocument();

		// One fetch, one chat, one stream: rotating is not arriving.
		expect(getAugurConversation).toHaveBeenCalledTimes(1);
		expect(calls()).toHaveLength(1);
		expect(document.querySelectorAll("#augur-input")).toHaveLength(1);
	});

	it("threads a follow-up onto the conversation that was loaded", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);

		const input = page.getByRole("textbox");
		await expect.element(input).toBeInTheDocument();

		await input.fill("And the error rates?");
		await page.getByRole("button", { name: "Ask", exact: true }).click();

		expect(calls()).toHaveLength(1);
		expect(calls()[0]?.options.conversationId).toBe(CONVERSATION_ID);
	});

	it("keeps an unsent follow-up with its conversation", async () => {
		await render(Page);
		const input = page.getByRole("textbox");
		await input.fill("And the error rates?");
		await settle();

		openConversation = "conv-78";
		await settle();
		await expect.element(input).toHaveValue("");

		openConversation = CONVERSATION_ID;
		await settle();
		await expect.element(input).toHaveValue("And the error rates?");
	});

	it("asks once for a conversation it cannot load, and again only on Retry", async () => {
		const load = getAugurConversation.getMockImplementation();
		getAugurConversation.mockImplementation(async () => {
			await new Promise((resolve) => setTimeout(resolve, 20));
			throw new Error("Service unavailable");
		});
		await render(Page);

		await new Promise((resolve) => setTimeout(resolve, 500));
		expect(getAugurConversation).toHaveBeenCalledTimes(1);
		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Could not load this conversation.");

		if (load) getAugurConversation.mockImplementation(load);
		await page.getByRole("button", { name: "Retry" }).click();
		await expect
			.element(page.getByText("Quantum chips use qubits."))
			.toBeInTheDocument();
		expect(getAugurConversation).toHaveBeenCalledTimes(2);
	});

	it("ignores a conversation that arrives after the reader opened another", async () => {
		const load = getAugurConversation.getMockImplementation();
		let answerLate!: () => void;
		const late = new Promise<void>((resolve) => {
			answerLate = resolve;
		});
		getAugurConversation.mockImplementation(async (transport, id) => {
			const conversation = await load?.(transport, id);
			if (id !== CONVERSATION_ID) return conversation;
			await late;
			conversation.messages[1].content = "The answer of the other chat.";
			return conversation;
		});
		await render(Page);
		await settle();

		openConversation = "conv-78";
		await expect
			.element(page.getByText("Quantum chips use qubits."))
			.toBeInTheDocument();
		answerLate();
		await settle();

		// It used to take the place of the open chat, which then loaded again.
		expect(getAugurConversation).toHaveBeenCalledTimes(2);
		expect(
			page.getByText("The answer of the other chat.").elements(),
		).toHaveLength(0);
		await expect
			.element(page.getByText("Quantum chips use qubits."))
			.toBeInTheDocument();
	});

	it("leaves the old title behind when a new conversation takes the screen", async () => {
		await render(Page);
		const input = page.getByRole("textbox");
		await input.fill("Slow one");
		await page.getByRole("button", { name: "Ask", exact: true }).click();
		await page.getByRole("button", { name: "Stop" }).click();
		expect(document.title).toContain("quantum chips");

		await input.fill("Another matter");
		await page.getByRole("button", { name: "Ask", exact: true }).click();
		calls()[1]?.onConversationId?.("conv-99");

		await expect.poll(() => document.title).toBe("Ask Augur - Alt");
	});

	it("stays on the screen when a retry is stopped before it has a name", async () => {
		vi.mocked(goto).mockClear();
		await render(Page);
		const input = page.getByRole("textbox");
		await input.fill("Slow one");
		await page.getByRole("button", { name: "Ask", exact: true }).click();
		await page.getByRole("button", { name: "Stop" }).click();
		await input.fill("Another");
		await page.getByRole("button", { name: "Ask", exact: true }).click();

		await page.getByRole("button", { name: "Stop" }).click();

		expect(goto).not.toHaveBeenCalled();
	});
});
