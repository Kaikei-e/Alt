// Spacing is measured with the real tokens, so this lives apart from the behaviour tests.
import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../../../routes/layout.css";

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	streamAugurChat: vi.fn(() => new AbortController()),
}));
vi.mock("#lib/connect/reading.js", async (importOriginal) => ({
	...(await importOriginal<typeof import("#lib/connect/reading.js")>()),
	listTakeaways: async () => ({ items: [], nextPageToken: "" }),
}));

import AugurChat from "./AugurChat.svelte";

const rect = (selector: string) =>
	document.querySelector(selector)?.getBoundingClientRect();

describe("AugurChat spacing", () => {
	it("puts the open questions 28px under Ask on a phone", async () => {
		await page.viewport(390, 844);
		await render(AugurChat);

		await expect
			.element(page.getByRole("heading", { name: "Your open questions" }))
			.toBeInTheDocument();
		const gap =
			(rect(".augur-questions > section")?.top ?? 0) -
			(rect(".ask button")?.bottom ?? 0);
		expect(gap).toBe(28);
	});

	it("shows History in a notice as something to press", async () => {
		await page.viewport(390, 844);
		await render(AugurChat, {
			props: {
				initialMessages: [
					{
						id: "u",
						role: "user" as const,
						message: "Why?",
						createdAt: new Date(),
					},
				],
			},
		});

		const link = page.getByRole("link", { name: "History" }).last();
		await expect.element(link).toBeInTheDocument();
		const style = getComputedStyle(link.element());
		expect(style.color).toBe("rgb(47, 79, 79)");
		expect(style.textDecorationLine).toBe("underline");
	});

	it("keeps 84px between the columns and the field as wide as the text", async () => {
		await page.viewport(1440, 900);
		await render(AugurChat, {
			props: {
				initialMessages: [
					{ id: "u", role: "user" as const, message: "Why?" },
					{ id: "a", role: "assistant" as const, message: "Because." },
				],
			},
		});

		const body = document.querySelector(".augur-body");
		expect(body && getComputedStyle(body).columnGap).toBe("84px");
		expect(rect(".augur-input-area")?.right).toBe(rect(".thread-entry")?.right);
	});
});
