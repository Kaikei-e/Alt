import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page as testPage } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { goto } from "$app/navigation";

const DEFAULT_PAGE_URL =
	"http://localhost/articles/test-123?url=https%3A%2F%2Fexample.com%2Farticle&title=Test+Article";

// Read through a getter rather than captured at mock time: the masthead cases
// below vary the query string, and a frozen URL would make every one of them
// exercise the same handoff.
let currentArticleId = $state("test-123");
let currentPageURL = $state(new URL(DEFAULT_PAGE_URL));

vi.mock("$app/state", () => ({
	page: {
		data: {},
		get params() {
			return { id: currentArticleId };
		},
		get url() {
			return currentPageURL;
		},
	},
}));

// +page.svelte imports `goto` and the reader imports `beforeNavigate`
// from `$app/navigation`. `$app/navigation` re-exports via `export *`, which
// Vitest `{ spy: true }` automocking cannot wrap, so we provide an explicit
// factory mock with both bindings (`goto` stubbed to prevent real browser
// navigation mid-test, and `beforeNavigate` stubbed). The client and connect
// modules below have concrete named exports and use `{ spy: true }`.
vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
	beforeNavigate: vi.fn(),
	pushState: vi.fn(),
	replaceState: vi.fn(),
}));
vi.mock("#lib/api/client/knowledge_home.js", { spy: true });
vi.mock("#lib/connect/reading.js", { spy: true });
vi.mock("#lib/connect/transport-client.js", { spy: true });

import { trackHomeActionClient } from "#lib/api/client/knowledge_home.js";
import {
	ConnectionJudgment,
	getReadTodayQueue,
	listArticleConnections,
	QueueArticleOutcome,
	queueArticle,
	recordReadingEvents,
	unqueueArticle,
} from "#lib/connect/reading.js";
import { createClientTransport } from "#lib/connect/transport-client.js";
import {
	flushReadingEvents,
	ReadingSurface,
} from "#lib/reading/instrumentation.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";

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

const mockTrackHomeActionClient = vi.mocked(trackHomeActionClient);
const mockRecordReadingEvents = vi.mocked(recordReadingEvents);

beforeEach(async () => {
	readTodayQueue.reset();
	mockRecordReadingEvents.mockResolvedValue({
		accepted: 0,
		duplicates: 0,
		readArticleIds: [],
	});
	await flushReadingEvents();
	mockRecordReadingEvents.mockClear();
	mockRecordReadingEvents.mockResolvedValue({
		accepted: 1,
		duplicates: 0,
		readArticleIds: [],
	});
	vi.mocked(getReadTodayQueue).mockResolvedValue({
		items: [],
		cap: 7,
		readCountSince: 0,
	});
	vi.mocked(queueArticle).mockResolvedValue({
		outcome: QueueArticleOutcome.QUEUED,
		items: [],
		cap: 7,
	});
	vi.mocked(unqueueArticle).mockResolvedValue(undefined);
	mockTrackHomeActionClient.mockResolvedValue(undefined);
	vi.mocked(createClientTransport).mockReturnValue(
		{} as ReturnType<typeof createClientTransport>,
	);
});

const mockSpeechPlay = vi.fn();
const mockSpeechStop = vi.fn();
vi.mock("#lib/hooks/useSummarySpeech.svelte.js", () => ({
	createSummarySpeech: () => ({
		state: "idle",
		play: mockSpeechPlay,
		stop: mockSpeechStop,
	}),
}));

const mockSummarizerReset = vi.fn();
const mockSummarize = vi.fn();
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
		abort: vi.fn(),
		reset: mockSummarizerReset,
		...summarizerOverride,
	}),
}));

import Page from "./+page.svelte";

function renderPage() {
	return render(Page);
}

const connectError = (
	code: Code,
	headers: Record<string, string> = {},
): ConnectError =>
	new ConnectError(
		"Service temporarily unavailable due to circuit breaker",
		code,
		headers,
	);

