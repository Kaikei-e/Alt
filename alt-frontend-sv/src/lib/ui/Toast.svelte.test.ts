import { afterEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../routes/layout.css";
import MobileBottomNav from "#lib/components/mobile/MobileBottomNav.svelte";
import Toast from "./Toast.svelte";

const item = { id: "t-1", kind: "success" as const, message: "Removed." };
const undo = { ...item, action: { label: "Undo", run: () => {} } };
const box = () => page.getByRole("status").element().getBoundingClientRect();

afterEach(() => vi.useRealTimers());

describe("Toast", () => {
	it.each([360, 390])("sits above the bottom nav at %ipx", async (width) => {
		await page.viewport(width, 800);
		await render(MobileBottomNav, { props: { pathname: "/feeds" } });
		await render(Toast, { props: { items: [item], onDismiss: vi.fn() } });
		const nav = page
			.getByRole("navigation", { name: "Main navigation" })
			.element()
			.getBoundingClientRect();
		expect(box().bottom).toBeLessThanOrEqual(nav.top);
	});

	it("keeps to the bottom where there is no bottom nav", async () => {
		await page.viewport(1280, 800);
		await render(Toast, { props: { items: [item], onDismiss: vi.fn() } });
		expect(800 - box().bottom).toBeLessThanOrEqual(24);
	});

	it("speaks from a place that was there before the message", async () => {
		const view = await render(Toast, {
			props: { items: [], onDismiss: vi.fn() },
		});
		const place = page.getByRole("status").element();
		expect(place.textContent?.trim()).toBe("");
		expect(place.getBoundingClientRect().height).toBe(0);
		await view.rerender({ items: [item] });
		expect(place.isConnected).toBe(true);
		expect(place.textContent?.trim()).toBe("Removed.");
		await view.rerender({ items: [{ ...item, id: "t-2" }] });
		expect(place.isConnected).toBe(true);
		expect(place.textContent?.trim()).toBe("Removed.");
	});

	it("shows one message at a time, the latest", async () => {
		await render(Toast, {
			props: {
				items: [item, { ...item, id: "t-2", message: "Marked as read." }],
				onDismiss: vi.fn(),
			},
		});
		await expect
			.element(page.getByRole("status"))
			.toHaveTextContent("Marked as read.");
		expect(page.getByText("Removed.").elements()).toHaveLength(0);
	});

	it("leaves after six seconds", async () => {
		vi.useFakeTimers();
		const onDismiss = vi.fn();
		await render(Toast, { props: { items: [item], onDismiss } });
		vi.advanceTimersByTime(5_999);
		expect(onDismiss).not.toHaveBeenCalled();
		vi.advanceTimersByTime(1);
		expect(onDismiss).toHaveBeenCalledExactlyOnceWith("t-1");
	});

	it("waits while the reader is on its button", async () => {
		vi.useFakeTimers();
		const onDismiss = vi.fn();
		await render(Toast, { props: { items: [undo], onDismiss } });
		const button = page.getByRole("button", { name: "Undo" }).element();
		(button as HTMLElement).focus();
		await Promise.resolve();
		vi.advanceTimersByTime(60_000);
		expect(onDismiss).not.toHaveBeenCalled();
		(button as HTMLElement).blur();
		await Promise.resolve();
		vi.advanceTimersByTime(6_000);
		expect(onDismiss).toHaveBeenCalledOnce();
	});

	it("takes the action back and closes", async () => {
		const run = vi.fn();
		const onDismiss = vi.fn();
		await render(Toast, {
			props: {
				items: [{ ...item, action: { label: "Undo", run } }],
				onDismiss,
			},
		});
		await page.getByRole("button", { name: "Undo" }).click();
		expect(run).toHaveBeenCalledOnce();
		expect(onDismiss).toHaveBeenCalledExactlyOnceWith("t-1");
	});

	it("keeps the second tap of its button from what was underneath", async () => {
		const under = document.createElement("button");
		under.style.cssText = "position:fixed;inset:0";
		const pressed = vi.fn();
		under.addEventListener("click", pressed);
		document.body.prepend(under);
		const view = await render(Toast, {
			props: { items: [undo], onDismiss: vi.fn() },
		});
		const button = page.getByRole("button", { name: "Undo" }).element();
		const { x, y, width, height } = button.getBoundingClientRect();
		const at = { clientX: x + width / 2, clientY: y + height / 2 };
		button.dispatchEvent(new MouseEvent("click", { bubbles: true, ...at }));
		await view.rerender({ items: [] });

		const tap = (point: { clientX: number; clientY: number }) =>
			under.dispatchEvent(
				new MouseEvent("click", { bubbles: true, cancelable: true, ...point }),
			);
		tap(at);
		expect(pressed).not.toHaveBeenCalled();
		tap({ clientX: 2, clientY: 2 });
		expect(pressed).toHaveBeenCalledOnce();
		await new Promise((done) => setTimeout(done, 600));
		tap(at);
		expect(pressed).toHaveBeenCalledTimes(2);
		under.remove();
	});

	it("hands the focus back when it leaves or is replaced", async () => {
		const before = document.createElement("button");
		document.body.append(before);
		const view = await render(Toast, {
			props: { items: [undo], onDismiss: vi.fn() },
		});
		const enter = () => {
			before.focus();
			const button = page.getByRole("button", { name: "Undo" }).element();
			(button as HTMLElement).focus();
		};
		enter();
		await view.rerender({ items: [{ ...undo, id: "t-2" }] });
		await expect.poll(() => document.activeElement).toBe(before);
		enter();
		await view.rerender({ items: [] });
		await expect.poll(() => document.activeElement).toBe(before);
		before.remove();
	});

	it("keeps its action beside Close for a failure", async () => {
		await render(Toast, {
			props: { items: [{ ...undo, kind: "error" }], onDismiss: vi.fn() },
		});
		await expect
			.element(page.getByRole("button", { name: "Undo" }))
			.toBeVisible();
		const close = page.getByRole("button", { name: "Close" }).element();
		expect(close.getBoundingClientRect().width).toBeGreaterThanOrEqual(44);
	});

	it("speaks up at once for a failure, and stays until it is closed", async () => {
		vi.useFakeTimers();
		const onDismiss = vi.fn();
		await render(Toast, {
			props: {
				items: [{ ...item, kind: "error", message: "Could not remove it." }],
				onDismiss,
			},
		});
		const alert = page.getByRole("alert");
		await expect.element(alert).toMatchTextContent(/^Could not remove it\./);
		vi.advanceTimersByTime(60_000);
		expect(onDismiss).not.toHaveBeenCalled();
		(
			alert.getByRole("button", { name: "Close" }).element() as HTMLElement
		).click();
		expect(onDismiss).toHaveBeenCalledExactlyOnceWith("t-1");
	});
});
