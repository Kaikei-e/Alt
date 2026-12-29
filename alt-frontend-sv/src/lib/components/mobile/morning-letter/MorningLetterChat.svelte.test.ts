import { tick } from "svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

const { streamMorningLetterChat } = vi.hoisted(() => ({
	streamMorningLetterChat: vi.fn(
		(..._args: unknown[]) => new AbortController(),
	),
}));

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	streamMorningLetterChat,
}));

import MorningLetterChat from "./MorningLetterChat.svelte";

describe("Mobile MorningLetterChat scroll timer cleanup", () => {
	beforeEach(() => {
		vi.useFakeTimers();
	});

	afterEach(() => {
		vi.useRealTimers();
	});

	it("clears the 100ms scroll timer on unmount so advancing timers past 100ms does not throw or scroll after unmount", async () => {
		const { container, unmount } = await render(MorningLetterChat);
		const toggleButton =
			container.querySelector<HTMLButtonElement>(".disclosure-toggle");
		expect(toggleButton).not.toBeNull();
		toggleButton?.click();
		await tick();

		const threadEl = container.querySelector(".letter-thread");
		expect(threadEl).not.toBeNull();

		const scrollTopSetter = vi.fn();
		if (threadEl) {
			Object.defineProperty(threadEl, "scrollTop", {
				set: scrollTopSetter,
				get: () => 0,
				configurable: true,
			});
		}

		const inputEl = container.querySelector<HTMLInputElement>(".input-field");
		expect(inputEl).not.toBeNull();
		if (inputEl) {
			inputEl.value = "What happened?";
			inputEl.dispatchEvent(new Event("input", { bubbles: true }));
		}
		await tick();

		const sendButton =
			container.querySelector<HTMLButtonElement>(".input-submit");
		expect(sendButton).not.toBeNull();
		sendButton?.click();
		await tick();

		await unmount();

		expect(() => {
			vi.advanceTimersByTime(150);
		}).not.toThrow();
		expect(scrollTopSetter).not.toHaveBeenCalled();
	});
});

describe("Mobile MorningLetterChat and the text that was not sent", () => {
	const QUESTION = "What changed since yesterday?";
	const box = () => page.getByPlaceholder("Ask about the briefing...");

	beforeEach(() => {
		streamMorningLetterChat.mockClear();
	});

	it("sends the date of the edition on screen with the question", async () => {
		await render(MorningLetterChat, { targetDate: "2026-04-07" });
		document.querySelector<HTMLButtonElement>(".disclosure-toggle")?.click();
		await box().fill(QUESTION);
		await page.getByRole("button", { name: "Send" }).click();

		await expect.poll(() => streamMorningLetterChat.mock.calls.length).toBe(1);
		expect(streamMorningLetterChat.mock.calls[0]?.[1]).toMatchObject({
			targetDate: "2026-04-07",
		});
	});

	it("gives the question back after a failed send and when the page opens again", async () => {
		const first = await render(MorningLetterChat);
		document.querySelector<HTMLButtonElement>(".disclosure-toggle")?.click();
		await box().fill(QUESTION);
		await page.getByRole("button", { name: "Send" }).click();
		await expect.element(box()).toHaveValue("");
		await expect.poll(() => streamMorningLetterChat.mock.calls.length).toBe(1);
		const onError = streamMorningLetterChat.mock.calls[0]?.[6] as (
			error: Error,
		) => void;
		onError(new Error("[unauthenticated] HTTP 401"));

		await expect.element(box()).toHaveValue(QUESTION);
		await first.unmount();
		await render(MorningLetterChat);
		document.querySelector<HTMLButtonElement>(".disclosure-toggle")?.click();

		await expect.element(box()).toHaveValue(QUESTION);
	});
});
