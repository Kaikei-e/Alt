import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page as testPage } from "vitest/browser";
import { render } from "vitest-browser-svelte";

vi.mock("#lib/connect/reading.js", { spy: true });
vi.mock("#lib/connect/transport-client.js", { spy: true });

import { recordReadingEvents } from "#lib/connect/reading.js";
import { createClientTransport } from "#lib/connect/transport-client.js";
import {
	flushReadingEvents,
	ReadingSurface,
} from "#lib/reading/instrumentation.js";

const mockGetFeedContent = vi.fn();
const mockGetArticleSourceURL = vi
	.fn()
	.mockResolvedValue({ url: "", title: "" });
vi.mock("#lib/api/client/articles.js", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		getFeedContentOnTheFlyClient: (...args: unknown[]) =>
			mockGetFeedContent(...args),
		getArticleSourceURLClient: (...args: unknown[]) =>
			mockGetArticleSourceURL(...args),
	};
});

const mockSpeechPlay = vi.fn();
const mockSpeechStop = vi.fn();
let speechStateOverride = $state<
	"idle" | "loading" | "playing" | "error" | "unavailable"
>("idle");
vi.mock("#lib/hooks/useSummarySpeech.svelte.js", () => ({
	createSummarySpeech: () => ({
		get state() {
			return speechStateOverride;
		},
		play: mockSpeechPlay,
		stop: mockSpeechStop,
	}),
}));

const mockSummarize = vi.fn();
const mockSummarizerReset = vi.fn();
const mockSummarizerAbort = vi.fn();
let summarizerOverride: Partial<{
	summary: string | null;
	isSummarizing: boolean;
	summaryError: string | null;
	summaryUnavailable: boolean;
	buttonState: "idle" | "loading" | "error" | "success";
}> = {};
vi.mock("#lib/hooks/useSummarize.svelte.js", () => ({
	useSummarize: () => ({
		summary: null,
		isSummarizing: false,
		summaryError: null,
		summaryUnavailable: false,
		buttonState: "idle" as const,
		summarize: mockSummarize,
		abort: mockSummarizerAbort,
		reset: mockSummarizerReset,
		...summarizerOverride,
	}),
}));

const idleTranslator = {
	translation: null as string | null,
	isTranslating: false,
	isPartial: false,
	translationError: null as string | null,
	showTranslation: false,
	targetLanguage: "ja",
	buttonState: "idle" as "idle" | "loading" | "error" | "success",
};
let translatorState = $state({ ...idleTranslator });
vi.mock("#lib/hooks/useTranslate.svelte.js", () => ({
	useTranslate: () => ({
		get translation() {
			return translatorState.translation;
		},
		get isTranslating() {
			return translatorState.isTranslating;
		},
		get isPartial() {
			return translatorState.isPartial;
		},
		get translationError() {
			return translatorState.translationError;
		},
		get showTranslation() {
			return translatorState.showTranslation;
		},
		get targetLanguage() {
			return translatorState.targetLanguage;
		},
		get buttonState() {
			return translatorState.buttonState;
		},
		translate: vi.fn(),
		toggleView: vi.fn(),
		abort: vi.fn(),
		reset: vi.fn(),
	}),
}));

import ArticleReaderBody from "./ArticleReaderBody.svelte";
import { createArticleReader } from "./createArticleReader.svelte.js";