// On a narrow screen Read today and Fetch live behind More.
async function openMore() {
	const more = testPage.getByRole("button", { name: "More", exact: true });
	await expect.element(more).toBeInTheDocument();
	if (more.element().getAttribute("aria-expanded") === "false") {
		await more.click();
	}
}

describe("Article page fetch button", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(goto).mockImplementation(async () => {});
		summarizerOverride = {};
		currentArticleId = "test-123";
		currentPageURL = new URL(DEFAULT_PAGE_URL);
	});

	it("shows disabled Fetching... button while loading", async () => {
		mockGetFeedContent.mockReturnValue(new Promise(() => {}));

		await renderPage();

		await openMore();
		const button = testPage.getByTestId("fetch-button");
		await expect.element(button).toBeInTheDocument();
		await expect.element(button).toHaveTextContent("Fetching…");
		await expect.element(button).toBeDisabled();
	});

	it("renders related reading after the capture bar when connections exist", async () => {
		const id = "01938e82-7c00-7a7b-9b10-300000000001";
		currentArticleId = id;
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Article content</p>",
			article_id: id,
		});
		vi.mocked(listArticleConnections).mockResolvedValue([
			{
				targetArticleId: "01938e82-7c00-7a7b-9b10-300000000002",
				title: "Earlier connected read",
				url: "https://example.com/earlier",
				readAt: new Date(2026, 10, 3, 12),
				takeaways: [],
				judgment: ConnectionJudgment.UNSPECIFIED,
			},
		]);

		await renderPage();

		await expect
			.element(testPage.getByRole("heading", { name: "Related reading" }))
			.toBeInTheDocument();
		expect(listArticleConnections).toHaveBeenCalledWith(expect.anything(), id);

		const capture = testPage.getByTestId("article-capture-bar").element();
		const related = testPage.getByTestId("article-end-connections").element();
		expect(
			capture.compareDocumentPosition(related) &
				Node.DOCUMENT_POSITION_FOLLOWING,
		).toBeTruthy();
	});

	it("offers Fetch again after a successful fetch", async () => {
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Article content</p>",
			article_id: "a1",
		});

		await renderPage();

		await openMore();
		const button = testPage.getByTestId("fetch-button");
		await expect.element(button).toHaveTextContent("Fetch again");
	});

	it("offers Retry on a fetch error", async () => {
		mockGetFeedContent.mockRejectedValueOnce(new Error("Network error"));

		await renderPage();

		await openMore();
		const button = testPage.getByTestId("fetch-button");
		await expect.element(button).toHaveTextContent("Retry fetch");
	});

	it("calls getFeedContentOnTheFlyClient with forceRefresh on re-fetch", async () => {
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Content</p>",
			article_id: "a1",
		});
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>New content</p>",
			article_id: "a1",
		});

		await renderPage();

		await openMore();
		const button = testPage.getByTestId("fetch-button");
		await expect.element(button).toHaveTextContent("Fetch again");

		await button.click();

		expect(mockGetFeedContent).toHaveBeenCalledTimes(2);
		expect(mockGetFeedContent).toHaveBeenLastCalledWith(
			"https://example.com/article",
			{ forceRefresh: true },
		);
	});

	it("resets summarizer on re-fetch", async () => {
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Content</p>",
			article_id: "a1",
		});
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>New content</p>",
			article_id: "a1",
		});

		await renderPage();

		await openMore();
		const button = testPage.getByTestId("fetch-button");
		await expect.element(button).toHaveTextContent("Fetch again");

		await button.click();

		expect(mockSummarizerReset).toHaveBeenCalled();
	});
});

