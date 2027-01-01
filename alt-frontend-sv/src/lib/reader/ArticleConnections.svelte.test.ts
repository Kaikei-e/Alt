import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { ReaderOverlayRouteState } from "#lib/reader/types.js";

let currentPageState = $state<{ reader?: ReaderOverlayRouteState }>({});

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
	beforeNavigate: vi.fn(),
	pushState: (
		_url: string | URL,
		state: { reader?: ReaderOverlayRouteState },
	) => {
		currentPageState = state;
	},
	replaceState: vi.fn(),
}));

vi.mock("$app/state", () => ({
	page: {
		get state() {
			return currentPageState;
		},
		get url() {
			return new URL("http://localhost/articles/x");
		},
		get params() {
			return {};
		},
	},
}));

vi.mock("#lib/connect/reading-transport.js", async (importOriginal) => ({
	...(await importOriginal<
		typeof import("#lib/connect/reading-transport.js")
	>()),
	getReadingTransport: () => "mock-transport",
}));

vi.mock("#lib/connect/reading.js", async (importOriginal) => {
	const actual =
		await importOriginal<typeof import("#lib/connect/reading.js")>();
	return {
		...actual,
		listArticleConnections: vi.fn(),
		judgeArticleConnection: vi.fn(),
	};
});

import {
	AnnotationStance,
	type ArticleConnectionItem,
	ConnectionJudgment,
	judgeArticleConnection,
	listArticleConnections,
} from "#lib/connect/reading.js";
import { resetReaderOverlaySessions } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import ArticleConnections from "./ArticleConnections.svelte";

const ORIGIN = "01938e82-7c00-7a7b-9b10-100000000011";
const TARGET_1 = "01938e82-7c00-7a7b-9b10-100000000012";
const TARGET_2 = "01938e82-7c00-7a7b-9b10-100000000013";

async function settle(ms = 60) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

function connection(
	id: string,
	overrides: Partial<ArticleConnectionItem> = {},
): ArticleConnectionItem {
	return {
		targetArticleId: id,
		title: `Earlier read ${id.slice(-2)}`,
		url: `https://example.com/${id.slice(-2)}`,
		readAt: new Date(2026, 10, 3, 12),
		takeaways: [],
		judgment: ConnectionJudgment.UNSPECIFIED,
		...overrides,
	};
}

