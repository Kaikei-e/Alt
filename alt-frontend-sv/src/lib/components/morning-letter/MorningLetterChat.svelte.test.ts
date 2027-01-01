import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../../routes/layout.css";

const { streamMorningLetterChat, controller } = vi.hoisted(() => {
	const controller = { abort: vi.fn() };
	return {
		controller,
		streamMorningLetterChat: vi.fn((..._args: unknown[]) => controller),
	};
});

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	streamMorningLetterChat,
}));

import MorningLetterChat from "./MorningLetterChat.svelte";

const QUESTION = "What changed since yesterday?";
const box = () => page.getByRole("textbox", { name: "Ask about this letter" });
const ask = () => page.getByRole("button", { name: "Ask" });

type Done = (result: { answer: string; citations: object[] }) => void;
type Failed = (error: Error) => void;

describe("MorningLetterChat", () => {
	beforeEach(() => {
		streamMorningLetterChat.mockClear();
		controller.abort.mockClear();
	});

	it("sends the date of the edition on screen with the question", async () => {
		await render(MorningLetterChat, { targetDate: "2026-04-07" });
		await box().fill(QUESTION);
		await ask().click();

		await expect.poll(() => streamMorningLetterChat.mock.calls.length).toBe(1);
		expect(streamMorningLetterChat.mock.calls[0]?.[1]).toMatchObject({
			targetDate: "2026-04-07",
		});
	});

	it("keeps the focus in the box while the answer is written, and lists what it cites", async () => {
		await render(MorningLetterChat);
		await box().fill(QUESTION);
		(box().element() as HTMLElement).focus();
		await ask().click();

		await expect.element(page.getByRole("status")).toBeVisible();
		await expect.element(box()).not.toBeDisabled();
		const done = streamMorningLetterChat.mock.calls[0]?.[4] as Done;
		done({
			answer: "Compilers got faster.",
			citations: [1, 2, 3, 4].map((n) => ({
				url: `https://example.com/${n}`,
				title: `Source ${n}`,
			})),
		});

		await expect.element(page.getByText("Compilers got faster.")).toBeVisible();
		await expect
			.element(page.getByRole("link", { name: "Source 4" }))
			.toHaveAttribute("href", "https://example.com/4");
	});

	it("gives the question back after a failed send and when the page opens again", async () => {
		const first = await render(MorningLetterChat);
		await box().fill(QUESTION);
		await ask().click();
		await expect.element(box()).toHaveValue("");
		await expect.poll(() => streamMorningLetterChat.mock.calls.length).toBe(1);
		const failed = streamMorningLetterChat.mock.calls[0]?.[6] as Failed;
		failed(new Error("[unauthenticated] HTTP 401"));

		await expect.element(box()).toHaveValue(QUESTION);
		await expect
			.element(
				page.getByText("Could not answer. Your question is still in the box."),
			)
			.toBeVisible();
		expect(page.getByText("HTTP 401").elements()).toEqual([]);
		await first.unmount();
		await render(MorningLetterChat);

		await expect.element(box()).toHaveValue(QUESTION);
	});

	it("stops the answer when the screen is left", async () => {
		const { unmount } = await render(MorningLetterChat);
		await box().fill(QUESTION);
		await ask().click();
		await expect.poll(() => streamMorningLetterChat.mock.calls.length).toBe(1);

		await unmount();

		expect(controller.abort).toHaveBeenCalled();
	});
});