describe("Article page Alt-Paper mobile layout", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(goto).mockImplementation(async () => {});
		summarizerOverride = {};
		currentArticleId = "test-123";
		currentPageURL = new URL(DEFAULT_PAGE_URL);
	});

	it("renders the masthead with the article title as its heading", async () => {
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Article body</p>",
			article_id: "a1",
		});

		await renderPage();

		const masthead = testPage.getByTestId("article-masthead");
		await expect.element(masthead).toBeInTheDocument();
		await expect
			.element(masthead.getByRole("heading", { level: 1 }))
			.toBeInTheDocument();
		await expect.element(masthead).toMatchTextContent("Test Article");
	});

	it("uses Alt-Paper surface tokens without rounded-lg/bg-white violations", async () => {
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Article body</p>",
			article_id: "a1",
		});

		const { container } = await renderPage();

		await expect
			.element(testPage.getByTestId("article-content-surface"))
			.toBeInTheDocument();

		const offenders = container.querySelectorAll(
			".rounded-lg, .rounded-xl, .rounded-2xl, .bg-white",
		);
		expect(offenders.length).toBe(0);
	});

	it("says Alt wrote the summary", async () => {
		summarizerOverride = {
			summary: "Condensed bullet list",
			buttonState: "success",
		};
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Article body</p>",
			article_id: "a1",
		});

		await renderPage();

		const summary = testPage.getByTestId("ai-summary");
		await expect.element(summary).toBeInTheDocument();
		await expect.element(summary).toMatchTextContent("Summary by Alt");
		await expect.element(summary).toMatchTextContent("Condensed bullet list");
	});

	it("flags an interrupted stream alongside the partial summary", async () => {
		// A cut stream leaves text on screen. Without the notice the reader
		// cannot tell a truncated summary from a short one.
		summarizerOverride = {
			summary: "Half a sentence before the stream",
			summaryError: "[unknown] missing EndStreamResponse",
			buttonState: "error",
		};
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Article body</p>",
			article_id: "a1",
		});

		await renderPage();

		await expect
			.element(testPage.getByTestId("ai-summary"))
			.toMatchTextContent("Half a sentence before the stream");
		await expect
			.element(testPage.getByTestId("summary-interrupted"))
			.toMatchTextContent(
				"Could not finish the summary. What is shown is incomplete.",
			);
	});

	it("shows the summarize error on its own when no text arrived", async () => {
		summarizerOverride = {
			summary: null,
			summaryError: "Failed to generate summary",
			buttonState: "error",
		};
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Article body</p>",
			article_id: "a1",
		});

		await renderPage();

		const alert = testPage.getByRole("alert");
		await expect
			.element(alert)
			.toMatchTextContent("Could not summarize this article.");
		await expect
			.element(alert)
			.toMatchTextContent("Failed to generate summary");
	});

	it("shows no interruption notice for a summary that completed", async () => {
		summarizerOverride = {
			summary: "Condensed bullet list",
			summaryError: null,
			buttonState: "success",
		};
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Article body</p>",
			article_id: "a1",
		});

		const { container } = await renderPage();

		await expect
			.element(testPage.getByTestId("ai-summary"))
			.toBeInTheDocument();
		expect(
			container.querySelector('[data-testid="summary-interrupted"]'),
		).toBeNull();
	});

	it("names every action in words on mobile", async () => {
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Article body</p>",
			article_id: "a1",
		});

		await renderPage();

		await expect
			.element(testPage.getByRole("link", { name: "Today", exact: true }))
			.toBeInTheDocument();
		await openMore();
		await expect
			.element(testPage.getByTestId("fetch-button"))
			.toHaveAccessibleName("Fetch again");
		await expect
			.element(testPage.getByTestId("summarize-button"))
			.toHaveAccessibleName("Summarize");
		await expect
			.element(testPage.getByRole("link", { name: /open original/i }))
			.toBeInTheDocument();
	});

	it("renders read-aloud control when summary is complete and calls createSummarySpeech", async () => {
		summarizerOverride = {
			summary: "Read aloud summary text.",
			isSummarizing: false,
			summaryError: null,
			buttonState: "success",
		};
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Article body</p>",
			article_id: "a1",
		});

		const { unmount } = await renderPage();

		const speechBtn = testPage.getByTestId("summary-speech-button");
		await expect.element(speechBtn).toBeInTheDocument();
		await speechBtn.click();
		expect(mockSpeechPlay).toHaveBeenCalledWith("Read aloud summary text.");

		await unmount();
		expect(mockSpeechStop).toHaveBeenCalled();
	});
});

