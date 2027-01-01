import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../routes/layout.css";
import MobileBottomNav from "#lib/components/mobile/MobileBottomNav.svelte";
import Toast from "./Toast.svelte";

const item = { id: "t-1", kind: "success" as const, message: "Removed." };
const box = () => page.getByRole("status").element().getBoundingClientRect();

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

	it("speaks up at once for a failure", async () => {
		await render(Toast, {
			props: {
				items: [{ ...item, kind: "error", message: "Could not remove it." }],
				onDismiss: vi.fn(),
			},
		});
		await expect
			.element(page.getByRole("alert"))
			.toHaveTextContent("Could not remove it.");
	});
});
