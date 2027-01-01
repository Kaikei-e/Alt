import { afterEach, describe, expect, it, vi } from "vitest";
import { page, userEvent } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../routes/layout.css";
import Confirm from "./Confirm.svelte";
import Figure from "./Figure.svelte";
import Notice from "./Notice.svelte";
import StateBlock from "./StateBlock.svelte";
import Status from "./Status.svelte";
import { html } from "./test-snippet";

describe("Status", () => {
	it.each([
		["ok", "Healthy", "rgb(47, 107, 58)", "circle"],
		["warn", "Slow", "rgb(138, 90, 0)", "path"],
		["bad", "Failed", "rgb(140, 29, 29)", "rect"],
		["none", "No data", "rgb(92, 92, 88)", "circle"],
	] as const)(
		"tells %s by shape, color and word",
		async (tone, label, color, shape) => {
			const { container } = await render(Status, { props: { tone, label } });
			const status = page.getByText(label).element();
			expect(getComputedStyle(status).color).toBe(color);
			expect(
				container.querySelector(`svg[aria-hidden] ${shape}`),
			).not.toBeNull();
		},
	);
});

describe("Notice", () => {
	it("keeps its button whole beside a long sentence", async () => {
		const { container } = await render(Notice, {
			props: {
				tone: "bad",
				children: html(
					"<span>Could not save your takeaway to the server.</span>",
				),
				action: html(
					'<button type="button" class="a-btn a-btn--quiet">Try again</button>',
				),
			},
		});
		const narrow = container as HTMLElement;
		narrow.style.width = "220px";
		narrow.style.overflowWrap = "anywhere";
		const button = page.getByRole("button", { name: "Try again" }).element();
		const words = document.createRange();
		words.selectNodeContents(button);
		expect(words.getClientRects()).toHaveLength(1);
	});

	it("interrupts for a failure and keeps its way out beside it", async () => {
		await render(Notice, {
			props: {
				tone: "bad",
				children: html("<span>Could not save your takeaway.</span>"),
				action: html("<button>Retry</button>"),
			},
		});
		const alert = page.getByRole("alert");
		await expect
			.element(alert)
			.toMatchTextContent(/^Could not save your takeaway\./);
		await expect
			.element(alert.getByRole("button", { name: "Retry" }))
			.toBeVisible();
		const style = getComputedStyle(alert.element());
		expect(style.borderLeftWidth).toBe("0px");
		expect(style.backgroundColor).toBe("rgba(0, 0, 0, 0)");
	});

	it("waits its turn for anything else", async () => {
		await render(Notice, {
			props: { tone: "warn", children: html("<span>Showing 12 of 20.</span>") },
		});
		await expect
			.element(page.getByRole("status"))
			.toHaveTextContent("Showing 12 of 20.");
	});
});

describe("StateBlock", () => {
	it("stays quiet for a wait under 0.4 seconds", async () => {
		await render(StateBlock, {
			props: { state: "loading", label: "Loading your library" },
		});
		const status = page.getByRole("status").element();
		expect(status.textContent).toContain("Loading your library");
		const style = getComputedStyle(status);
		expect(style.color).toBe("rgb(26, 26, 26)");
		expect(style.animationDelay).toBe("0.4s");
		expect(style.animationFillMode).toBe("both");
	});

	it("keeps Retry and the focus while it tries again", async () => {
		const onretry = vi.fn();
		const view = await render(StateBlock, {
			props: { state: "error", title: "Could not load your library.", onretry },
		});
		const retry = page.getByRole("button", { name: "Retry" });
		await retry.click();
		expect(onretry).toHaveBeenCalledOnce();
		await view.rerender({ busy: true });
		await expect
			.element(page.getByRole("button", { name: "Trying again…" }))
			.toHaveFocus();
		(page.getByRole("button").element() as HTMLElement).click();
		expect(onretry).toHaveBeenCalledOnce();
	});

	it("says what belongs here when there is nothing", async () => {
		await render(StateBlock, {
			props: {
				state: "empty",
				title: "No favorites yet.",
				text: "Articles you favorite appear here.",
				actions: html('<a href="/feeds">Open Library</a>'),
			},
		});
		await expect
			.element(
				page.getByText("No favorites yet. Articles you favorite appear here."),
			)
			.toBeVisible();
		await expect
			.element(page.getByRole("link", { name: "Open Library" }))
			.toBeVisible();
	});

	it("offers one retry for a failure", async () => {
		const onretry = vi.fn();
		await render(StateBlock, {
			props: { state: "error", title: "Could not load your library.", onretry },
		});
		const alert = page.getByRole("alert");
		await expect
			.element(alert)
			.toMatchTextContent(/^Could not load your library\./);
		await alert.getByRole("button", { name: "Retry" }).click();
		expect(onretry).toHaveBeenCalledOnce();
	});
});