describe("Article page masthead", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(goto).mockImplementation(async () => {});
		summarizerOverride = {};
		currentArticleId = "test-123";
		currentPageURL = new URL(DEFAULT_PAGE_URL);
		mockGetFeedContent.mockReturnValue(new Promise(() => {}));
	});

	it("uses the ?title= handoff when the calling surface supplied one", async () => {
		await renderPage();

		await expect
			.element(testPage.getByRole("heading", { level: 1 }))
			.toHaveTextContent("Test Article");
	});

	it("resolves the title from the article id when no ?title= is passed", async () => {
		// The summary-ready notification navigates to /articles/<id> with no
		// query string at all, so the stored title is the only headline
		// available. Deriving one from the URL host shipped Guardian features
		// titled "www.theguardian.com".
		currentPageURL = new URL("http://localhost/articles/test-123");
		mockGetArticleSourceURL.mockResolvedValue({
			url: "https://www.theguardian.com/lifeandstyle/toy-store",
			title: "Working at a toy store was my teen feminist awakening",
		});

		await renderPage();

		await expect
			.element(testPage.getByRole("heading", { level: 1 }))
			.toHaveTextContent(
				"Working at a toy store was my teen feminist awakening",
			);
	});

	it("resolves the title when the caller passed a url but no title", async () => {
		// A Knowledge Home card whose projection row has a blank title omits
		// the ?title= parameter while still passing ?url=. Resolution has to be
		// driven by the missing title, not by the missing URL.
		currentPageURL = new URL(
			"http://localhost/articles/test-123?url=https%3A%2F%2Fwww.theguardian.com%2Flifeandstyle%2Ftoy-store",
		);
		mockGetArticleSourceURL.mockResolvedValue({
			url: "https://www.theguardian.com/lifeandstyle/toy-store",
			title: "Working at a toy store was my teen feminist awakening",
		});

		await renderPage();

		await expect
			.element(testPage.getByRole("heading", { level: 1 }))
			.toHaveTextContent(
				"Working at a toy store was my teen feminist awakening",
			);
	});

	it("falls back to a neutral label, never the host, when no title exists", async () => {
		currentPageURL = new URL("http://localhost/articles/test-123");
		mockGetArticleSourceURL.mockResolvedValue({
			url: "https://www.theguardian.com/lifeandstyle/toy-store",
			title: "",
		});

		await renderPage();

		const heading = testPage.getByRole("heading", { level: 1 });
		await expect.element(heading).toBeInTheDocument();
		await expect.element(heading).not.toMatchTextContent("www.theguardian.com");
	});
});

