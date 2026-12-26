import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import {
	AnnotationStance,
	type ArticleAnnotationItem,
} from "#lib/connect/reading.js";

vi.mock("#lib/connect/reading-transport.js", () => ({
	getReadingTransport: () => "mock-transport",
}));

vi.mock("#lib/connect/reading.js", async (importOriginal) => {
	const actual =
		await importOriginal<typeof import("#lib/connect/reading.js")>();
	return {
		...actual,
		listArticleAnnotations: vi.fn(),
		saveArticleAnnotation: vi.fn(),
		deleteArticleAnnotation: vi.fn(),
	};
});

import {
	deleteArticleAnnotation,
	listArticleAnnotations,
	saveArticleAnnotation,
} from "#lib/connect/reading.js";
import ArticleCaptureBar from "./ArticleCaptureBar.svelte";

const ARTICLE_ID = "01938e82-7c00-7a7b-9b10-100000000011";

async function settle(ms = 60) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

describe("ArticleCaptureBar", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(listArticleAnnotations).mockResolvedValue([]);
	});

	it("renders 4 quiet stance pills and opens inline capture on 1-tap, saving takeaway and showing Ask Augur link", async () => {
		const saved: ArticleAnnotationItem = {
			annotationId: "01938e82-7c00-7a7b-9b10-900000000001",
			articleId: ARTICLE_ID,
			stance: AnnotationStance.QUESTION,
			excerpt: "Zero-copy parsing cuts allocations by 40%.",
			note: "Does this hold under backpressure?",
			createdAt: new Date("2026-11-28T05:00:00Z"),
		};
		vi.mocked(saveArticleAnnotation).mockResolvedValueOnce(saved);
		vi.mocked(deleteArticleAnnotation).mockResolvedValueOnce(undefined);

		await render(ArticleCaptureBar, {
			props: {
				articleId: ARTICLE_ID,
				articleTitle: "Zero-Copy Log Ingestion",
			},
		});
		await settle();

		expect(listArticleAnnotations).toHaveBeenCalledWith(
			"mock-transport",
			[ARTICLE_ID],
			20,
		);

		await page.getByRole("button", { name: "Question" }).click();
		await page
			.getByPlaceholder("Optional quote from the article")
			.fill("Zero-copy parsing cuts allocations by 40%.");
		await page
			.getByPlaceholder("What question did this raise?")
			.fill("Does this hold under backpressure?");
		await page.getByRole("button", { name: "Save takeaway" }).click();
		await settle();

		expect(saveArticleAnnotation).toHaveBeenCalledWith("mock-transport", {
			articleId: ARTICLE_ID,
			stance: AnnotationStance.QUESTION,
			excerpt: "Zero-copy parsing cuts allocations by 40%.",
			note: "Does this hold under backpressure?",
		});

		await expect
			.element(page.getByText("Does this hold under backpressure?"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Zero-copy parsing cuts allocations by 40%."))
			.toBeInTheDocument();

		const augurLink = page.getByRole("link", { name: "Ask Augur" });
		await expect.element(augurLink).toBeInTheDocument();
		const href = augurLink.element().getAttribute("href") ?? "";
		expect(href).toContain("/augur?");
		expect(href).toContain(`articleId=${ARTICLE_ID}`);

		// Delete takeaway
		await page.getByRole("button", { name: "Remove takeaway" }).click();
		await settle();
		expect(deleteArticleAnnotation).toHaveBeenCalledWith(
			"mock-transport",
			saved.annotationId,
		);
		await expect
			.element(page.getByText("Does this hold under backpressure?"))
			.not.toBeInTheDocument();
	});

	it("uses a ruled region with an 'Add a takeaway' heading and square stance segments, without a boxed composer", async () => {
		await render(ArticleCaptureBar, {
			props: { articleId: ARTICLE_ID, articleTitle: "T" },
		});
		await settle();

		await expect
			.element(page.getByText("Add a takeaway", { exact: true }))
			.toBeInTheDocument();
		expect(page.getByText("Takeaway", { exact: true }).elements()).toHaveLength(
			0,
		);

		await expect
			.element(page.getByRole("heading", { level: 2, name: "Add a takeaway" }))
			.toBeInTheDocument();

		const bar = page.getByTestId("article-capture-bar").element();
		expect(getComputedStyle(bar).borderTopWidth).toBe("1px");

		const question = page.getByRole("button", { name: "Question" });
		expect(question.element().getAttribute("aria-pressed")).toBe("false");
		const rect = question.element().getBoundingClientRect();
		expect(rect.height).toBeGreaterThanOrEqual(44);
		expect(getComputedStyle(question.element()).borderRadius).toBe("0px");

		await question.click();
		expect(question.element().getAttribute("aria-pressed")).toBe("true");
		expect(getComputedStyle(question.element()).backgroundColor).not.toBe(
			"rgba(0, 0, 0, 0)",
		);

		const composer = page.getByTestId("article-capture-composer").element();
		const quote = composer.querySelector("textarea");
		const noteInput = composer.querySelector("input[type=text]");
		expect(quote?.id).toBeTruthy();
		expect(noteInput?.id).toBeTruthy();
		expect(quote?.id).not.toBe("capture-excerpt");
		expect(noteInput?.id).not.toBe("capture-note");
		const cs = getComputedStyle(composer);
		expect(cs.backgroundColor).toBe("rgba(0, 0, 0, 0)");
		expect(cs.borderTopWidth).toBe("0px");
	});

	it("does not open the composer on its own", async () => {
		await render(ArticleCaptureBar, {
			props: { articleId: ARTICLE_ID, articleTitle: "T" },
		});
		await settle();
		expect(
			page.getByTestId("article-capture-composer").elements(),
		).toHaveLength(0);
	});

	it("renders nothing when articleId is not a valid UUID", async () => {
		const { container } = await render(ArticleCaptureBar, {
			props: {
				articleId: "not-a-uuid",
				articleTitle: "Test",
			},
		});
		await settle();

		expect(listArticleAnnotations).not.toHaveBeenCalled();
		expect(
			container.querySelector('[data-testid="article-capture-bar"]'),
		).toBeNull();
	});

	it("gives an unsaved takeaway back when its article opens again, and no other", async () => {
		const first = await render(ArticleCaptureBar, {
			props: { articleId: ARTICLE_ID },
		});
		const note = page.getByPlaceholder("What question did this raise?");
		await page.getByRole("button", { name: "Question" }).click();
		await note.fill("Does this hold under backpressure?");
		await settle();

		await first.rerender({ articleId: "01938e82-7c00-7a7b-9b10-100000000012" });
		await expect.element(note).not.toBeInTheDocument();
		await first.unmount();
		await render(ArticleCaptureBar, { props: { articleId: ARTICLE_ID } });

		await expect
			.element(note)
			.toHaveValue("Does this hold under backpressure?");
	});

	const OTHER_ARTICLE = "01938e82-7c00-7a7b-9b10-100000000012";
	const noteField = () =>
		page.getByPlaceholder("What question did this raise?");
	const quoteField = () =>
		page.getByPlaceholder("Optional quote from the article");

	it("shows the next article an empty form, and gives the first one its takeaway back", async () => {
		const view = await render(ArticleCaptureBar, {
			props: { articleId: ARTICLE_ID },
		});
		await page.getByRole("button", { name: "Question" }).click();
		await quoteField().fill("Allocations fall by 40%.");
		await noteField().fill("Does this hold under backpressure?");

		await view.rerender({ articleId: OTHER_ARTICLE });
		await expect.element(noteField()).not.toBeInTheDocument();
		await page.getByRole("button", { name: "Question" }).click();
		await expect.element(quoteField()).toHaveValue("");
		await expect.element(noteField()).toHaveValue("");

		await view.rerender({ articleId: ARTICLE_ID });
		await expect.element(quoteField()).toHaveValue("Allocations fall by 40%.");
		await expect
			.element(noteField())
			.toHaveValue("Does this hold under backpressure?");
	});

	it("leaves the note of the article on the screen alone when the one before it is saved late", async () => {
		let saved: (item: ArticleAnnotationItem) => void = () => {};
		vi.mocked(saveArticleAnnotation).mockReturnValueOnce(
			new Promise((resolve) => {
				saved = resolve;
			}),
		);
		const view = await render(ArticleCaptureBar, {
			props: { articleId: ARTICLE_ID },
		});
		await page.getByRole("button", { name: "Question" }).click();
		await noteField().fill("Does this hold under backpressure?");
		await page.getByRole("button", { name: "Save takeaway" }).click();

		await view.rerender({ articleId: OTHER_ARTICLE });
		await page.getByRole("button", { name: "Question" }).click();
		await noteField().fill("Who pays for the copy?");
		saved({
			annotationId: "01938e82-7c00-7a7b-9b10-900000000002",
			articleId: ARTICLE_ID,
			stance: AnnotationStance.QUESTION,
			excerpt: "",
			note: "Does this hold under backpressure?",
			createdAt: new Date("2026-11-28T05:00:00Z"),
		});
		await settle();

		await expect.element(noteField()).toHaveValue("Who pays for the copy?");
		await expect
			.element(page.getByText("Does this hold under backpressure?"))
			.not.toBeInTheDocument();

		await view.rerender({ articleId: ARTICLE_ID });
		await settle();
		await expect.element(noteField()).not.toBeInTheDocument();
	});

	it("still moves on to the next article when the browser has no room for the text", async () => {
		const full = vi
			.spyOn(Storage.prototype, "setItem")
			.mockImplementation(() => {
				throw new DOMException("No room", "QuotaExceededError");
			});
		try {
			const view = await render(ArticleCaptureBar, {
				props: { articleId: ARTICLE_ID },
			});
			await page.getByRole("button", { name: "Question" }).click();
			await noteField().fill("Does this hold under backpressure?");
			await settle();
			await expect
				.element(noteField())
				.toHaveValue("Does this hold under backpressure?");

			await view.rerender({ articleId: OTHER_ARTICLE });
			await settle();
			await expect.element(noteField()).not.toBeInTheDocument();
		} finally {
			full.mockRestore();
		}
	});
});