describe("ArticleReaderBody + createArticleReader", () => {
	beforeEach(async () => {
		vi.clearAllMocks();
		vi.mocked(recordReadingEvents).mockResolvedValue({
			accepted: 0,
			duplicates: 0,
			readArticleIds: [],
		});
		await flushReadingEvents();
		vi.mocked(recordReadingEvents).mockClear();
		vi.mocked(recordReadingEvents).mockResolvedValue({
			accepted: 1,
			duplicates: 0,
			readArticleIds: [],
		});
		vi.mocked(createClientTransport).mockReturnValue(
			{} as ReturnType<typeof createClientTransport>,
		);
		summarizerOverride = {};
		speechStateOverride = "idle";
		translatorState = { ...idleTranslator };
	});

	it("renders fetched content, retries unstamped ResourceExhausted once, and ends reading session on unmount", async () => {
		const artId = "01938e82-7c00-7a7b-9b10-000000000105";
		mockGetFeedContent
			.mockRejectedValueOnce(
				new ConnectError("Rate limited", Code.ResourceExhausted, {
					"Retry-After": "0",
				}),
			)
			.mockResolvedValueOnce({
				content: "<p>Unified reader body.</p>",
				article_id: artId,
			});

		let reader!: ReturnType<typeof createArticleReader>;
		const cleanup = $effect.root(() => {
			reader = createArticleReader({
				getArticleId: () => artId,
				getUrl: () => "https://example.com/unified",
				getTitle: () => "Unified Title",
				getSurface: () => ReadingSurface.ARTICLE_PAGE,
			});
		});

		const { unmount } = await render(ArticleReaderBody, {
			props: { reader },
		});

		await expect
			.element(testPage.getByText("Unified reader body."))
			.toBeInTheDocument();
		expect(mockGetFeedContent).toHaveBeenCalledTimes(2);

		await unmount();
		cleanup();

		await vi.waitFor(() =>
			expect(recordReadingEvents).toHaveBeenCalledTimes(1),
		);
		const events = vi.mocked(recordReadingEvents).mock.calls[0]?.[1] ?? [];
		expect(events.map((e) => e.event?.case)).toContain("sessionEnded");
	});

	it("shows read-aloud control when summary completes and plays/stops speech", async () => {
		summarizerOverride = {
			summary: "Concise article summary.",
			isSummarizing: false,
			summaryError: null,
			buttonState: "success",
		};
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Unified reader body.</p>",
			article_id: "art-2",
		});

		let reader!: ReturnType<typeof createArticleReader>;
		const cleanup = $effect.root(() => {
			reader = createArticleReader({
				getArticleId: () => "art-2",
				getUrl: () => "https://example.com/speech",
				getTitle: () => "Speech Article",
				getSurface: () => ReadingSurface.GALLERY,
			});
		});

		const { unmount } = await render(ArticleReaderBody, {
			props: { reader },
		});

		const speechBtn = testPage.getByTestId("summary-speech-button");
		await expect.element(speechBtn).toBeInTheDocument();
		await speechBtn.click();
		expect(mockSpeechPlay).toHaveBeenCalledWith("Concise article summary.");

		speechStateOverride = "playing";
		await expect.element(speechBtn).toHaveTextContent("Stop");
		await speechBtn.click();
		expect(mockSpeechStop).toHaveBeenCalled();

		await unmount();
		cleanup();
		expect(mockSpeechStop).toHaveBeenCalled();
	});

	it("reserves article-end connections slot without rendering an empty frame when omitted", async () => {
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Body for connections test.</p>",
			article_id: "art-3",
		});

		let reader!: ReturnType<typeof createArticleReader>;
		const cleanup = $effect.root(() => {
			reader = createArticleReader({
				getArticleId: () => "art-3",
				getUrl: () => "https://example.com/conn",
				getTitle: () => "Conn Article",
				getSurface: () => ReadingSurface.ARTICLE_PAGE,
			});
		});

		const { container, unmount } = await render(ArticleReaderBody, {
			props: { reader },
		});

		await expect
			.element(testPage.getByText("Body for connections test."))
			.toBeInTheDocument();

		expect(
			container.querySelector('[data-testid="article-end-connections"]'),
		).toBeNull();
		expect(
			container.querySelector('[data-testid="article-end-branches"]'),
		).toBeNull();

		await unmount();
		cleanup();
	});

	it("opens a relative link in the body on the article's own site", async () => {
		mockGetFeedContent.mockResolvedValueOnce({
			content: '<p><a href="/about">About the author</a></p>',
			article_id: "art-4",
		});
		let reader!: ReturnType<typeof createArticleReader>;
		const cleanup = $effect.root(() => {
			reader = createArticleReader({
				getArticleId: () => "art-4",
				getUrl: () => "https://example.com/posts/4",
				getTitle: () => "Links",
				getSurface: () => ReadingSurface.ARTICLE_PAGE,
			});
		});
		const { unmount } = await render(ArticleReaderBody, { props: { reader } });

		await expect
			.element(testPage.getByRole("link", { name: "About the author" }))
			.toHaveAttribute("href", "https://example.com/about");

		await unmount();
		cleanup();
	});

	async function renderTranslation(state: Partial<typeof idleTranslator>) {
		translatorState = { ...idleTranslator, showTranslation: true, ...state };
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Original body.</p>",
			article_id: "art-tr",
		});
		let reader!: ReturnType<typeof createArticleReader>;
		const cleanup = $effect.root(() => {
			reader = createArticleReader({
				getArticleId: () => "art-tr",
				getUrl: () => "https://example.com/translate",
				getTitle: () => "Translated Article",
				getSurface: () => ReadingSurface.ARTICLE_PAGE,
			});
		});
		const view = await render(ArticleReaderBody, { props: { reader } });
		const banner = testPage.getByTestId("article-translation-banner");
		await expect.element(banner).toBeInTheDocument();
		return {
			label: (text: string) => banner.getByText(text, { exact: true }),
			partialNotice: testPage.getByTestId("translation-partial"),
			sentinel: () =>
				view.container.querySelector<HTMLElement>(".reading-end-sentinel"),
			leave: async () => {
				await view.unmount();
				cleanup();
			},
		};
	}

	it("says when only the first part of a long article was translated", async () => {
		const view = await renderTranslation({
			translation: "最初の部分です。",
			isPartial: true,
			buttonState: "success",
		});

		await expect
			.element(view.label("Partly translated · Japanese"))
			.toBeInTheDocument();
		await expect
			.element(view.partialNotice)
			.toHaveTextContent(
				"This article is too long to translate in full. Only the first part is shown.",
			);
		await view.leave();
	});

	it("calls a whole translation translated and adds no notice", async () => {
		const view = await renderTranslation({
			translation: "全文です。",
			buttonState: "success",
		});

		await expect.element(view.label("Japanese")).toBeInTheDocument();
		await expect.element(view.partialNotice).not.toBeInTheDocument();
		await view.leave();
	});

	it("does not call an interrupted translation translated", async () => {
		const view = await renderTranslation({
			translation: "途中まで",
			translationError: "[internal] stream cut",
			buttonState: "error",
		});

		await expect
			.element(view.label("Interrupted · Japanese"))
			.toBeInTheDocument();
		await expect
			.element(testPage.getByTestId("translation-interrupted"))
			.toBeInTheDocument();
		await view.leave();
	});

	it("does not offer the end of the article to the reading record while a translation is arriving", async () => {
		const view = await renderTranslation({
			translation: "",
			isTranslating: true,
			buttonState: "loading",
		});
		expect(view.sentinel()?.getClientRects().length).toBe(0);

		translatorState = {
			...translatorState,
			translation: "全文です。",
			isTranslating: false,
			buttonState: "success",
		};
		await vi.waitFor(() =>
			expect(view.sentinel()?.getClientRects().length).toBe(1),
		);
		await view.leave();
	});

	it("renders a neutral reading-only note without error chrome when a refusal arrives", async () => {
		summarizerOverride = {
			summary: "",
			summaryError: "This source is for reading only.",
			summaryUnavailable: true,
			buttonState: "idle",
		};
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Body.</p>",
			article_id: "art-ro",
		});

		let reader!: ReturnType<typeof createArticleReader>;
		const cleanup = $effect.root(() => {
			reader = createArticleReader({
				getArticleId: () => "art-ro",
				getUrl: () => "https://example.com/ro",
				getTitle: () => "RO Article",
				getSurface: () => ReadingSurface.ARTICLE_PAGE,
			});
		});

		const { unmount } = await render(ArticleReaderBody, {
			props: { reader },
		});

		const notice = testPage.getByTestId("summary-reading-only");
		await expect
			.element(notice)
			.toHaveTextContent("This source is for reading only.");
		expect(testPage.getByText("SUMMARIZE ERROR").query()).toBeNull();
		expect(testPage.getByRole("alert").query()).toBeNull();

		await unmount();
		cleanup();
	});

	it("says what could not be loaded, offers Retry and the original, and shows what the feed sent", async () => {
		mockGetFeedContent.mockRejectedValueOnce(new Error("down"));
		let reader!: ReturnType<typeof createArticleReader>;
		const cleanup = $effect.root(() => {
			reader = createArticleReader({
				getArticleId: () => "art-down",
				getUrl: () => "https://example.com/down",
				getTitle: () => "Down Article",
				getSurface: () => ReadingSurface.ARTICLE_PAGE,
			});
		});

		const { unmount } = await render(ArticleReaderBody, {
			props: { reader, fallbackDescription: "The feed's own words." },
		});

		const failed = testPage.getByTestId("article-content-failed");
		await expect
			.element(failed)
			.toMatchTextContent("Could not load the full text.");
		await expect
			.element(failed.getByRole("button", { name: "Retry" }))
			.toBeInTheDocument();
		await expect
			.element(failed.getByRole("link", { name: "Open original" }))
			.toBeInTheDocument();
		await expect
			.element(testPage.getByRole("heading", { name: "What the feed sent" }))
			.toBeInTheDocument();
		// One way to the original, and nothing that needs the missing text.
		expect(
			testPage.getByRole("link", { name: "Open original" }).elements(),
		).toHaveLength(1);
		expect(testPage.getByTestId("translate-button").query()).toBeNull();

		await unmount();
		cleanup();
	});
});
