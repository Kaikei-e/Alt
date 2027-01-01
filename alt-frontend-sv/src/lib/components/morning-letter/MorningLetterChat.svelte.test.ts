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
type Noted = (meta: { citations: object[]; articlesScanned: number }) => void;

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

	it("keeps the count of articles when a second note says none", async () => {
		await render(MorningLetterChat);
		await box().fill(QUESTION);
		await ask().click();
		const meta = streamMorningLetterChat.mock.calls[0]?.[3] as Noted;

		meta({ citations: [], articlesScanned: 42 });
		meta({ citations: [], articlesScanned: 0 });

		await expect.element(page.getByText("42 articles scanned")).toBeVisible();
	});

	it("numbers each cited article once, and the answer's marks follow", async () => {
		await render(MorningLetterChat);
		await box().fill(QUESTION);
		await ask().click();
		const done = streamMorningLetterChat.mock.calls[0]?.[4] as Done;

		done({
			answer: "First [1][2]. Third [3].",
			citations: [
				{ url: "https://example.com/a", title: "Article A" },
				{ url: "https://example.com/a", title: "Article A" },
				{ url: "https://example.com/b", title: "Article B" },
			],
		});

		await expect
			.element(page.getByRole("link", { name: "Source 2" }))
			.toBeVisible();
		expect(
			page.getByRole("link", { name: "Source 1" }).elements(),
		).toHaveLength(1);
		expect(page.getByRole("listitem").elements()).toHaveLength(2);
		await page.getByRole("link", { name: "Source 2" }).click();
		expect(document.activeElement?.textContent).toBe("Article B");
		expect(location.hash).toBe("");
	});

	it("asks again on Retry", async () => {
		await render(MorningLetterChat);
		await box().fill(QUESTION);
		await ask().click();
		const failed = streamMorningLetterChat.mock.calls[0]?.[6] as Failed;
		failed(new Error("closed"));

		await page.getByRole("button", { name: "Retry" }).click();

		await expect.poll(() => streamMorningLetterChat.mock.calls.length).toBe(2);
		expect(streamMorningLetterChat.mock.calls[1]?.[1]).toMatchObject({
			messages: [{ role: "user", content: QUESTION }],
		});
		await expect.element(box()).toHaveValue("");
		expect(page.getByRole("alert").elements()).toEqual([]);
	});

	it("leaves the reader where they are when they have scrolled away", async () => {
		await page.viewport(393, 600);
		await render(MorningLetterChat);
		const room = document.createElement("div");
		room.style.height = "3000px";
		document.body.prepend(room);
		await box().fill(QUESTION);
		await ask().click();
		const done = streamMorningLetterChat.mock.calls[0]?.[4] as Done;
		window.scrollTo(0, 0);

		done({ answer: "Compilers got faster.", citations: [] });
		await expect
			.element(page.getByText("Compilers got faster."))
			.toBeInTheDocument();

		expect(window.scrollY).toBe(0);
		room.remove();
	});

	it("stays put when a long answer is finished", async () => {
		await page.viewport(393, 600);
		await render(MorningLetterChat);
		await box().fill(QUESTION);
		await ask().click();
		const done = streamMorningLetterChat.mock.calls[0]?.[4] as Done;
		window.scrollTo(0, 0);

		done({ answer: "Compilers got faster. ".repeat(80), citations: [] });
		await expect.element(ask()).not.toHaveAttribute("aria-busy");
		await new Promise(requestAnimationFrame);

		expect(document.documentElement.scrollHeight).toBeGreaterThan(600);
		expect(window.scrollY).toBe(0);
	});
});
