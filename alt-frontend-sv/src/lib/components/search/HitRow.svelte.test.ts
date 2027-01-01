import { describe, expect, it } from "vitest";
import { render } from "vitest-browser-svelte";
import HitRow from "./HitRow.svelte";
import "../../../routes/layout.css";

const ADDRESS = `https://example.com/${"a1b2".repeat(60)}`;

async function row() {
	const { container } = await render(HitRow, {
		props: {
			title: ADDRESS,
			snippet: ADDRESS,
			meta: ADDRESS,
			query: "a1",
			onclick: () => {},
		},
	});
	const host = container as HTMLElement;
	host.style.width = "320px";
	return host;
}

const part = (host: HTMLElement, selector: string) =>
	host.querySelector(selector) as HTMLElement;

describe("HitRow with an unbroken address", () => {
	it("breaks the snippet inside the word", async () => {
		const snippet = part(await row(), ".hit__snippet");

		expect(snippet.scrollWidth).toBeLessThanOrEqual(snippet.clientWidth);
	});

	it("keeps the row within its container", async () => {
		const host = await row();
		const button = part(host, ".a-row");

		expect(button.scrollWidth).toBeLessThanOrEqual(button.clientWidth);
		expect(button.getBoundingClientRect().width).toBeLessThanOrEqual(320);
	});

	it("breaks a long title inside the word", async () => {
		const title = part(await row(), ".t-row");

		expect(title.getBoundingClientRect().width).toBeLessThanOrEqual(320);
		expect(getComputedStyle(title).overflowWrap).toBe("anywhere");
	});
});
