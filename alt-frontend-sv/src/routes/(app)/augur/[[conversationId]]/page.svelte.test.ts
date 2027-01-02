import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

// The page reads the query string off `page` in `$app/state`, and there is no
// router in browser mode to supply one. A hoisted state object with a getter/setter
// lets each test arrive at the page with the URL that test is about.
const { pageState } = vi.hoisted(() => {
	const value: { url: URL } = { url: new URL("http://localhost/augur") };
	return {
		pageState: {
			data: {},
			params: {},
			get url() {
				return value.url;
			},
			set url(next: URL) {
				value.url = next;
			},
		},
	};
});

vi.mock("$app/state", () => ({ page: pageState }));

// `goto` needs a live router; in browser mode there is none.
const { goto } = vi.hoisted(() => ({ goto: vi.fn() }));
vi.mock("$app/navigation", () => ({ goto }));

/** One recorded call to the model, with the handles the stream was given. */
type StreamCall = {
	options: {
		messages: { role: string; content: string }[];
		conversationId?: string;
	};
	controller: AbortController;
	onComplete?: (result: {
		answer: string;
		citations: never[];
		relatedCitations: never[];
	}) => void;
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
				_onDelta?: unknown,
				_onThinking?: unknown,
				_onMeta?: unknown,
				onComplete?: unknown,
				_onFallback?: unknown,
				_onError?: unknown,
				_onProgress?: unknown,
				onConversationId?: unknown,
			) => {
				const controller = new AbortController();
				streamCalls.push({ options, controller, onComplete, onConversationId });
				return controller;
			},
		),
	};
});

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	streamAugurChat,
}));

const { curateThemeItem } = vi.hoisted(() => ({
	curateThemeItem: vi.fn(),
}));

vi.mock("#lib/connect/reading.js", async (importOriginal) => {
	const actual =
		await importOriginal<typeof import("#lib/connect/reading.js")>();
	return {
		...actual,
		curateThemeItem,
		listTakeaways: async () => ({ items: [], nextPageToken: "" }),
	};
});

import { ThemeCurationKind } from "#lib/connect/reading.js";
import Page from "./+page.svelte";

const PORTRAIT = { width: 820, height: 1180 };
const LANDSCAPE = { width: 1180, height: 820 };

const QUESTION = "What changed in AI chips today?";

const calls = () => streamCalls as StreamCall[];

/** The media query listener fires off a browser event, so yield a frame. */
async function settle() {
	await new Promise((resolve) => setTimeout(resolve, 50));
}

function arriveWith(search = "") {
	pageState.url = new URL(`http://localhost/augur${search}`);
}

const hasAugurClass = () =>
	document.documentElement.classList.contains("augur-page");

describe("Augur page overflow lock", () => {
	beforeEach(() => {
		arriveWith();
	});

	afterEach(() => {
		document.documentElement.classList.remove("augur-page");
	});

	it("locks <html> scrolling on a phone", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle();

		expect(hasAugurClass()).toBe(true);
	});

	it("leaves <html> alone at a desktop width", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await settle();

		expect(hasAugurClass()).toBe(false);
	});

	it("releases the lock when the tablet is rotated into landscape", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle();
		expect(hasAugurClass()).toBe(true);

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle();

		// `onMount` added the class once and only removed it on unmount, so the
		// desktop layout was left with `overflow: hidden` pinned on <html> and
		// nothing on the page able to scroll.
		expect(hasAugurClass()).toBe(false);
	});

	it("takes the lock when a desktop session is rotated onto a phone", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await settle();
		expect(hasAugurClass()).toBe(false);

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle();

		// The mirror of the case above: the phone shell is `position: fixed`, so
		// without the lock the document scrolls behind it.
		expect(hasAugurClass()).toBe(true);
	});

	it("releases the lock when the page goes away", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		const { unmount } = await render(Page);
		await settle();
		expect(hasAugurClass()).toBe(true);

		await unmount();
		expect(hasAugurClass()).toBe(false);
	});
});

