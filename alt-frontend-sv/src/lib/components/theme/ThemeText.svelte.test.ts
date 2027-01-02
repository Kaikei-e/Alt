import { describe, expect, it, vi } from "vitest";
import { render } from "vitest-browser-svelte";
import "../../../routes/layout.css";
import ThemeText from "./ThemeText.svelte";

const sources = [
	{ articleId: "a1", title: "One", url: "https://example.com/1" },
	{ articleId: "a2", title: "Two", url: "https://example.com/2" },
];

describe("ThemeText", () => {
	it.each([
		["English", "The rebuild resumes from the last checkpoint."],
		[
			"Japanese",
			"抽出だけを大きいモデルに回すと、費用は下がり、誤りも減った。",
		],
	])("keeps the numbers on the line of the last word: %s", async (_, text) => {
		const { container } = await render(ThemeText, {
			props: {
				text,
				sources: sources as never,
				sourceArticleIds: ["a1", "a2"],
				onopen: vi.fn(),
			},
		});
		const box = container as HTMLElement;
		const numbers = [...box.querySelectorAll("button")];
		expect(numbers).toHaveLength(2);
		expect(box.textContent?.replace(/[\u00a0\u2060]/g, "")).toBe(`${text}12`);
		const middle = (r: DOMRect) => r.top + r.height / 2;
		for (let width = 200; width < 420; width += 7) {
			box.style.width = `${width}px`;
			const walker = document.createTreeWalker(box, NodeFilter.SHOW_TEXT);
			const end = document.createRange();
			while (walker.nextNode()) {
				const node = walker.currentNode as Text;
				const at = node.data.search(/[.。]$/);
				if (at < 0) continue;
				end.setStart(node, at);
				end.setEnd(node, at + 1);
			}
			const line = middle(end.getBoundingClientRect());
			expect(
				Math.abs(middle(numbers[0]?.getBoundingClientRect() as DOMRect) - line),
				`${width}px`,
			).toBeLessThan(10);
		}
	});
});