describe("ArticleConnections", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		resetReaderOverlaySessions();
		currentPageState = {};
	});

	it("renders nothing when the list is empty", async () => {
		vi.mocked(listArticleConnections).mockResolvedValue([]);
		const { container } = await render(ArticleConnections, {
			props: { articleId: ORIGIN },
		});
		await settle();
		expect(listArticleConnections).toHaveBeenCalledWith(
			"mock-transport",
			ORIGIN,
		);
		expect(container.textContent?.trim()).toBe("");
		expect(
			container.querySelector('[data-testid="article-end-connections"]'),
		).toBeNull();
	});

	it("renders nothing when the call fails", async () => {
		vi.mocked(listArticleConnections).mockRejectedValue(new Error("boom"));
		const { container } = await render(ArticleConnections, {
			props: { articleId: ORIGIN },
		});
		await settle();
		expect(container.textContent?.trim()).toBe("");
	});

	it("does not call the API for a non-UUID article id", async () => {
		await render(ArticleConnections, { props: { articleId: "art-1" } });
		await settle();
		expect(listArticleConnections).not.toHaveBeenCalled();
	});

	it("renders at most three rows when the server returns more", async () => {
		vi.mocked(listArticleConnections).mockResolvedValue(
			[0, 1, 2, 3, 4].map((n) =>
				connection(`01938e82-7c00-7a7b-9b10-10000000002${n}`, {
					title: `Read ${n}`,
				}),
			),
		);
		await render(ArticleConnections, { props: { articleId: ORIGIN } });
		await settle();
		expect(page.getByTestId("article-connection-row").elements()).toHaveLength(
			3,
		);
	});

	it("renders title, read date, the past note as yours and a quote as a passage", async () => {
		vi.mocked(listArticleConnections).mockResolvedValue([
			connection(TARGET_1, {
				takeaways: [
					{
						annotationId: "ann-1",
						articleId: TARGET_1,
						stance: AnnotationStance.INSIGHT,
						excerpt: "A long quoted excerpt",
						note: "Arenas beat per-object frees",
						createdAt: new Date(2026, 10, 3),
					},
				],
			}),
			connection(TARGET_2, {
				takeaways: [
					{
						annotationId: "ann-2",
						articleId: TARGET_2,
						stance: AnnotationStance.QUESTION,
						excerpt: "Only a quote here",
						note: "",
						createdAt: new Date(2026, 10, 3),
					},
				],
			}),
		]);
		const { container } = await render(ArticleConnections, {
			props: { articleId: ORIGIN },
		});
		await settle();

		await expect
			.element(page.getByRole("heading", { level: 2, name: "Related reading" }))
			.toBeInTheDocument();
		expect(page.getByTestId("article-connection-row").elements()).toHaveLength(
			2,
		);
		await expect.element(page.getByText("Earlier read 12")).toBeInTheDocument();
		await expect
			.element(page.getByText("read Nov 3").first())
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Arenas beat per-object frees"))
			.toBeInTheDocument();
		expect(container.textContent).not.toContain("A long quoted excerpt");
		await expect
			.element(page.getByText("Only a quote here"))
			.toBeInTheDocument();
		expect(
			container.querySelector('[data-testid="takeaway-stance"]'),
		).toBeNull();
		expect(
			container.querySelector('[data-testid="takeaway-entry"]'),
		).toBeNull();
		await expect
			.element(page.getByTestId("article-connection-row").first())
			.toMatchTextContent(/example\.com · read /);
	});

	it("uses a generated heading id so two instances never collide", async () => {
		vi.mocked(listArticleConnections).mockResolvedValue([connection(TARGET_1)]);
		const { container } = await render(ArticleConnections, {
			props: { articleId: ORIGIN },
		});
		await settle();
		const heading = container.querySelector("h2");
		expect(heading?.id).toBeTruthy();
		expect(heading?.id).not.toBe("article-connections-heading");
		expect(
			container.querySelector("section")?.getAttribute("aria-labelledby"),
		).toBe(heading?.id);
	});

	it("keeps focus on the judgment button while saving and ignores repeat clicks", async () => {
		vi.mocked(listArticleConnections).mockResolvedValue([connection(TARGET_1)]);
		let release: () => void = () => {};
		vi.mocked(judgeArticleConnection).mockImplementation(
			() => new Promise<void>((resolve) => (release = resolve)),
		);
		await render(ArticleConnections, { props: { articleId: ORIGIN } });
		await settle();

		const connected = page.getByRole("button", {
			name: "Connected",
			exact: true,
		});
		const el = connected.element() as HTMLButtonElement;
		el.focus();
		el.click();
		await settle();
		expect(el.getAttribute("aria-disabled")).toBe("true");
		expect(el.disabled).toBe(false);
		expect(document.activeElement).toBe(el);
		el.click();
		expect(judgeArticleConnection).toHaveBeenCalledTimes(1);
		release();
		await settle();
		expect(el.getAttribute("aria-disabled")).toBeNull();
	});

	it("opens the target article in the reader overlay", async () => {
		vi.mocked(listArticleConnections).mockResolvedValue([connection(TARGET_1)]);
		await render(ArticleConnections, { props: { articleId: ORIGIN } });
		await settle();

		await page.getByRole("button", { name: "Earlier read 12" }).click();
		expect(currentPageState.reader?.article.articleId).toBe(TARGET_1);
		expect(currentPageState.reader?.article.url).toBe("https://example.com/12");
		expect(currentPageState.reader?.surface).toBe(ReadingSurface.OTHER);
	});

	it("judges Connected and reflects it with aria-pressed, then allows a correction", async () => {
		vi.mocked(listArticleConnections).mockResolvedValue([connection(TARGET_1)]);
		vi.mocked(judgeArticleConnection).mockResolvedValue(undefined);
		await render(ArticleConnections, { props: { articleId: ORIGIN } });
		await settle();

		const connected = page.getByRole("button", {
			name: "Connected",
			exact: true,
		});
		const notConnected = page.getByRole("button", { name: "Not connected" });
		await expect.element(connected).toHaveAttribute("aria-pressed", "false");

		await connected.click();
		await settle();
		expect(judgeArticleConnection).toHaveBeenLastCalledWith("mock-transport", {
			originArticleId: ORIGIN,
			targetArticleId: TARGET_1,
			judgment: ConnectionJudgment.CONNECTED,
		});
		await expect.element(connected).toHaveAttribute("aria-pressed", "true");
		await expect.element(notConnected).toHaveAttribute("aria-pressed", "false");

		await notConnected.click();
		await settle();
		expect(judgeArticleConnection).toHaveBeenLastCalledWith("mock-transport", {
			originArticleId: ORIGIN,
			targetArticleId: TARGET_1,
			judgment: ConnectionJudgment.NOT_CONNECTED,
		});
		await expect.element(notConnected).toHaveAttribute("aria-pressed", "true");
		await expect.element(connected).toHaveAttribute("aria-pressed", "false");
	});

	it("reflects an existing judgment and keeps the previous state when judging fails", async () => {
		vi.mocked(listArticleConnections).mockResolvedValue([
			connection(TARGET_1, { judgment: ConnectionJudgment.CONNECTED }),
		]);
		vi.mocked(judgeArticleConnection).mockRejectedValue(new Error("boom"));
		await render(ArticleConnections, { props: { articleId: ORIGIN } });
		await settle();

		const connected = page.getByRole("button", {
			name: "Connected",
			exact: true,
		});
		await expect.element(connected).toHaveAttribute("aria-pressed", "true");
		await page.getByRole("button", { name: "Not connected" }).click();
		await settle();
		await expect.element(connected).toHaveAttribute("aria-pressed", "true");
		await expect
			.element(page.getByText("Could not save your answer."))
			.toBeInTheDocument();
	});

	it("loads connections once per article id", async () => {
		vi.mocked(listArticleConnections).mockResolvedValue([connection(TARGET_1)]);
		const view = await render(ArticleConnections, {
			props: { articleId: ORIGIN },
		});
		await settle();
		await view.rerender({ articleId: ORIGIN });
		await settle();
		expect(listArticleConnections).toHaveBeenCalledTimes(1);
	});

	describe("when the reader moves on before a judgment is saved", () => {
		const NEXT_ORIGIN = "01938e82-7c00-7a7b-9b10-100000000021";
		const connected = page.getByRole("button", {
			name: "Connected",
			exact: true,
		});

		async function judgeThenMoveOn() {
			vi.mocked(listArticleConnections).mockImplementation(
				async (_t, origin) => [
					connection(TARGET_1, {
						title: origin === ORIGIN ? "Related A" : "Related B",
					}),
				],
			);
			const answer = Promise.withResolvers<void>();
			vi.mocked(judgeArticleConnection).mockReturnValueOnce(answer.promise);
			const view = await render(ArticleConnections, {
				props: { articleId: ORIGIN },
			});
			await expect.element(page.getByText("Related A")).toBeInTheDocument();
			await connected.click();
			await view.rerender({ articleId: NEXT_ORIGIN });
			await expect.element(page.getByText("Related B")).toBeInTheDocument();
			return answer;
		}

		it("does not show the failure on the next article", async () => {
			const answer = await judgeThenMoveOn();
			answer.reject(new Error("down"));
			await settle();
			await expect.element(page.getByRole("alert")).not.toBeInTheDocument();
		});

		it("does not mark the same target as judged for the next article", async () => {
			const answer = await judgeThenMoveOn();
			answer.resolve();
			await settle();
			await expect.element(connected).toHaveAttribute("aria-pressed", "false");
		});

		it("takes a judgment on the next article without waiting", async () => {
			await judgeThenMoveOn();
			vi.mocked(judgeArticleConnection).mockResolvedValueOnce(undefined);
			await connected.click();
			await expect.element(connected).toHaveAttribute("aria-pressed", "true");
			expect(judgeArticleConnection).toHaveBeenLastCalledWith(
				"mock-transport",
				expect.objectContaining({ originArticleId: NEXT_ORIGIN }),
			);
		});
	});

	it("calls a past question a question", async () => {
		vi.mocked(listArticleConnections).mockResolvedValue([
			connection(TARGET_1, {
				takeaways: [
					{
						annotationId: "ann-q",
						articleId: TARGET_1,
						stance: AnnotationStance.QUESTION,
						excerpt: "",
						note: "Does it hold?",
						createdAt: new Date(2026, 10, 3),
					},
				],
			}),
		]);
		await render(ArticleConnections, { props: { articleId: ORIGIN } });

		await expect
			.element(page.getByTestId("article-connection-note"))
			.toMatchTextContent("Your question");
	});
});
