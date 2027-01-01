import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../routes/layout.css";
import ArticleRow from "./ArticleRow.svelte";
import Cite from "./Cite.svelte";
import Lead from "./Lead.svelte";
import Passage from "./Passage.svelte";
import SourceList from "./SourceList.svelte";
import { html } from "./test-snippet";

const LONG_JA = "プラグインを止めるまでの時間を、十回ぶん測って比べてみた結果";

describe("Lead", () => {
	const size = () =>
		getComputedStyle(page.getByRole("heading").element()).fontSize;

	it("sets a short title large", async () => {
		await render(Lead, { props: { title: "止まるまでを測る" } });
		expect(size()).toBe("34px");
		await expect
			.element(page.getByRole("heading"))
			.toHaveAttribute("lang", "ja");
	});

	it("steps a long title down, Japanese sooner than English", async () => {
		const view = await render(Lead, { props: { title: LONG_JA } });
		expect(size()).toBe("26px");
		await view.rerender({ title: "Compaction is a scheduling problem" });
		expect(size()).toBe("34px");
		await view.rerender({
			title:
				"Compaction is a scheduling problem, and the scheduler does not know it yet",
		});
		expect(size()).toBe("26px");
	});

	it("fills a desktop only where it is told to", async () => {
		await page.viewport(1280, 800);
		const view = await render(Lead, { props: { title: "止まるまでを測る" } });
		expect(size()).toBe("34px");
		await view.rerender({ wide: true });
		expect(size()).toBe("60px");
		await view.rerender({ title: LONG_JA });
		expect(size()).toBe("26px");
		await page.viewport(390, 800);
		await view.rerender({ title: "止まるまでを測る" });
		expect(size()).toBe("34px");
	});

	it("carries its source, reason and actions", async () => {
		await render(Lead, {
			props: {
				title: "Compaction",
				source: "example.com · 11 min",
				children: html("<p>Your question from Dec 27</p>"),
				actions: html("<button>Read</button>"),
			},
		});
		await expect.element(page.getByText("example.com · 11 min")).toBeVisible();
		await expect
			.element(page.getByText("Your question from Dec 27"))
			.toBeVisible();
		await expect
			.element(page.getByRole("button", { name: "Read" }))
			.toBeVisible();
	});
});

describe("ArticleRow", () => {
	it("opens from anywhere on the row", async () => {
		const onclick = vi.fn((event: Event) => event.preventDefault());
		await render(ArticleRow, {
			props: {
				title: LONG_JA,
				source: "example.com",
				side: "19h left",
				href: "/articles/1",
				onclick,
			},
		});
		const row = page.getByRole("link", { name: LONG_JA });
		await expect.element(row).toHaveAttribute("href", "/articles/1");
		await expect.element(page.getByText(LONG_JA)).toHaveAttribute("lang", "ja");
		await page.getByText("19h left").click();
		expect(onclick).toHaveBeenCalledOnce();
	});

	it("is a button where there is no address", async () => {
		const onclick = vi.fn();
		await render(ArticleRow, { props: { title: "Compaction", onclick } });
		await page.getByRole("button", { name: "Compaction" }).click();
		expect(onclick).toHaveBeenCalledOnce();
	});

	it("drops both the color and the weight once read, and says so", async () => {
		const view = await render(ArticleRow, {
			props: { title: "Compaction", href: "/a" },
		});
		const title = () =>
			getComputedStyle(page.getByText("Compaction").element());
		expect([title().color, title().fontWeight]).toEqual([
			"rgb(26, 26, 26)",
			"700",
		]);
		await view.rerender({ isRead: true });
		expect([title().color, title().fontWeight]).toEqual([
			"rgb(92, 92, 88)",
			"500",
		]);
		await expect.element(page.getByRole("link")).toHaveAccessibleName(/Read/);
	});

	it("keeps the whole title in a narrow column", async () => {
		await page.viewport(360, 800);
		await render(ArticleRow, {
			props: {
				title: `https://example.com/${"long".repeat(40)}`,
				href: "/a",
				side: "Jan 5",
			},
		});
		expect(document.documentElement.scrollWidth).toBeLessThanOrEqual(360);
	});
});

describe("Passage", () => {
	it("names where the words come from before quoting them", async () => {
		const { container } = await render(Passage, {
			props: { source: "The Zig allocator", text: "Nothing is free." },
		});
		expect(container.textContent?.replace(/\s+/g, " ").trim()).toBe(
			"The Zig allocator “Nothing is free.”",
		);
		expect(container.querySelector("blockquote")).not.toBeNull();
	});

	it("quotes Japanese in Japanese brackets, once", async () => {
		const { container } = await render(Passage, {
			props: { text: "「止めるのは簡単だ」" },
		});
		const quote = container.querySelector("blockquote");
		expect(quote?.textContent?.trim()).toBe("「止めるのは簡単だ」");
		expect(quote?.getAttribute("lang")).toBe("ja");
	});
});

describe("SourceList and Cite", () => {
	const sources = [
		{ title: "Compaction", detail: "example.com · read Dec 20", href: "/a" },
		{ title: "止まるまでを測る", detail: "example.org · not read yet" },
	];

	it("numbers the sources from one and lets a number lead to its source", async () => {
		await render(SourceList, { props: { sources, idPrefix: "answer" } });
		await render(Cite, { props: { n: 2, idPrefix: "answer" } });
		const cite = page.getByRole("link", { name: "Source 2" });
		await expect.element(cite).toHaveTextContent("2");
		const target = cite.element().getAttribute("href")?.slice(1) ?? "";
		const item = document.getElementById(target);
		expect(item?.textContent).toContain("止まるまでを測る");
		expect(item?.textContent).toContain("not read yet");
		const title = page.getByRole("link", { name: "Compaction" });
		await expect.element(title).toHaveAttribute("href", "/a");
		const style = getComputedStyle(title.element());
		expect(style.fontSize).toBe("16px");
		expect(style.textDecorationLine).toBe("none");
	});

	it("does not leave a number at the start of the next line", async () => {
		const { container } = await render(Cite, { props: { n: 2 } });
		const box = container as HTMLElement;
		const words = document.createElement("span");
		words.textContent = "公開された。";
		box.prepend(words);
		box.style.font = "16px/1.65 sans-serif";
		box.style.width = `${words.getBoundingClientRect().width + 4}px`;
		const cite = box.querySelector("a") as HTMLElement;
		const last = document.createRange();
		last.setStart(words.firstChild as Text, 5);
		last.setEnd(words.firstChild as Text, 6);
		const middle = (r: DOMRect) => r.top + r.height / 2;
		expect(
			Math.abs(
				middle(cite.getBoundingClientRect()) -
					middle(last.getBoundingClientRect()),
			),
		).toBeLessThan(8);
	});

	it("opens from anywhere on a source's row", async () => {
		const onopen = vi.fn();
		const { container } = await render(SourceList, {
			props: { sources, onopen },
		});
		const row = (container as HTMLElement).querySelectorAll(
			"li",
		)[1] as HTMLElement;
		const { right, bottom } = row.getBoundingClientRect();
		const hit = document.elementFromPoint(right - 4, bottom - 4);
		expect(hit?.closest("button")?.textContent).toBe("止まるまでを測る");
	});

	it("can open a source in place", async () => {
		const onopen = vi.fn();
		await render(SourceList, { props: { sources, onopen } });
		await page.getByRole("button", { name: "止まるまでを測る" }).click();
		expect(onopen).toHaveBeenCalledExactlyOnceWith(1);
	});
});
