import { beforeEach, describe, expect, it, vi } from "vitest";
import { page as testPage } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { ReaderOverlayRouteState } from "./types.js";

let currentPageState = $state<{ reader?: ReaderOverlayRouteState }>({});
const setPageState = (
	_url: string | URL,
	state: { reader?: ReaderOverlayRouteState },
) => {
	currentPageState = state;
};

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
	beforeNavigate: vi.fn(),
	pushState: (...args: Parameters<typeof setPageState>) =>
		setPageState(...args),
	replaceState: (...args: Parameters<typeof setPageState>) =>
		setPageState(...args),
}));
vi.mock("$app/state", () => ({
	page: {
		data: {},
		url: new URL("http://localhost/feeds"),
		get state() {
			return currentPageState;
		},
	},
}));
vi.mock("#lib/connect/reading.js", { spy: true });
vi.mock("#lib/connect/transport-client.js", { spy: true });

const mockGetFeedContent = vi.fn();
vi.mock("#lib/api/client/articles.js", async (importOriginal) => ({
	...(await importOriginal<Record<string, unknown>>()),
	getFeedContentOnTheFlyClient: (...args: unknown[]) =>
		mockGetFeedContent(...args),
}));

// The controls' real sizes come from the app stylesheet.
import "../../routes/layout.css";
import {
	getReadTodayQueue,
	listArticleAnnotations,
	recordReadingEvents,
} from "#lib/connect/reading.js";
import { createClientTransport } from "#lib/connect/transport-client.js";
import { ReadingSurface } from "#lib/reading/instrumentation.js";
import Toast from "#lib/ui/Toast.svelte";
import "../../routes/layout.css";
import ArticleReaderOverlay from "./ArticleReaderOverlay.svelte";
import {
	openReaderOverlay,
	resetReaderOverlaySessions,
} from "./reader-overlay.svelte.js";

describe("ArticleReaderOverlay layout", () => {
	beforeEach(() => {
		resetReaderOverlaySessions();
		currentPageState = {};
		vi.mocked(getReadTodayQueue).mockResolvedValue({
			items: [],
			cap: 7,
			readCountSince: 0,
		});
		vi.mocked(listArticleAnnotations).mockResolvedValue([]);
		vi.mocked(recordReadingEvents).mockResolvedValue({
			accepted: 1,
			duplicates: 0,
			readArticleIds: [],
		});
		vi.mocked(createClientTransport).mockReturnValue(
			{} as ReturnType<typeof createClientTransport>,
		);
	});

	it.each([180, 206, 277, 360, 640, 985])(
		"keeps every overlay control on screen when zoom leaves %ipx of width",
		async (width) => {
			await testPage.viewport(width, 600);
			mockGetFeedContent.mockResolvedValue({
				content: "<p>Zoomed bar test.</p>",
				article_id: "art-zoom-2",
			});
			await render(ArticleReaderOverlay);
			openReaderOverlay({
				surface: ReadingSurface.GALLERY,
				items: [1, 2, 3].map((n) => ({
					articleId: `art-zoom-${n}`,
					url: `https://example.com/zoom-${n}`,
					title: `Zoom ${n}`,
				})),
				currentIndex: 1,
				onMarkAsRead: vi.fn(),
			});
			await expect
				.element(testPage.getByText("Zoomed bar test."))
				.toBeInTheDocument();

			const more = testPage.getByRole("button", { name: "More", exact: true });
			await more.click();
			const row = testPage.getByRole("group", { name: "Article actions" });
			const panel = testPage.getByTestId("reader-more-panel");
			const controls = [
				...testPage.getByRole("banner").getByRole("button").elements(),
				...row.getByRole("button").elements(),
				...row.getByRole("link").elements(),
				...panel.getByRole("button").elements(),
			];
			// Back, Previous, Next; Summarize, Translate, Open original, Mark as read, More; two behind it.
			expect(controls).toHaveLength(10);
			for (const control of controls) {
				control.scrollIntoView({ block: "nearest" });
				const {
					left,
					right,
					top,
					bottom,
					width: w,
				} = control.getBoundingClientRect();
				expect(left).toBeGreaterThanOrEqual(0);
				expect(right).toBeLessThanOrEqual(width);
				expect(w).toBeGreaterThanOrEqual(36);
				expect(
					control.contains(
						document.elementFromPoint((left + right) / 2, (top + bottom) / 2),
					),
				).toBe(true);
			}
		},
	);

	it("shows a failure notice on top of the open reader", async () => {
		await testPage.viewport(390, 800);
		mockGetFeedContent.mockResolvedValue({
			content: "<p>Notice test.</p>",
			article_id: "art-notice-1",
		});
		await render(Toast, {
			props: {
				items: [{ id: "t-1", kind: "error", message: "It failed." }],
				onDismiss: vi.fn(),
			},
		});
		await render(ArticleReaderOverlay);
		openReaderOverlay({
			surface: ReadingSurface.GALLERY,
			items: [
				{
					articleId: "art-notice-1",
					url: "https://example.com/notice-1",
					title: "Notice",
				},
			],
			currentIndex: 0,
		});
		await expect.element(testPage.getByText("Notice test.")).toBeVisible();

		const notice = testPage.getByText("It failed.").element();
		const { left, top, width, height } = notice.getBoundingClientRect();
		expect(document.elementFromPoint(left + width / 2, top + height / 2)).toBe(
			notice,
		);
	});
});
