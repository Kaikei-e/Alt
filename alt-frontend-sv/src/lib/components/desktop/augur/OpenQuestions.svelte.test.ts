import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { AnnotationStance, type TakeawayView } from "#lib/connect/reading.js";
import OpenQuestions from "./OpenQuestions.svelte";

const question: TakeawayView = {
	annotationId: "q-1",
	articleId: "11111111-1111-4111-8111-111111111111",
	stance: AnnotationStance.QUESTION,
	excerpt: "",
	note: "燃料と期限を両方持つ意味はあるのか",
	createdAt: new Date(Date.now() - 16 * 86_400_000),
	articleTitle: "Stopping plugins",
	articleUrl: "",
	themeIds: ["22222222-2222-4222-8222-222222222222"],
	hiddenAt: null,
	resolvedAt: null,
	resolutionNote: "",
};

describe("OpenQuestions", () => {
	it("lists each question as a link that asks it about its article", async () => {
		await render(OpenQuestions, { props: { questions: [question] } });

		await expect
			.element(page.getByRole("heading", { name: "Your open questions" }))
			.toBeInTheDocument();
		const link = page.getByRole("link", { name: /燃料と期限/ });
		await expect.element(link).toMatchTextContent("Saved 16 days ago");
		const href = new URL(
			link.element().getAttribute("href") ?? "",
			location.origin,
		);
		expect(href.pathname).toBe("/augur");
		expect(Object.fromEntries(href.searchParams)).toEqual({
			q: question.note,
			context: "Stopping plugins",
			articleId: question.articleId,
			themeId: question.themeIds[0],
			takeaway: "q-1",
		});
		expect(
			page.getByRole("link", { name: "All takeaways" }).elements(),
		).toHaveLength(0);
	});

	it("shows three, and the way to the rest", async () => {
		const questions = [1, 2, 3, 4].map((n) => ({
			...question,
			annotationId: `q-${n}`,
			note: `Question ${n}`,
		}));

		await render(OpenQuestions, { props: { questions } });

		expect(
			page.getByRole("link", { name: /Question/ }).elements(),
		).toHaveLength(3);
		await expect
			.element(page.getByRole("link", { name: "All takeaways" }))
			.toHaveAttribute("href", "/knowledge/takeaways");
	});

	it("says it is loading, then what belongs here", async () => {
		const view = await render(OpenQuestions, { props: { questions: null } });
		await expect
			.element(page.getByText("Loading your questions…"))
			.toBeInTheDocument();

		await view.rerender({ questions: [] });

		await expect
			.element(page.getByText("No open questions."))
			.toBeInTheDocument();
	});

	it("offers to load again after a failure", async () => {
		const onretry = vi.fn();
		await render(OpenQuestions, {
			props: { questions: null, failed: true, onretry },
		});

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Could not load your questions.");
		await page.getByRole("button", { name: "Retry" }).click();

		expect(onretry).toHaveBeenCalledTimes(1);
	});
});