describe("Article page content states", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(goto).mockImplementation(async () => {});
		summarizerOverride = {};
		currentArticleId = "test-123";
		currentPageURL = new URL(DEFAULT_PAGE_URL);
	});

	it("treats an empty body as a state instead of re-firing the effect forever", async () => {
		// ADR-000581: `articleContent = response.content || null` left BOTH
		// articleContent and contentError null on an empty body, so the
		// auto-fetch $effect's guard passed again the moment isFetching
		// cleared. That is the infinite loop that ADR closed on the desktop
		// modal — it was still open here.
		mockGetFeedContent.mockResolvedValue({ content: "", article_id: "" });

		await renderPage();

		await expect
			.element(testPage.getByTestId("article-content-failed"))
			.toBeInTheDocument();
		await new Promise((r) => setTimeout(r, 600));
		expect(mockGetFeedContent).toHaveBeenCalledTimes(1);
	});

	it("says what it is doing while the body is in flight", async () => {
		mockGetFeedContent.mockReturnValue(new Promise(() => {}));

		await renderPage();

		await expect
			.element(testPage.getByTestId("article-content-pending"))
			.toMatchTextContent("Fetching the full article");
		await expect
			.element(testPage.getByTestId("article-content-failed"))
			.not.toBeInTheDocument();
	});

	it("offers both remedies, and never the upstream prose, when it is terminal", async () => {
		mockGetFeedContent.mockRejectedValue(connectError(Code.Unavailable));

		await renderPage();

		const failed = testPage.getByTestId("article-content-failed");
		await expect
			.element(failed)
			.toMatchTextContent(
				"Could not load the full text. The source is temporarily unavailable.",
			);
		// ADR-000959 §6: the backend's prose must not reach the reader.
		await expect.element(failed).not.toMatchTextContent("circuit breaker");
		await expect
			.element(testPage.getByTestId("read-original-link"))
			.toHaveAttribute("href", "https://example.com/article");
		await expect
			.element(testPage.getByTestId("retry-content"))
			.toBeInTheDocument();
	});

	it("retries an unstamped ResourceExhausted exactly once, announcing the wait", async () => {
		mockGetFeedContent
			.mockRejectedValueOnce(
				connectError(Code.ResourceExhausted, { "Retry-After": "0" }),
			)
			.mockResolvedValue({
				content: "<p>Arrived on the second attempt.</p>",
				article_id: "a1",
			});

		await renderPage();

		await expect
			.element(testPage.getByTestId("article-content-pending"))
			.toMatchTextContent("Retrying");
		await expect
			.element(testPage.getByText("Arrived on the second attempt."))
			.toBeInTheDocument();
		expect(mockGetFeedContent).toHaveBeenCalledTimes(2);
	});

	it("does NOT retry Code.Unavailable — ADR-000959 rejected exactly that", async () => {
		mockGetFeedContent.mockRejectedValue(
			connectError(Code.Unavailable, { "Retry-After": "0" }),
		);

		await renderPage();

		await expect
			.element(testPage.getByTestId("article-content-failed"))
			.toBeInTheDocument();
		await new Promise((r) => setTimeout(r, 900));
		expect(mockGetFeedContent).toHaveBeenCalledTimes(1);
	});

	it("does NOT retry a ResourceExhausted stamped as the publisher's own 429", async () => {
		mockGetFeedContent.mockRejectedValue(
			connectError(Code.ResourceExhausted, {
				"Retry-After": "0",
				"X-Alt-Failure-Scope": "host",
			}),
		);

		await renderPage();

		await expect
			.element(testPage.getByTestId("article-content-failed"))
			.toBeInTheDocument();
		await new Promise((r) => setTimeout(r, 900));
		expect(mockGetFeedContent).toHaveBeenCalledTimes(1);
	});
});

describe("Article page open tracking", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(goto).mockImplementation(async () => {});
		summarizerOverride = {};
		currentArticleId = "art-a";
		currentPageURL = new URL(
			"http://localhost/articles/art-a?url=https%3A%2F%2Fexample.com%2Fa&title=Article+A",
		);
	});

	it("reloads content and records open once per article visit", async () => {
		mockGetFeedContent.mockImplementation((url: string) =>
			Promise.resolve({
				content:
					url === "https://example.com/b"
						? "<p>Second walked article body.</p>"
						: "<p>First walked article body.</p>",
				article_id: url === "https://example.com/b" ? "art-b" : "art-a",
			}),
		);
		mockGetArticleSourceURL.mockResolvedValue({
			url: "https://example.com/b",
			title: "Article B",
		});
		const { unmount } = await renderPage();

		await expect
			.element(testPage.getByText("First walked article body."))
			.toBeInTheDocument();

		expect(mockTrackHomeActionClient).toHaveBeenCalledTimes(1);
		expect(mockTrackHomeActionClient).toHaveBeenCalledWith(
			"open",
			"article:art-a",
			JSON.stringify({ source: "article_page" }),
		);

		currentArticleId = "art-b";
		currentPageURL = new URL("http://localhost/articles/art-b");

		await expect
			.element(testPage.getByText("Second walked article body."))
			.toBeInTheDocument();

		expect(mockTrackHomeActionClient).toHaveBeenCalledTimes(2);
		expect(mockTrackHomeActionClient).toHaveBeenLastCalledWith(
			"open",
			"article:art-b",
			JSON.stringify({ source: "article_page" }),
		);

		await unmount();
	});
});