describe("Confirm", () => {
	afterEach(() => {
		document.body.replaceChildren();
	});

	it("can hold back the answer that cannot be undone, and never the way out", async () => {
		const onconfirm = vi.fn();
		const oncancel = vi.fn();
		const view = await render(Confirm, {
			props: {
				title: "Delete this report?",
				confirmLabel: "Delete report",
				held: true,
				returnTo: () => null,
				onconfirm,
				oncancel,
			},
		});
		const remove = page.getByRole("button", { name: "Delete report" });
		await expect.element(remove).toHaveAttribute("aria-disabled", "true");
		(remove.element() as HTMLElement).click();
		expect(onconfirm).not.toHaveBeenCalled();
		await expect
			.element(page.getByRole("button", { name: "Keep it" }))
			.not.toHaveAttribute("aria-disabled");

		await view.rerender({ held: false });
		await remove.click();
		expect(onconfirm).toHaveBeenCalledOnce();
	});

	it("keeps a long answer on one line beside the harmless one", async () => {
		const { container } = await render(Confirm, {
			props: {
				title: "Delete this conversation?",
				confirmLabel: "Delete conversation",
				returnTo: () => null,
				onconfirm: vi.fn(),
				oncancel: vi.fn(),
			},
		});
		const button = (name: string) =>
			page.getByRole("button", { name }).element() as HTMLElement;
		const remove = button("Delete conversation");
		const keep = button("Keep it");
		const natural = (element: HTMLElement) => {
			element.style.cssText = "flex: none; width: max-content";
			const { width } = element.getBoundingClientRect();
			element.style.cssText = "";
			return width;
		};
		// Room for both answers and no more, in whatever font this machine has.
		const gap = Number.parseFloat(
			getComputedStyle(remove.parentElement as HTMLElement).columnGap,
		);
		const needed = Math.ceil(natural(remove) + gap + natural(keep));
		(container as HTMLElement).style.width = `${needed}px`;
		const words = document.createRange();
		words.selectNodeContents(remove);
		expect(words.getClientRects()).toHaveLength(1);
		expect(keep.getBoundingClientRect().top).toBe(
			remove.getBoundingClientRect().top,
		);
		expect(remove.scrollWidth).toBeLessThanOrEqual(remove.clientWidth);
		expect(container.scrollWidth).toBeLessThanOrEqual(needed);
	});

	it("asks in place, starting from the harmless answer", async () => {
		const onconfirm = vi.fn();
		const oncancel = vi.fn();
		await render(Confirm, {
			props: {
				title: "Delete this report?",
				text: "4 sections and 2 versions are deleted.",
				confirmLabel: "Delete report",
				returnTo: () => null,
				onconfirm,
				oncancel,
			},
		});
		await expect
			.element(page.getByRole("group", { name: "Delete this report?" }))
			.toHaveAccessibleDescription("4 sections and 2 versions are deleted.");
		const keep = page.getByRole("button", { name: "Keep it" });
		await expect.element(keep).toHaveFocus();
		await page.getByRole("button", { name: "Delete report" }).click();
		expect(onconfirm).toHaveBeenCalledOnce();
		await keep.click();
		expect(oncancel).toHaveBeenCalledOnce();
	});

	it.each(["Keep it", "{Escape}"])(
		"hands the focus back to the button it replaced on %s",
		async (way) => {
			const opener = document.createElement("button");
			await render(Confirm, {
				props: {
					title: "Delete this report?",
					confirmLabel: "Delete report",
					returnTo: () => opener,
					onconfirm: vi.fn(),
					oncancel: () => document.body.append(opener),
				},
			});
			if (way === "{Escape}") await userEvent.keyboard(way);
			else await page.getByRole("button", { name: way }).click();
			await expect.poll(() => document.activeElement).toBe(opener);
		},
	);

	it("cannot be called off once it is under way", async () => {
		const oncancel = vi.fn();
		await render(Confirm, {
			props: {
				title: "Delete this report?",
				confirmLabel: "Delete report",
				busy: true,
				returnTo: () => null,
				onconfirm: vi.fn(),
				oncancel,
			},
		});
		const keep = page.getByRole("button", { name: "Keep it" });
		await expect.element(keep).toHaveAttribute("aria-disabled", "true");
		(keep.element() as HTMLElement).click();
		await userEvent.keyboard("{Escape}");
		expect(oncancel).not.toHaveBeenCalled();
	});

	it("keeps its buttons to a hand's width on a desktop", async () => {
		await page.viewport(1280, 800);
		const { container } = await render(Confirm, {
			props: {
				title: "Delete this report?",
				confirmLabel: "Delete report",
				returnTo: () => null,
				onconfirm: vi.fn(),
				oncancel: vi.fn(),
			},
		});
		const row = container.querySelector(".a-btnrow")?.getBoundingClientRect();
		expect(row?.width).toBeLessThanOrEqual(420);
	});

	it("is called off with Escape", async () => {
		const oncancel = vi.fn();
		await render(Confirm, {
			props: {
				title: "Remove this feed?",
				confirmLabel: "Remove feed",
				returnTo: () => null,
				onconfirm: vi.fn(),
				oncancel,
			},
		});
		await userEvent.keyboard("{Escape}");
		expect(oncancel).toHaveBeenCalledOnce();
	});
});

