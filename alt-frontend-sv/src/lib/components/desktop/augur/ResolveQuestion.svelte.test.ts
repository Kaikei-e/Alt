import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

const { resolveTakeawayQuestion } = vi.hoisted(() => ({
	resolveTakeawayQuestion: vi.fn(),
}));

vi.mock("#lib/connect/reading.js", async (importOriginal) => ({
	...(await importOriginal<typeof import("#lib/connect/reading.js")>()),
	resolveTakeawayQuestion,
}));

import ResolveQuestion from "./ResolveQuestion.svelte";

const open = () => page.getByRole("button", { name: "Resolve question" });
const note = () => page.getByRole("textbox", { name: "Resolution note" });
const save = () => page.getByRole("button", { name: "Save" });

describe("ResolveQuestion", () => {
	beforeEach(() => {
		resolveTakeawayQuestion.mockReset().mockResolvedValue(undefined);
		sessionStorage.clear();
		// Each look at the clock is a second later, so that no press counts as the tail of the last one.
		let now = 0;
		vi.spyOn(performance, "now").mockImplementation(() => (now += 1000));
	});

	it("saves the note with the question and reports it", async () => {
		const onresolved = vi.fn();
		await render(ResolveQuestion, {
			props: { annotationId: "q-1", onresolved },
		});

		await open().click();
		await expect.element(note()).toHaveFocus();
		await note().fill(" Use the deadline. ");
		await save().click();

		expect(resolveTakeawayQuestion).toHaveBeenCalledWith(
			expect.anything(),
			"q-1",
			"Use the deadline.",
		);
		expect(onresolved).toHaveBeenCalledTimes(1);
	});

	it("keeps the note when it cannot be saved", async () => {
		resolveTakeawayQuestion.mockRejectedValue(new Error("down"));
		const onresolved = vi.fn();
		await render(ResolveQuestion, {
			props: { annotationId: "q-2", onresolved },
		});

		await open().click();
		await note().fill("Use the deadline.");
		await save().click();

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent(
				"Could not resolve the question. Your note is still here.",
			);
		await expect.element(note()).toHaveValue("Use the deadline.");
		expect(onresolved).not.toHaveBeenCalled();
	});

	it("gives the focus back on Cancel", async () => {
		await render(ResolveQuestion, {
			props: { annotationId: "q-3", onresolved: vi.fn() },
		});

		await open().click();
		await page.getByRole("button", { name: "Cancel" }).click();

		await expect.element(open()).toHaveFocus();
		expect(note().elements()).toHaveLength(0);
	});

	it("ignores the second half of a double press", async () => {
		vi.spyOn(performance, "now").mockReturnValue(5000);
		await render(ResolveQuestion, {
			props: { annotationId: "q-4", onresolved: vi.fn() },
		});

		await open().click();
		await save().click();

		expect(resolveTakeawayQuestion).not.toHaveBeenCalled();
		await expect.element(note()).toBeInTheDocument();
	});
});