describe("Article page reading session recording", () => {
	const READ_PAGE_ID = "01938e82-7c00-7a7b-9b10-000000000101";

	beforeEach(() => {
		vi.clearAllMocks();
		mockRecordReadingEvents.mockResolvedValue({
			accepted: 1,
			duplicates: 0,
			readArticleIds: [],
		});
		vi.mocked(goto).mockImplementation(async () => {});
		summarizerOverride = {};
		currentArticleId = READ_PAGE_ID;
		currentPageURL = new URL(
			`http://localhost/articles/${READ_PAGE_ID}?url=https%3A%2F%2Fexample.com%2Fread-page&title=Read+Page`,
		);
	});

	it("enqueues surface_viewed and records session_ended with route param articleId on unmount", async () => {
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Standalone article page body text.</p>",
			article_id: "different-fetched-id",
		});

		const { unmount } = await renderPage();

		await expect
			.element(testPage.getByText("Standalone article page body text."))
			.toBeInTheDocument();

		expect(mockRecordReadingEvents).not.toHaveBeenCalled();

		await unmount();

		await vi.waitFor(() =>
			expect(mockRecordReadingEvents).toHaveBeenCalledTimes(1),
		);
		const events = mockRecordReadingEvents.mock.calls[0]?.[1] ?? [];
		expect(events.map((e) => e.event?.case)).toContain("surfaceViewed");
		expect(events.map((e) => e.event?.case)).toContain("opened");
		expect(events.map((e) => e.event?.case)).toContain("sessionEnded");
		const opened = events.find((e) => e.event?.case === "opened")?.event?.value;
		expect(opened).toMatchObject({
			articleId: READ_PAGE_ID,
			surface: ReadingSurface.ARTICLE_PAGE,
		});
		const surfaceViewed = events.find((e) => e.event?.case === "surfaceViewed")
			?.event?.value;
		expect(surfaceViewed).toEqual(
			expect.objectContaining({ surface: ReadingSurface.ARTICLE_PAGE }),
		);
		const sessionEnded = events.find((e) => e.event?.case === "sessionEnded")
			?.event?.value;
		expect(sessionEnded).toMatchObject({
			articleId: READ_PAGE_ID,
			surface: ReadingSurface.ARTICLE_PAGE,
		});
		expect(
			(sessionEnded as { bodyLengthChars?: number })?.bodyLengthChars ?? 0,
		).toBeGreaterThan(0);
	});

	it("does not enqueue opened or session_ended when /articles/[id] param is not a UUID", async () => {
		currentArticleId = "not-a-uuid";
		currentPageURL = new URL(
			"http://localhost/articles/not-a-uuid?url=https%3A%2F%2Fexample.com%2Fnon-uuid&title=Non+UUID",
		);
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Non-UUID article page body.</p>",
			article_id: "also-not-a-uuid",
		});

		const { unmount } = await renderPage();

		await expect
			.element(testPage.getByText("Non-UUID article page body."))
			.toBeInTheDocument();

		await unmount();
		await flushReadingEvents();

		const events = mockRecordReadingEvents.mock.calls.flatMap(
			(call) => call[1] ?? [],
		);
		expect(events.map((e) => e.event?.case)).toContain("surfaceViewed");
		expect(events.map((e) => e.event?.case)).not.toContain("opened");
		expect(events.map((e) => e.event?.case)).not.toContain("sessionEnded");
	});

	it("records surface_viewed and opened without session_ended when content fetch fails", async () => {
		mockGetFeedContent.mockRejectedValueOnce(connectError(Code.Unavailable));

		const { unmount } = await renderPage();

		await expect
			.element(testPage.getByTestId("article-content-failed"))
			.toBeInTheDocument();

		await unmount();
		await flushReadingEvents();

		const events = mockRecordReadingEvents.mock.calls.flatMap(
			(call) => call[1] ?? [],
		);
		expect(events.map((e) => e.event?.case)).toContain("surfaceViewed");
		expect(events.map((e) => e.event?.case)).toContain("opened");
		expect(events.map((e) => e.event?.case)).not.toContain("sessionEnded");
	});

	it("toggles Read today / In Read today from the standalone article page action cluster", async () => {
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Standalone queue toggle.</p>",
			article_id: READ_PAGE_ID,
		});
		vi.mocked(queueArticle).mockResolvedValueOnce({
			outcome: QueueArticleOutcome.QUEUED,
			items: [
				{
					articleId: READ_PAGE_ID,
					title: "Read Page",
					url: "https://example.com/read-page",
					sourceName: "example.com",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 3600_000),
				},
			],
			cap: 7,
		});

		await renderPage();

		await expect
			.element(testPage.getByText("Standalone queue toggle."))
			.toBeInTheDocument();

		await openMore();
		const toggleBtn = testPage.getByTestId("read-today-toggle-button");
		await expect.element(toggleBtn).toHaveAccessibleName("Read today");
		await toggleBtn.click();

		await expect
			.element(toggleBtn)
			.toHaveAccessibleName("Remove from Read today");
		expect(queueArticle).toHaveBeenCalledWith(expect.anything(), {
			articleId: READ_PAGE_ID,
			surface: ReadingSurface.ARTICLE_PAGE,
		});
	});

	it("skips auto-summarize when summary_unavailable is true", async () => {
		currentPageURL = new URL(
			"http://localhost/articles/ro-auto?url=https%3A%2F%2Fexample.com%2Fro-auto&title=RO&summarize=true",
		);
		currentArticleId = "ro-auto";
		mockGetFeedContent.mockResolvedValueOnce({
			content: "<p>Reading only auto-summarize body.</p>",
			article_id: "ro-auto",
			summary_unavailable: true,
		});

		await renderPage();

		await expect
			.element(testPage.getByText("Reading only auto-summarize body."))
			.toBeInTheDocument();
		await expect
			.element(testPage.getByTestId("summarize-button"))
			.toBeDisabled();
		await expect
			.element(testPage.getByTestId("summarize-unavailable-note"))
			.toHaveTextContent("This source is for reading only.");
		expect(mockSummarize).not.toHaveBeenCalled();
	});
});

