import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { ReaderOverlayRouteState } from "#lib/reader/types.js";

let currentPageState = $state<{ reader?: ReaderOverlayRouteState }>({});

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
	afterNavigate: vi.fn(),
	beforeNavigate: vi.fn(),
	snapshot: vi.fn(),
	pushState: (
		_url: string | URL,
		state: { reader?: ReaderOverlayRouteState },
	) => {
		currentPageState = state;
	},
	replaceState: (
		_url: string | URL,
		state: { reader?: ReaderOverlayRouteState },
	) => {
		currentPageState = state;
	},
}));

vi.mock("$app/state", () => ({
	page: {
		get state() {
			return currentPageState;
		},
		get url() {
			return new URL("http://localhost/knowledge/takeaways");
		},
		get params() {
			return {};
		},
	},
}));

vi.mock("#lib/connect/reading.js", { spy: true });
vi.mock("#lib/connect/transport-client.js", { spy: true });

import {
	AnnotationStance,
	listTakeaways,
	type TakeawayView,
} from "#lib/connect/reading.js";
import { createClientTransport } from "#lib/connect/transport-client.js";
import { resetReaderOverlaySessions } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import Page from "./+page.svelte";

async function settle(ms = 100) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

function takeaway(
	n: number,
	overrides: Partial<TakeawayView> = {},
): TakeawayView {
	return {
		annotationId: `01938e82-7c00-7a7b-9b20-${String(n).padStart(12, "0")}`,
		articleId: `01938e82-7c00-7a7b-9b10-${String(n).padStart(12, "0")}`,
		stance: AnnotationStance.INSIGHT,
		excerpt: "",
		note: `Note ${n}`,
		createdAt: new Date(2026, 10, 20),
		articleTitle: `Article ${n}`,
		articleUrl: `https://example.com/${n}`,
		themeIds: [],
		hiddenAt: null,
		resolvedAt: null,
		resolutionNote: "",
		...overrides,
	};
}

describe("/knowledge/takeaways page", () => {
	beforeEach(() => {
		resetReaderOverlaySessions();
		currentPageState = {};
		vi.mocked(createClientTransport).mockReturnValue(
			{} as ReturnType<typeof createClientTransport>,
		);
		vi.mocked(listTakeaways).mockReset();
	});

	it("renders the Takeaways title, month headings, and rows with source titles", async () => {
		vi.mocked(listTakeaways).mockResolvedValue({
			items: [takeaway(1), takeaway(2, { createdAt: new Date(2026, 9, 5) })],
			nextPageToken: "",
		});
		await render(Page);
		await settle();

		await expect
			.element(page.getByRole("heading", { level: 1, name: "Takeaways" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("heading", { name: "November 2026" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("heading", { name: "October 2026" }))
			.toBeInTheDocument();
		await expect.element(page.getByText("Article 1")).toBeInTheDocument();
		expect(listTakeaways).toHaveBeenCalledWith(expect.anything(), {
			pageSize: 30,
			pageToken: "",
		});
		expect(
			page.getByRole("button", { name: "Load more" }).elements(),
		).toHaveLength(0);
	});

	it("loads the next page with the page token when Load more is clicked", async () => {
		vi.mocked(listTakeaways)
			.mockResolvedValueOnce({ items: [takeaway(1)], nextPageToken: "tok-2" })
			.mockResolvedValueOnce({ items: [takeaway(2)], nextPageToken: "" });
		await render(Page);
		await settle();

		await page.getByRole("button", { name: "Load more" }).click();
		await settle();

		expect(listTakeaways).toHaveBeenLastCalledWith(expect.anything(), {
			pageSize: 30,
			pageToken: "tok-2",
		});
		await expect.element(page.getByText("Note 1")).toBeInTheDocument();
		await expect.element(page.getByText("Note 2")).toBeInTheDocument();
		expect(
			page.getByRole("button", { name: "Load more" }).elements(),
		).toHaveLength(0);
	});

	it("labels hidden takeaways and shows resolved questions with their note", async () => {
		vi.mocked(listTakeaways).mockResolvedValue({
			items: [
				takeaway(1, { hiddenAt: new Date(2026, 10, 21) }),
				takeaway(2, {
					stance: AnnotationStance.QUESTION,
					resolvedAt: new Date(2026, 10, 22),
					resolutionNote: "Answered by the benchmark",
				}),
			],
			nextPageToken: "",
		});
		await render(Page);
		await settle();

		await expect
			.element(page.getByText("Hidden from revisit"))
			.toBeInTheDocument();
		await expect.element(page.getByText("Resolved")).toBeInTheDocument();
		await expect
			.element(page.getByText("Answered by the benchmark"))
			.toBeInTheDocument();
		const reasons = page.getByTestId("takeaway-reason").elements();
		expect(reasons.map((el) => el.textContent)).toEqual([
			"Hidden from revisit",
			"Resolved",
		]);
		expect(
			reasons[0]?.parentElement?.firstElementChild?.getAttribute("data-testid"),
		).toBe("takeaway-stance");
	});

	it("does not nest a main landmark inside the layout main", async () => {
		await render(Page);
		await settle();
		expect(document.querySelectorAll("main")).toHaveLength(0);
	});

	it("opens the article in the reader overlay with the takeaway index surface", async () => {
		vi.mocked(listTakeaways).mockResolvedValue({
			items: [takeaway(1)],
			nextPageToken: "",
		});
		await render(Page);
		await settle();

		await page.getByRole("button", { name: "Article 1" }).click();

		expect(currentPageState.reader?.surface).toBe(
			ReadingSurface.TAKEAWAY_INDEX,
		);
		expect(currentPageState.reader?.article.url).toBe("https://example.com/1");
		expect(currentPageState.reader?.article.title).toBe("Article 1");
	});

	it("shows a one-sentence empty state", async () => {
		vi.mocked(listTakeaways).mockResolvedValue({
			items: [],
			nextPageToken: "",
		});
		await render(Page);
		await settle();
		await expect
			.element(page.getByTestId("takeaways-empty"))
			.toBeInTheDocument();
	});

	it("shows an error with Retry when the first page fails", async () => {
		vi.mocked(listTakeaways)
			.mockRejectedValueOnce(new Error("boom"))
			.mockResolvedValueOnce({ items: [takeaway(1)], nextPageToken: "" });
		await render(Page);
		await settle();
		await expect
			.element(page.getByTestId("takeaways-error"))
			.toBeInTheDocument();
		await page.getByRole("button", { name: "Retry" }).click();
		await settle();
		await expect.element(page.getByText("Note 1")).toBeInTheDocument();
	});
});
