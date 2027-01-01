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
		listTakeaways: vi.fn(),
		resolveTakeawayQuestion: vi.fn(),
	};
});

import {
	deleteArticleAnnotation,
	listArticleAnnotations,
	listTakeaways,
	resolveTakeawayQuestion,
	saveArticleAnnotation,
} from "#lib/connect/reading.js";
import "../../routes/layout.css";
import ArticleCaptureBar from "./ArticleCaptureBar.svelte";

const ARTICLE_ID = "01938e82-7c00-7a7b-9b10-100000000011";

async function settle(ms = 60) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

type Listing = Awaited<ReturnType<typeof listTakeaways>>;

const listed = (
	annotationId: string,
	extra: Partial<Listing["items"][number]> = {},
) =>
	({
		annotationId,
		createdAt: new Date(new Date().getFullYear(), 0, 1, 12),
		resolvedAt: null,
		...extra,
	}) as Listing["items"][number];

const listing = (
	items: Listing["items"] = [],
	nextPageToken = "",
): Listing => ({ items, nextPageToken });

describe("ArticleCaptureBar", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(listArticleAnnotations).mockResolvedValue([]);
		vi.mocked(listTakeaways).mockResolvedValue(listing());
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
		await page.getByRole("button", { name: "Add a quote" }).click();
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
			clientEventId: expect.any(String),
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

		await page.getByRole("button", { name: "Add a quote" }).click();
		await expect
			.element(page.getByRole("button", { name: "Use selection as quote" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("textbox", { name: "Your note" }))
			.toBeInTheDocument();
		// The reader's own choice is marked in their colour.
		await expect
			.poll(() => getComputedStyle(question.element()).backgroundColor)
			.toBe("rgb(29, 79, 145)");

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
		await page.getByRole("button", { name: "Add a quote" }).click();
		await quoteField().fill("Allocations fall by 40%.");
		await noteField().fill("Does this hold under backpressure?");

		await view.rerender({ articleId: OTHER_ARTICLE });
		await expect.element(noteField()).not.toBeInTheDocument();
		await page.getByRole("button", { name: "Question" }).click();
		await page.getByRole("button", { name: "Add a quote" }).click();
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

	describe("when the answer belongs to another moment or another article", () => {
		let articleCount = 0;
		const newArticleId = () =>
			`01938e82-7c00-7a7b-9b10-2${String(++articleCount).padStart(11, "0")}`;
		const takeaway = (
			articleId: string,
			note: string,
			annotationId: string = crypto.randomUUID(),
		): ArticleAnnotationItem => ({
			annotationId,
			articleId,
			stance: AnnotationStance.QUESTION,
			excerpt: "",
			note,
			createdAt: new Date("2026-11-28T05:00:00Z"),
		});
		const show = (articleId: string) =>
			render(ArticleCaptureBar, { props: { articleId } });
		const write = async (note: string) => {
			const question = page.getByRole("button", { name: "Question" });
			if (question.element().getAttribute("aria-pressed") !== "true") {
				await question.click();
			}
			await noteField().fill(note);
		};
		const saveButton = page.getByRole("button", { name: "Save takeaway" });
		const removeButtons = page.getByRole("button", { name: "Remove takeaway" });
		const rows = () =>
			page
				.getByTestId("takeaway-entry")
				.elements()
				.map((row) => row.textContent ?? "");
		const sentIds = () =>
			vi
				.mocked(saveArticleAnnotation)
				.mock.calls.map(([, params]) => params.clientEventId);

		it("keeps a saved takeaway while the list has not caught up, and shows it once after", async () => {
			const articleId = newArticleId();
			const saved = takeaway(articleId, "Kept through the lag");
			vi.mocked(saveArticleAnnotation).mockResolvedValueOnce(saved);
			const view = await show(articleId);
			await write(saved.note);
			await saveButton.click();
			await vi.waitFor(() => expect(rows()).toHaveLength(1));

			await view.rerender({ articleId: newArticleId() });
			await view.rerender({ articleId });
			await settle();
			expect(rows()).toHaveLength(1);
			expect(rows()[0]).toContain(saved.note);

			vi.mocked(listArticleAnnotations).mockResolvedValue([saved]);
			await view.rerender({ articleId: newArticleId() });
			await view.rerender({ articleId });
			await settle();
			expect(rows()).toHaveLength(1);
		});

		it("does not bring a removed takeaway back while the list has not caught up", async () => {
			const articleId = newArticleId();
			vi.mocked(listArticleAnnotations).mockImplementation(async (_t, ids) =>
				ids?.[0] === articleId
					? [takeaway(articleId, "Going away", "ann-going-away")]
					: [],
			);
			vi.mocked(deleteArticleAnnotation).mockResolvedValue(undefined);
			const view = await show(articleId);
			await removeButtons.click();
			await vi.waitFor(() => expect(rows()).toHaveLength(0));

			await view.rerender({ articleId: newArticleId() });
			await view.rerender({ articleId });
			await settle();

			expect(rows()).toHaveLength(0);
		});

		it("retries the same takeaway under the same event id, and a changed one under a new id", async () => {
			const articleId = newArticleId();
			vi.mocked(saveArticleAnnotation)
				.mockRejectedValueOnce(new Error("answer lost"))
				.mockRejectedValueOnce(new Error("answer lost"))
				.mockResolvedValueOnce(takeaway(articleId, "Second thought"));
			await show(articleId);

			await write("First thought");
			await saveButton.click();
			await expect
				.element(page.getByTestId("article-capture-error"))
				.toBeInTheDocument();
			await saveButton.click();
			await vi.waitFor(() => expect(sentIds()).toHaveLength(2));
			await expect.element(saveButton).toBeEnabled();
			await write("Second thought");
			await saveButton.click();
			await vi.waitFor(() => expect(sentIds()).toHaveLength(3));

			const [first, retry, changed] = sentIds();
			expect(first).toBeTruthy();
			expect(retry).toBe(first);
			expect(changed).toBeTruthy();
			expect(changed).not.toBe(first);
		});

		it("takes no more text into the note while it is being saved", async () => {
			const articleId = newArticleId();
			const answer = Promise.withResolvers<ArticleAnnotationItem>();
			vi.mocked(saveArticleAnnotation).mockReturnValueOnce(answer.promise);
			await show(articleId);
			await write("Written before the press");
			await page.getByRole("button", { name: "Add a quote" }).click();
			await expect.element(noteField()).not.toHaveAttribute("readonly");
			await saveButton.click();

			await expect.element(noteField()).toHaveAttribute("readonly");
			await expect.element(quoteField()).toHaveAttribute("readonly");
			answer.resolve(takeaway(articleId, "Written before the press"));
			await expect.element(noteField()).not.toBeInTheDocument();
		});

		it("shows a failed save on the article it was for, and on no other", async () => {
			const articleId = newArticleId();
			const answer = Promise.withResolvers<ArticleAnnotationItem>();
			vi.mocked(saveArticleAnnotation).mockReturnValueOnce(answer.promise);
			const view = await show(articleId);
			await write("Did not make it");
			await saveButton.click();

			await view.rerender({ articleId: newArticleId() });
			answer.reject(new Error("down"));
			await settle();
			const error = page.getByTestId("article-capture-error");
			await expect.element(error).not.toBeInTheDocument();
			await write("The next article can still be saved");
			await expect.element(saveButton).toBeEnabled();

			await view.rerender({ articleId });
			await expect.element(error).toBeInTheDocument();
			await expect.element(noteField()).toHaveValue("Did not make it");
		});

		it("does not show a failed removal on the next article", async () => {
			const articleId = newArticleId();
			vi.mocked(listArticleAnnotations).mockImplementation(async (_t, ids) =>
				ids?.[0] === articleId ? [takeaway(articleId, "Stays")] : [],
			);
			const answer = Promise.withResolvers<void>();
			vi.mocked(deleteArticleAnnotation).mockReturnValueOnce(answer.promise);
			const view = await show(articleId);
			await removeButtons.click();

			await view.rerender({ articleId: newArticleId() });
			answer.reject(new Error("down"));
			await settle();

			await expect
				.element(page.getByTestId("article-capture-error"))
				.not.toBeInTheDocument();
		});

		it("drops the previous article's takeaways before the next list arrives", async () => {
			const articleId = newArticleId();
			vi.mocked(listArticleAnnotations).mockResolvedValueOnce([
				takeaway(articleId, "Belongs to the first article"),
			]);
			const view = await show(articleId);
			await vi.waitFor(() => expect(rows()).toHaveLength(1));

			vi.mocked(listArticleAnnotations).mockReturnValueOnce(
				new Promise(() => {}),
			);
			await view.rerender({ articleId: newArticleId() });
			await settle();

			expect(rows()).toHaveLength(0);
		});

		it("removes one takeaway on a double press, and the next one on a later press", async () => {
			const articleId = newArticleId();
			vi.mocked(listArticleAnnotations).mockResolvedValue([
				takeaway(articleId, "First", "ann-first"),
				takeaway(articleId, "Second", "ann-second"),
			]);
			const answer = Promise.withResolvers<void>();
			vi.mocked(deleteArticleAnnotation)
				.mockReturnValueOnce(answer.promise)
				.mockResolvedValue(undefined);
			const removedIds = () =>
				vi.mocked(deleteArticleAnnotation).mock.calls.map(([, id]) => id);
			await show(articleId);
			await vi.waitFor(() => expect(rows()).toHaveLength(2));
			const topRemove = () => removeButtons.first().element() as HTMLElement;

			topRemove().click();
			topRemove().click();
			answer.resolve();
			await vi.waitFor(() => expect(rows()).toHaveLength(1));
			topRemove().click();
			await settle();
			expect(removedIds()).toEqual(["ann-first"]);

			await settle(600);
			topRemove().click();
			await vi.waitFor(() => expect(rows()).toHaveLength(0));
			expect(removedIds()).toEqual(["ann-first", "ann-second"]);
		});

		it("says when takeaways could not be loaded, and loads them on Retry", async () => {
			const articleId = newArticleId();
			vi.mocked(listArticleAnnotations)
				.mockRejectedValueOnce(new Error("down"))
				.mockResolvedValueOnce([takeaway(articleId, "Was there all along")]);
			await show(articleId);

			const failure = page.getByText("Could not load takeaways.");
			await expect.element(failure).toBeInTheDocument();
			await page.getByRole("button", { name: "Retry" }).click();

			await vi.waitFor(() => expect(rows()).toHaveLength(1));
			await expect.element(failure).not.toBeInTheDocument();
		});
	});

	it("saves with a quiet button beside the article and a secondary one after it", async () => {
		const view = await render(ArticleCaptureBar, {
			props: { articleId: ARTICLE_ID },
		});
		await page.getByRole("button", { name: "Question" }).click();
		const save = page.getByRole("button", { name: "Save takeaway" });
		await expect.element(save).toHaveClass("a-btn--secondary");

		await view.rerender({ articleId: ARTICLE_ID, quiet: true });
		await expect.element(save).toHaveClass("a-btn--quiet");
	});

	describe("what the reader asked before", () => {
		let count = 0;
		const question = (articleId: string, annotationId: string) => ({
			annotationId,
			articleId,
			stance: AnnotationStance.QUESTION,
			excerpt: "",
			note: "Why both limits?",
			createdAt: new Date(new Date().getFullYear(), 0, 1, 12),
		});
		const ids = () => {
			const n = ++count;
			return {
				articleId: `01938e82-7c00-7a7b-9b10-3${String(n).padStart(11, "0")}`,
				annotationId: `question-${n}`,
			};
		};
		const nextYear = new Date(new Date().getFullYear() + 1, 0, 1);
		const resolve = page.getByRole("button", { name: "Resolve", exact: true });
		const shown = () => resolve.elements().length;

		/** Renders one saved question; `pages` answers the listing in order. */
		const show = async (
			pages: (annotationId: string) => (Listing | Error)[],
		) => {
			const { articleId, annotationId } = ids();
			vi.mocked(listArticleAnnotations).mockResolvedValue([
				question(articleId, annotationId),
			]);
			const answers = pages(annotationId);
			let call = 0;
			vi.mocked(listTakeaways).mockImplementation(async () => {
				const answer = answers[Math.min(call++, answers.length - 1)];
				if (answer instanceof Error) throw answer;
				return answer ?? listing();
			});
			const screen = await render(ArticleCaptureBar, { props: { articleId } });
			await expect
				.element(page.getByTestId("takeaway-stance"))
				.toHaveTextContent("Your question, Jan 1");
			await settle();
			return { articleId, annotationId, screen };
		};

		const open = async () => {
			const shownQuestion = await show((id) => [listing([listed(id)])]);
			await expect.element(resolve).toBeInTheDocument();
			return shownQuestion;
		};

		it("comes before the form for a new one", async () => {
			await open();
			const saved = page.getByTestId("article-takeaway-list").element();
			const form = page
				.getByRole("group", { name: "Capture stance" })
				.element();

			expect(
				saved.compareDocumentPosition(form) & Node.DOCUMENT_POSITION_FOLLOWING,
			).toBeTruthy();
		});

		describe("when a closing form moves the rows under a second tap", () => {
			const press = (name: string, nth = 0) =>
				(
					page.getByRole("button", { name, exact: true }).elements()[
						nth
					] as HTMLElement
				).click();

			/** Two open questions, one under the other. */
			const openTwo = async () => {
				const { articleId, annotationId } = ids();
				const next = `${annotationId}-next`;
				vi.mocked(listArticleAnnotations).mockResolvedValue([
					question(articleId, annotationId),
					question(articleId, next),
				]);
				vi.mocked(listTakeaways).mockResolvedValue(
					listing([listed(annotationId), listed(next)]),
				);
				await render(ArticleCaptureBar, { props: { articleId } });
				await expect.element(resolve.first()).toBeInTheDocument();
				await settle();
			};

			it("does not remove the next one after Cancel", async () => {
				vi.mocked(deleteArticleAnnotation).mockResolvedValue(undefined);
				await openTwo();
				press("Resolve");
				await settle();
				press("Cancel");
				press("Remove takeaway", 1);
				expect(deleteArticleAnnotation).not.toHaveBeenCalled();

				await new Promise((done) => setTimeout(done, 600));
				press("Remove takeaway", 1);
				expect(deleteArticleAnnotation).toHaveBeenCalledOnce();
			});

			it("does not resolve another one with nothing written", async () => {
				await openTwo();
				press("Resolve");
				await settle();
				press("Resolve", 1);
				await settle();
				press("Save");
				expect(resolveTakeawayQuestion).not.toHaveBeenCalled();
			});

			it("keeps the written note when Resolve is pressed again", async () => {
				await openTwo();
				press("Resolve");
				const note = page.getByRole("textbox", { name: "Resolution note" });
				await note.fill("Fuel is for tests");
				press("Resolve");
				await expect.element(note).toHaveValue("Fuel is for tests");
				await expect.element(note).toHaveFocus();
			});
		});

		it("offers no Resolve for a question the listing does not have", async () => {
			await show(() => [listing()]);

			expect(shown()).toBe(0);
		});

		it("offers no Resolve for a question that has been answered", async () => {
			await show((id) => [listing([listed(id, { resolvedAt: new Date() })])]);

			expect(shown()).toBe(0);
		});

		it("looks on the next page for an older question", async () => {
			const newer = listed("someone-else", { createdAt: nextYear });
			await show((id) => [listing([newer], "p2"), listing([listed(id)], "p3")]);

			expect(shown()).toBe(1);
			expect(
				vi.mocked(listTakeaways).mock.calls.map((call) => call[1]),
			).toEqual([
				{ pageSize: 50, pageToken: "" },
				{ pageSize: 50, pageToken: "p2" },
			]);
		});

		it("stops once the listing is older than the question", async () => {
			const older = listed("someone-else", { createdAt: new Date(0) });
			await show(() => [listing([older], "p2")]);

			expect(listTakeaways).toHaveBeenCalledTimes(1);
		});

		it("stops after five pages", async () => {
			await show(() => [
				listing([listed("someone-else", { createdAt: nextYear })], "more"),
			]);

			expect(listTakeaways).toHaveBeenCalledTimes(5);
		});

		it("keeps what it learned when a later page fails", async () => {
			const { articleId, annotationId } = ids();
			vi.mocked(listArticleAnnotations).mockResolvedValue([
				question(articleId, annotationId),
				question(articleId, `${annotationId}-second`),
			]);
			vi.mocked(listTakeaways)
				.mockResolvedValueOnce(listing([listed(annotationId)], "p2"))
				.mockRejectedValueOnce(new Error("down"));
			await render(ArticleCaptureBar, { props: { articleId } });

			await expect.element(resolve).toBeInTheDocument();
			await settle();
			expect(shown()).toBe(1);
		});

		it("offers Resolve for a question saved just now, which the listing lags behind", async () => {
			const { articleId, annotationId } = ids();
			vi.mocked(saveArticleAnnotation).mockResolvedValueOnce(
				question(articleId, annotationId),
			);
			const screen = await render(ArticleCaptureBar, { props: { articleId } });
			await page.getByRole("button", { name: "Question" }).click();
			await page
				.getByPlaceholder("What question did this raise?")
				.fill("Why both limits?");
			await page.getByRole("button", { name: "Save takeaway" }).click();

			await expect.element(resolve).toBeInTheDocument();

			await screen.unmount();
			vi.mocked(listArticleAnnotations).mockResolvedValue([
				question(articleId, annotationId),
			]);
			await render(ArticleCaptureBar, { props: { articleId } });
			await settle();
			expect(shown()).toBe(1);
		});

		it.each(["Save takeaway", "Resolve", "Ask Augur", "a stance"])(
			"takes one press on %s just after Resolve appears",
			async (target) => {
				const answer = Promise.withResolvers<Listing>();
				const { articleId, annotationId } = ids();
				vi.mocked(listArticleAnnotations).mockResolvedValue([
					question(articleId, annotationId),
				]);
				vi.mocked(listTakeaways).mockReturnValue(answer.promise);
				vi.mocked(saveArticleAnnotation).mockResolvedValueOnce(
					question(articleId, `${annotationId}-new`),
				);
				await render(ArticleCaptureBar, { props: { articleId } });
				await page.getByRole("button", { name: "Insight" }).click();
				await page.getByRole("textbox", { name: "Your note" }).fill("Noted");
				// Kept from leaving the test page; a dropped press never gets this far.
				const followed = vi.fn((event: Event) => {
					if ((event.target as Element).closest("a")) event.preventDefault();
				});
				document.addEventListener("click", followed);

				answer.resolve(listing([listed(annotationId)]));
				await expect.element(resolve).toBeInTheDocument();

				try {
					if (target === "Save takeaway") {
						await page.getByRole("button", { name: "Save takeaway" }).click();
						expect(saveArticleAnnotation).toHaveBeenCalledTimes(1);
					} else if (target === "Resolve") {
						await resolve.click();
						await expect
							.element(page.getByTestId("article-resolve-form"))
							.toBeInTheDocument();
					} else if (target === "Ask Augur") {
						await page.getByRole("link", { name: "Ask Augur" }).click();
						expect(followed).toHaveBeenCalledTimes(1);
					} else {
						const stance = page.getByRole("button", { name: "Question" });
						await stance.click();
						await expect
							.element(stance)
							.toHaveAttribute("aria-pressed", "true");
					}
				} finally {
					document.removeEventListener("click", followed);
				}
			},
		);

		it("resolves an open question with a note, and a late listing does not bring it back", async () => {
			vi.mocked(resolveTakeawayQuestion).mockResolvedValueOnce(undefined);
			const { articleId, annotationId, screen } = await open();

			await resolve.click();
			const note = page.getByRole("textbox", { name: "Resolution note" });
			await expect.element(note).toHaveFocus();
			await note.fill("  Fuel is for replays  ");
			await page.getByRole("button", { name: "Save", exact: true }).click();

			expect(resolveTakeawayQuestion).toHaveBeenCalledWith(
				"mock-transport",
				annotationId,
				"Fuel is for replays",
			);
			await expect.element(resolve).not.toBeInTheDocument();
			await expect
				.element(page.getByText("Question marked as resolved"))
				.toBeInTheDocument();
			expect(document.activeElement).not.toBe(document.body);

			await screen.unmount();
			await render(ArticleCaptureBar, { props: { articleId } });
			await settle();
			expect(shown()).toBe(0);
		});

		it("keeps the focus on Save while it is being sent", async () => {
			const answer = Promise.withResolvers<void>();
			vi.mocked(resolveTakeawayQuestion).mockReturnValueOnce(answer.promise);
			await open();

			await resolve.click();
			const save = page.getByRole("button", { name: "Save", exact: true });
			await save.click();

			await expect.element(save).toHaveAttribute("aria-disabled", "true");
			await expect.element(save).toHaveFocus();
			await save.click({ force: true });
			expect(resolveTakeawayQuestion).toHaveBeenCalledTimes(1);
			answer.resolve();
		});

		it("keeps the note when resolving fails, and sets the notice apart", async () => {
			vi.mocked(resolveTakeawayQuestion).mockRejectedValueOnce(
				new Error("down"),
			);
			await open();

			await resolve.click();
			const note = page.getByRole("textbox", { name: "Resolution note" });
			await note.fill("Half an answer");
			const save = page.getByRole("button", { name: "Save", exact: true });
			await save.click();

			const notice = page.getByText("Could not resolve this question.");
			await expect.element(notice).toBeInTheDocument();
			await expect.element(note).toHaveValue("Half an answer");
			const gap =
				(notice.element().closest(".a-notice")?.getBoundingClientRect().top ??
					0) - save.element().getBoundingClientRect().bottom;
			expect(gap).toBeGreaterThanOrEqual(8);
		});

		it("returns the focus to Resolve on Cancel", async () => {
			await open();

			await resolve.click();
			await page
				.getByTestId("article-resolve-form")
				.getByRole("button", { name: "Cancel" })
				.click();

			await expect.element(resolve).toHaveFocus();
		});
	});
});