describe("Article page next article", () => {
	const ids = [
		"01938e82-7c00-7a7b-9b10-00000000000a",
		"01938e82-7c00-7a7b-9b10-00000000000b",
		"01938e82-7c00-7a7b-9b10-00000000000c",
	] as const;

	const queued = (articleId: string, index: number) => ({
		articleId,
		title: `Queued ${index + 1}`,
		url: `https://example.com/q${index + 1}`,
		sourceName: "example.com",
		imageUrl: "",
		queuedAt: new Date(),
		expiresAt: new Date(Date.now() + 3600_000),
	});

	const visit = (articleId: string, path: string) => {
		currentArticleId = articleId;
		currentPageURL = new URL(
			`http://localhost/articles/${articleId}?url=https%3A%2F%2Fexample.com%2F${path}&title=${path}`,
		);
	};

	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: ids.map((id, index) => queued(id, index)),
			cap: 7,
			readCountSince: 0,
		});
		mockGetFeedContent.mockResolvedValue({
			content: "<p>Body.</p>",
			article_id: "",
		});
	});

	const next = () => testPage.getByTestId("reader-next-article");

	it("offers the article after this one, not the one before", async () => {
		visit(ids[1], "q2");
		await renderPage();

		await expect.element(next()).toMatchTextContent("Queued 3");
	});

	it("offers nothing after the last article", async () => {
		visit(ids[2], "q3");
		await renderPage();
		await expect
			.element(testPage.getByRole("heading", { level: 1 }))
			.toHaveTextContent("q3");
		await expect.poll(() => readTodayQueue.items.length).toBe(3);

		await expect.element(next()).not.toBeInTheDocument();
	});

	it("starts from the first when this article is not in the queue", async () => {
		visit("01938e82-7c00-7a7b-9b10-00000000000f", "elsewhere");
		await renderPage();

		await expect.element(next()).toMatchTextContent("Queued 1");
	});

	const serve = (listedIds: readonly string[]) =>
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: listedIds.map((id) =>
				queued(id, [...ids, fourth].indexOf(id as (typeof ids)[number])),
			),
			cap: 7,
			readCountSince: 0,
		});
	const fourth = "01938e82-7c00-7a7b-9b10-00000000000e";

	it("still offers what came after an article that left the queue once read", async () => {
		visit(ids[1], "q2");
		await renderPage();
		await expect.element(next()).toMatchTextContent("Queued 3");

		serve([ids[0], ids[2]]);
		await readTodayQueue.refresh();

		await expect.poll(() => readTodayQueue.items.length).toBe(2);
		await expect.element(next()).toMatchTextContent("Queued 3");
		await expect
			.element(testPage.getByRole("banner"))
			.toMatchTextContent("2 of 3");
	});

	it("passes over a remembered article that has left as well", async () => {
		serve([...ids, fourth]);
		visit(ids[1], "q2");
		await renderPage();
		await expect.element(next()).toMatchTextContent("Queued 3");

		serve([ids[0], fourth]);
		await readTodayQueue.refresh();

		await expect.element(next()).toMatchTextContent("Queued 4");
	});

	it("puts the focus on the new title after Read next", async () => {
		visit(ids[1], "q2");
		vi.mocked(goto).mockImplementationOnce(async () => {
			visit(ids[2], "q3");
		});
		await renderPage();

		await next().getByRole("button", { name: "Read next" }).click();

		const title = testPage.getByRole("heading", { level: 1, name: "q3" });
		await expect.element(title).toHaveFocus();
	});

	it("sets the next title large beside a body", async () => {
		visit(ids[1], "q2");
		await renderPage();

		const title = next().getByText("Queued 3");
		await expect.element(title).toHaveClass("t-title");
	});
});

