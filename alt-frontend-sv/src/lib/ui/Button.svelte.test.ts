import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../routes/layout.css";
import Button from "./Button.svelte";
import { html } from "./test-snippet";

const children = html("<span>Save takeaway</span>");

describe("Button", () => {
	it("starts a quiet label where the line starts", async () => {
		await render(Button, {
			props: {
				variant: "quiet",
				children: html("<b>Go</b>"),
				busyLabel: "Going there now…",
			},
		});
		const box = page.getByRole("button").element().getBoundingClientRect();
		const word = page.getByText("Go", { exact: true }).element();
		expect(word.getBoundingClientRect().left - box.left).toBeLessThan(3);
	});

	it("centers a short label over a longer busy one", async () => {
		await render(Button, {
			props: { children: html("<b>Go</b>"), busyLabel: "Going there now…" },
		});
		const box = page.getByRole("button").element().getBoundingClientRect();
		const word = page.getByText("Go", { exact: true }).element();
		const { left, right } = word.getBoundingClientRect();
		expect(Math.abs(left + right - box.left - box.right)).toBeLessThan(2);
	});

	it("is a button that does not submit, unless told to", async () => {
		const onclick = vi.fn();
		await render(Button, { props: { children, onclick } });
		const button = page.getByRole("button", { name: "Save takeaway" });
		await expect.element(button).toHaveAttribute("type", "button");
		await button.click();
		expect(onclick).toHaveBeenCalledOnce();
	});

	it("is a link when it leads somewhere", async () => {
		await render(Button, { props: { children, href: "/today" } });
		await expect
			.element(page.getByRole("link", { name: "Save takeaway" }))
			.toHaveAttribute("href", "/today");
	});

	it.each([
		["primary", 48],
		["secondary", 48],
		["danger", 48],
		["quiet", 44],
	] as const)(
		"gives a finger a %s button %ipx tall",
		async (variant, height) => {
			await render(Button, { props: { children, variant } });
			const box = page.getByRole("button").element().getBoundingClientRect();
			expect(box.height).toBeGreaterThanOrEqual(height);
		},
	);

	it("keeps its width and its focus while it works, and does not work twice", async () => {
		const onclick = vi.fn();
		const view = await render(Button, {
			props: { children, onclick, busyLabel: "Saving…" },
		});
		const button = page.getByRole("button").element() as HTMLButtonElement;
		const width = button.getBoundingClientRect().width;
		button.focus();

		await view.rerender({ busy: true });
		await expect
			.element(page.getByRole("button", { name: "Saving…" }))
			.toHaveAttribute("aria-busy", "true");
		expect(button.getBoundingClientRect().width).toBe(width);
		expect(document.activeElement).toBe(button);
		button.click();
		expect(onclick).not.toHaveBeenCalled();
	});

	it("leads nowhere while it works", async () => {
		const onclick = vi.fn();
		await render(Button, {
			props: { children, href: "#elsewhere", busy: true, onclick },
		});
		const link = page.getByRole("link").element() as HTMLAnchorElement;
		expect(link.getAttribute("aria-busy")).toBe("true");
		const click = new MouseEvent("click", { bubbles: true, cancelable: true });
		link.dispatchEvent(click);
		expect(click.defaultPrevented).toBe(true);
		expect(onclick).not.toHaveBeenCalled();
	});

	it("is painted only by its tokens", async () => {
		await render(Button, { props: { children } });
		const style = getComputedStyle(page.getByRole("button").element());
		expect(style.backgroundColor).toBe("rgb(47, 79, 79)");
		expect(style.color).toBe("rgb(250, 249, 247)");
		expect(style.borderRadius).toBe("0px");
		expect(style.boxShadow).toBe("none");
	});
});