// A question costs money and takes the reader's time. Turning the phone is not
// asking again — but the page used to hold two separately written chats and
// swap between them on the viewport, so every rotation destroyed the thread,
// mounted the other implementation, and let its own "have I sent this yet"
// guard start again from empty. One question, three answers billed, and the
// conversation gone each time.
describe("Augur page, question arriving in the URL", () => {
	beforeEach(() => {
		streamCalls.length = 0;
		streamAugurChat.mockClear();
		arriveWith(`?q=${encodeURIComponent(QUESTION)}`);
	});

	afterEach(() => {
		document.documentElement.classList.remove("augur-page");
	});

	it("asks the model once, however the phone is turned", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await settle();
		expect(calls()).toHaveLength(1);

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle();
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle();

		expect(calls()).toHaveLength(1);
		expect(calls()[0]?.options.messages.at(-1)?.content).toBe(QUESTION);
	});

	it("keeps streaming the answer it started when the phone is turned", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await settle();

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle();

		// Aborting here throws away an answer the reader is already paying for.
		expect(calls()[0]?.controller.signal.aborted).toBe(false);
	});

	it("keeps the answered thread through a rotation", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await settle();

		calls()[0]?.onComplete?.({
			answer: "Inference chips got cheaper.",
			citations: [],
			relatedCitations: [],
		});
		await expect
			.element(page.getByText("Inference chips got cheaper."))
			.toBeInTheDocument();

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle();
		await expect
			.element(page.getByText("Inference chips got cheaper."))
			.toBeInTheDocument();

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle();
		await expect
			.element(page.getByText("Inference chips got cheaper."))
			.toBeInTheDocument();
		await expect.element(page.getByText(QUESTION)).toBeInTheDocument();
	});

	it("abandons the stream when the page itself goes away", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		const { unmount } = await render(Page);
		await settle();
		expect(calls()).toHaveLength(1);

		await unmount();

		expect(calls()[0]?.controller.signal.aborted).toBe(true);
	});

	it("puts the persisted conversation id in the URL through the router", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle();

		calls()[0]?.onConversationId?.("conv-42");

		expect(goto).toHaveBeenCalledWith("/augur/conv-42", {
			replace: true,
			reset: false,
		});
	});

	it("takes the asked question out of the address when stopped before the id", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		goto.mockClear();
		await render(Page);
		await settle();

		await page.getByRole("button", { name: "Stop" }).click();

		expect(goto).toHaveBeenCalledWith("/augur", {
			replace: true,
			reset: false,
		});
	});

	it("shows linked theme banner and promotes completed assistant insight back to the theme", async () => {
		const themeId = "01938e82-7c00-7a7b-9b10-100000000001";
		curateThemeItem.mockReset();
		curateThemeItem.mockResolvedValueOnce({
			curationId: "cur-promoted-1",
			themeId,
			kind: ThemeCurationKind.PROMOTE_AUGUR_INSIGHT,
			targetHash: "",
			targetText: QUESTION,
			userNote: "Inference chips got cheaper.",
			augurConversationId: "conv-theme-1",
			createdAt: new Date("2026-11-28T03:00:00Z"),
		});
		arriveWith(
			`?q=${encodeURIComponent(QUESTION)}&themeId=${themeId}&themeTitle=${encodeURIComponent("AI Chips")}`,
		);

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await settle();

		const banner = page.getByTestId("augur-theme-banner");
		await expect.element(banner).toBeInTheDocument();
		await expect.element(banner).toMatchTextContent("Theme: AI Chips");
		await expect
			.element(banner.getByRole("link", { name: "Back to theme" }))
			.toHaveAttribute("href", `/knowledge/themes/${themeId}`);

		calls()[0]?.onConversationId?.("conv-theme-1");
		calls()[0]?.onComplete?.({
			answer: "Inference chips got cheaper.",
			citations: [],
			relatedCitations: [],
		});
		await settle();
		// Past the moment in which a press is taken for one meant for Stop.
		const later = performance.now() + 1000;
		vi.spyOn(performance, "now").mockReturnValue(later);

		const promoteBtn = page.getByTestId("augur-promote-to-theme");
		await expect.element(promoteBtn).toBeInTheDocument();
		await promoteBtn.click();
		await settle();

		expect(curateThemeItem).toHaveBeenCalledWith(expect.anything(), {
			themeId,
			kind: ThemeCurationKind.PROMOTE_AUGUR_INSIGHT,
			targetText: QUESTION,
			userNote: "Inference chips got cheaper.",
			augurConversationId: "conv-theme-1",
		});
		await expect.element(promoteBtn).toHaveTextContent("Saved to theme");
		await expect.element(promoteBtn).toBeDisabled();
	});
});