describe("Figure", () => {
	it("reads as a name, a number and a comparison", async () => {
		const { container } = await render(Figure, {
			props: {
				label: "Articles",
				value: "48,302",
				compare: "+212 since yesterday",
			},
		});
		expect(container.querySelector("dt")?.textContent).toBe("Articles");
		expect(
			[...container.querySelectorAll("dd")].map((dd) => dd.textContent?.trim()),
		).toEqual(["48,302", "+212 since yesterday"]);
		expect(container.querySelector("svg")).toBeNull();
	});

	it("keeps its mark the size of the words beside it", async () => {
		const { container } = await render(Figure, {
			props: {
				label: "Error rate",
				value: "4%",
				compare: "limit 1%",
				tone: "bad",
				points: [1, 2],
			},
		});
		const mark = container.querySelector("dd svg")?.getBoundingClientRect();
		expect(mark?.width).toBeLessThanOrEqual(16);
		expect(mark?.height).toBeLessThanOrEqual(16);
	});

	it("draws one line and its limit", async () => {
		const { container } = await render(Figure, {
			props: {
				label: "Error rate",
				value: "0.4%",
				compare: "limit 1%",
				points: [1, 3, 2],
				limit: 4,
			},
		});
		const line = container.querySelector("polyline");
		expect(line?.getAttribute("points")?.split(" ")).toHaveLength(3);
		const limit = container.querySelector("line");
		expect(getComputedStyle(limit as Element).strokeDasharray).not.toBe("none");
		expect(container.querySelector("svg")?.getAttribute("aria-hidden")).toBe(
			"true",
		);
	});
});
