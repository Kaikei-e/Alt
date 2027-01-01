import { beforeEach, describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

// Tailwind's reset is what strips list markers, so it has to be here.
import "../../../routes/layout.css";
import RenderFeedDetails from "./RenderFeedDetails.svelte";

const row = (cell: "th" | "td", texts: string[]) =>
	`<tr>${texts.map((text) => `<${cell}>${text}</${cell}>`).join("")}</tr>`;

const WIDE_TABLE = `<table><thead>${row("th", ["Model", "Architecture", "Encoding", "Reasoning", "Hydrogen"])}</thead><tbody>${row("td", ["Tiny", "Transformer", "推論の方式", "Encoder", "比較の結果"])}${row("td", ["Small", "Convolutional", "推論の方式", "Decoder", "比較の結果"])}</tbody></table>`;

async function show(content: string) {
	const { container } = await render(RenderFeedDetails, {
		props: {
			feedDetails: {
				content,
				article_id: "a-1",
				og_image_url: "",
				og_image_proxy_url: "",
			},
			articleUrl: "https://example.com/posts/1",
		},
	});
	return container;
}

const find = (container: Element, selector: string): Element => {
	const found = container.querySelector(selector);
	if (!found) throw new Error(`No ${selector} in the article`);
	return found;
};

const settle = () =>
	new Promise((resolve) =>
		requestAnimationFrame(() => requestAnimationFrame(resolve)),
	);

/** Latin words that a table cell splits over two lines. */
function splitWords(table: Element): string[] {
	const split: string[] = [];
	const walker = document.createTreeWalker(table, NodeFilter.SHOW_TEXT);
	for (let node = walker.nextNode(); node; node = walker.nextNode()) {
		for (const match of (node.textContent ?? "").matchAll(/[A-Za-z]+/g)) {
			const range = document.createRange();
			range.setStart(node, match.index);
			range.setEnd(node, match.index + match[0].length);
			const lines = new Set([...range.getClientRects()].map((r) => r.top));
			if (lines.size > 1) split.push(match[0]);
		}
	}
	return split;
}

describe("RenderFeedDetails article body", () => {
	beforeEach(async () => {
		await page.viewport(390, 800);
	});

	it("numbers ordered lists and marks unordered ones", async () => {
		const body = await show(
			"<ol><li>One</li></ol><ul><li>Dot<ul><li>Nested</li></ul></li></ul>",
		);
		const marker = (selector: string) =>
			getComputedStyle(find(body, selector)).listStyleType;
		expect(marker("ol")).toBe("decimal");
		expect(marker("ul")).toBe("disc");
		expect(marker("ul ul")).toBe("circle");
	});

	it("keeps the words of a wide table whole and scrolls the table, not the page", async () => {
		const body = await show(WIDE_TABLE);
		const table = find(body, "table");

		expect(splitWords(table)).toEqual([]);
		expect(table.scrollWidth).toBeGreaterThan(table.clientWidth);
		expect(table.getBoundingClientRect().right).toBeLessThanOrEqual(390);
		expect(document.documentElement.scrollWidth).toBe(390);
	});

	it("leaves a table that fits without a scrollbar", async () => {
		const body = await show(
			`<table><tbody>${row("td", ["1", "2"])}</tbody></table>`,
		);
		const table = find(body, "table");
		expect(table.scrollWidth).toBe(table.clientWidth);
	});

	it("gives a rule room above and below", async () => {
		const body = await show("<p>Before</p><hr><p>After</p>");
		const { marginTop, marginBottom } = getComputedStyle(find(body, "hr"));
		expect(Number.parseFloat(marginTop)).toBeGreaterThanOrEqual(16);
		expect(Number.parseFloat(marginBottom)).toBeGreaterThanOrEqual(16);
	});

	it("points a relative link at the article's own site", async () => {
		const body = await show('<p><a href="/about">About</a></p>');
		expect(find(body, "a").getAttribute("href")).toBe(
			"https://example.com/about",
		);
	});

	it("lays out what is near the screen, and the rest as the reader gets there", async () => {
		const text = "A sentence written for this test. ".repeat(12);
		const body = await show(
			`${`<p>${text}</p>`.repeat(60)}<pre>${text}</pre>${WIDE_TABLE}<p>Last</p>`,
		);
		await settle();
		const isLaidOut = (element: Element) =>
			element.firstElementChild?.checkVisibility({
				contentVisibilityAuto: true,
			});
		const paragraphs = [...body.querySelectorAll("p")];
		for (const element of [...paragraphs, find(body, "pre")]) {
			element.prepend(document.createElement("span"));
		}
		const [first, last] = [paragraphs[0], paragraphs.at(-1)];
		if (!first || !last) throw new Error("No paragraphs");

		expect(isLaidOut(first)).toBe(true);
		expect(isLaidOut(last)).toBe(false);
		expect(isLaidOut(find(body, "pre"))).toBe(false);
		expect(isLaidOut(find(body, "table"))).toBe(false);

		last.scrollIntoView();
		await settle();
		expect(isLaidOut(last)).toBe(true);
	});

	it("keeps a list, its markers and its paragraphs outside of that", async () => {
		const body = await show("<ul><li><p>One</p></li></ul>");
		for (const selector of ["ul", "li", "li p"]) {
			expect(getComputedStyle(find(body, selector)).contentVisibility).toBe(
				"visible",
			);
		}
	});

	it("marks Japanese text and sets quotations upright behind a hairline", async () => {
		const body = await show("<p>本文です。</p><blockquote>引用</blockquote>");
		expect(find(body, ".article-content").getAttribute("lang")).toBe("ja");
		const quote = getComputedStyle(find(body, "blockquote"));
		expect(quote.fontStyle).toBe("normal");
		expect(quote.borderLeftWidth).toBe("1px");
	});

	it("keeps the body to the reading measure", async () => {
		await page.viewport(1280, 800);
		const body = await show(`<p>${"word ".repeat(200)}</p>`);
		expect(
			find(body, ".article-content").getBoundingClientRect().width,
		).toBeLessThanOrEqual(576);
	});
});
