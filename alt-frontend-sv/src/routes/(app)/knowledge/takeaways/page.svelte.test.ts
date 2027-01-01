import {
	beforeEach,
	describe,
	expect,
	it,
	type MockInstance,
	vi,
} from "vitest";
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
		get data() {
			return {};
		},
	},
}));

vi.mock("#lib/connect/reading.js", { spy: true });
vi.mock("#lib/connect/transport-client.js", { spy: true });

import {
	AnnotationStance,
	hideTakeawayFromRevisit,
	listRevisitTakeaways,
	listTakeaways,
	resolveTakeawayQuestion,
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
	let clockSpy: MockInstance<() => number> | undefined;

	beforeEach(() => {
		clockSpy?.mockRestore();
		resetReaderOverlaySessions();
		currentPageState = {};
		vi.mocked(createClientTransport).mockReturnValue(
			{} as ReturnType<typeof createClientTransport>,
		);
		vi.mocked(listTakeaways).mockReset();
		vi.mocked(listRevisitTakeaways).mockReset().mockResolvedValue({
			items: [],
			selectorVersion: 1,
			totalCount: 23,
			totalCountCapped: false,
		});
		vi.mocked(hideTakeawayFromRevisit).mockReset().mockResolvedValue();
		vi.mocked(resolveTakeawayQuestion).mockReset().mockResolvedValue();
		sessionStorage.clear();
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
		await expect
			.element(page.getByText("Answered by the benchmark"))
			.toBeInTheDocument();
		const reasons = page.getByTestId("takeaway-reason").elements();
		expect(reasons.map((el) => el.textContent)).toEqual([
			"Hidden from revisit",
			"resolved Nov 22, 2026",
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

		await page.getByRole("button", { name: "Article 1", exact: true }).click();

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

	it("leads back to Themes and counts every takeaway beside the link", async () => {
		vi.mocked(listTakeaways).mockResolvedValue({
			items: [takeaway(1)],
			nextPageToken: "",
		});
		await render(Page);

		await expect
			.element(page.getByRole("link", { name: "Themes" }))
			.toHaveAttribute("href", "/knowledge");
		await expect.element(page.getByText("23 takeaways")).toBeInTheDocument();
	});

	it("narrows the loaded takeaways to one kind", async () => {
		vi.mocked(listTakeaways).mockResolvedValue({
			items: [takeaway(1), takeaway(2, { stance: AnnotationStance.QUESTION })],
			nextPageToken: "tok-2",
		});
		await render(Page);

		await page.getByRole("button", { name: "Question", exact: true }).click();
		await expect.element(page.getByText("Note 2")).toBeInTheDocument();
		await expect.element(page.getByText("Note 1")).not.toBeInTheDocument();

		await page.getByRole("button", { name: "Surprise", exact: true }).click();
		await expect
			.element(page.getByText("No Surprise takeaways loaded so far."))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("button", { name: "Load more" }))
			.toBeInTheDocument();
		await page.getByRole("button", { name: "All", exact: true }).click();
		await expect.element(page.getByText("Note 1")).toBeInTheDocument();
	});

	it("asks Augur about a takeaway in its article and theme", async () => {
		vi.mocked(listTakeaways).mockResolvedValue({
			items: [takeaway(1, { themeIds: ["theme-9"] })],
			nextPageToken: "",
		});
		await render(Page);

		const link = page.getByRole("link", {
			name: 'Ask Augur about "Article 1"',
		});
		await expect.element(link).toBeInTheDocument();
		const href = new URL(
			link.element().getAttribute("href") ?? "",
			"http://localhost",
		);
		expect(href.pathname).toBe("/augur");
		expect(href.searchParams.get("q")).toBe("Note 1");
		expect(href.searchParams.get("articleId")).toBe(takeaway(1).articleId);
		expect(href.searchParams.get("themeId")).toBe("theme-9");
	});

	it("hides a takeaway from revisit, keeps its row and the focus in it", async () => {
		vi.mocked(listTakeaways).mockResolvedValue({
			items: [takeaway(1)],
			nextPageToken: "",
		});
		await render(Page);

		await page
			.getByRole("button", { name: 'Hide "Article 1" from revisit' })
			.click();

		await expect
			.element(page.getByTestId("takeaway-reason"))
			.toHaveTextContent("Hidden from revisit");
		expect(hideTakeawayFromRevisit).toHaveBeenCalledWith(
			expect.anything(),
			takeaway(1).annotationId,
		);
		await expect
			.element(page.getByRole("button", { name: /^Hide / }))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByRole("button", { name: "Article 1", exact: true }))
			.toHaveFocus();
	});

	it("says so beside the row when hiding fails", async () => {
		vi.mocked(listTakeaways).mockResolvedValue({
			items: [takeaway(1)],
			nextPageToken: "",
		});
		vi.mocked(hideTakeawayFromRevisit).mockRejectedValue(new Error("boom"));
		await render(Page);

		await page.getByRole("button", { name: /^Hide / }).click();

		await expect
			.element(page.getByRole("alert"))
			.toHaveTextContent("Could not hide this takeaway.");
		await expect
			.element(page.getByRole("button", { name: /^Hide / }))
			.toBeInTheDocument();
	});

	it("resolves a question with a note and shows the note in the row", async () => {
		vi.mocked(listTakeaways).mockResolvedValue({
			items: [takeaway(1, { stance: AnnotationStance.QUESTION })],
			nextPageToken: "",
		});
		await render(Page);

		await page.getByRole("button", { name: 'Resolve "Article 1"' }).click();
		const field = page.getByRole("textbox", { name: "Resolution note" });
		await expect.element(field).toHaveFocus();
		await field.fill("The benchmark answered it");
		await page.getByRole("button", { name: "Save" }).click();

		await expect
			.element(page.getByTestId("takeaway-resolution"))
			.toHaveTextContent("The benchmark answered it");
		expect(resolveTakeawayQuestion).toHaveBeenCalledWith(
			expect.anything(),
			takeaway(1).annotationId,
			"The benchmark answered it",
		);
		await expect
			.element(page.getByRole("button", { name: /^Resolve / }))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByRole("button", { name: "Article 1", exact: true }))
			.toHaveFocus();
	});

	it("puts the focus on the first added row when the last page takes Load more away", async () => {
		vi.mocked(listTakeaways)
			.mockResolvedValueOnce({ items: [takeaway(1)], nextPageToken: "tok-2" })
			.mockResolvedValueOnce({ items: [takeaway(2)], nextPageToken: "" });
		await render(Page);

		await page.getByRole("button", { name: "Load more" }).click();

		await expect
			.element(page.getByRole("button", { name: "Article 2", exact: true }))
			.toHaveFocus();
	});

	const question = (n: number) =>
		takeaway(n, { stance: AnnotationStance.QUESTION });
	const resolveRow = (n: number) =>
		page.getByRole("button", { name: `Resolve "Article ${n}"` });
	const hideRow = (n: number) =>
		page.getByRole("button", { name: `Hide "Article ${n}" from revisit` });
	const note = () => page.getByRole("textbox", { name: "Resolution note" });

	// The hold lasts 500ms of real time, which a loaded machine can spend between two clicks.
	const stopClock = () => {
		clockSpy = vi.spyOn(performance, "now").mockReturnValue(1e6);
		return clockSpy;
	};

	async function renderRows(...items: TakeawayView[]) {
		vi.mocked(listTakeaways).mockResolvedValue({ items, nextPageToken: "" });
		await render(Page);
	}

	it("holds Hide for a moment after Cancel pulls the next row up", async () => {
		await renderRows(question(1), takeaway(2));

		await resolveRow(1).click();
		const clock = stopClock();
		await page.getByRole("button", { name: "Cancel" }).click();
		await hideRow(2).click();

		expect(hideTakeawayFromRevisit).not.toHaveBeenCalled();
		clock.mockReturnValue(1e6 + 600);
		await hideRow(2).click();
		expect(hideTakeawayFromRevisit).toHaveBeenCalledTimes(1);
	});

	it("does not resolve from a Save that moved up when another row's form closed", async () => {
		await renderRows(question(1), question(2));

		await resolveRow(1).click();
		const clock = stopClock();
		await resolveRow(2).click();
		await page.getByRole("button", { name: "Save" }).click();

		expect(resolveTakeawayQuestion).not.toHaveBeenCalled();
		clock.mockReturnValue(1e6 + 600);
		await page.getByRole("button", { name: "Save" }).click();
		expect(resolveTakeawayQuestion).toHaveBeenCalledTimes(1);
	});

	it("keeps the note when Resolve is pressed again on the open row", async () => {
		await renderRows(question(1));

		await resolveRow(1).click();
		await note().fill("Half written");
		await resolveRow(1).click();

		await expect.element(note()).toHaveValue("Half written");
		await expect.element(note()).toHaveFocus();
	});

	for (const [name, second, focused] of [
		["the first added row of that kind", question(4), "Article 4"],
		["the last row of that kind when none was added", takeaway(4), "Article 1"],
	] as const) {
		it(`stays in place under a filter: focus goes to ${name}`, async () => {
			vi.mocked(listTakeaways)
				.mockResolvedValueOnce({ items: [question(1)], nextPageToken: "tok-2" })
				.mockResolvedValueOnce({
					items: [takeaway(3), second],
					nextPageToken: "",
				});
			await render(Page);

			await page.getByRole("button", { name: "Question", exact: true }).click();
			await page.getByRole("button", { name: "Load more" }).click();

			await expect
				.element(page.getByRole("button", { name: focused, exact: true }))
				.toHaveFocus();
		});
	}
});