describe("Article page once it has been read to the end", () => {
	it("says Finished in the back row", async () => {
		vi.clearAllMocks();
		currentArticleId = "01938e82-7c00-7a7b-9b10-00000000000d";
		currentPageURL = new URL(
			`http://localhost/articles/${currentArticleId}?url=https%3A%2F%2Fexample.com%2Flong&title=Long`,
		);
		mockGetFeedContent.mockResolvedValue({
			content: "<p>A paragraph.</p>".repeat(100),
			article_id: currentArticleId,
		});
		await testPage.viewport(390, 700);
		await renderPage();
		const banner = testPage.getByRole("banner");
		await expect.element(banner).toMatchTextContent("min");
		expect(banner.element().textContent).not.toContain("Finished");

		testPage
			.getByTestId("article-content-surface")
			.element()
			.querySelector(".reading-end-sentinel")
			?.scrollIntoView({ block: "center" });

		await expect.element(banner).toMatchTextContent(/Finished · \d+ min/);
	});

	it("does not call an article that fits on the screen finished", async () => {
		vi.clearAllMocks();
		currentArticleId = "01938e82-7c00-7a7b-9b10-0000000000aa";
		currentPageURL = new URL(
			`http://localhost/articles/${currentArticleId}?url=https%3A%2F%2Fexample.com%2Fshort&title=Short`,
		);
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [
				{
					articleId: currentArticleId,
					title: "Short",
					url: "https://example.com/short",
					sourceName: "example.com",
					imageUrl: "",
					queuedAt: new Date(),
					expiresAt: new Date(Date.now() + 3600_000),
				},
			],
			cap: 7,
			readCountSince: 0,
		});
		mockGetFeedContent.mockResolvedValue({
			content: "<p>Short.</p>",
			article_id: currentArticleId,
		});
		await testPage.viewport(390, 900);
		await renderPage();
		await readTodayQueue.refresh();

		const banner = testPage.getByRole("banner");
		await expect.element(banner).toMatchTextContent("1 of 1");
		await new Promise((resolve) => setTimeout(resolve, 300));
		expect(banner.element().textContent).not.toContain("Finished");
	});
});
