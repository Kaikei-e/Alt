import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

import "../../../routes/layout.css";
import MobileBottomNav from "#lib/components/mobile/MobileBottomNav.svelte";
import Toast from "./Toast.svelte";

const items = [{ id: "t-1", kind: "error" as const, message: "It failed." }];

describe("Toast", () => {
	it.each([360, 390])("sits above the bottom nav at %ipx", async (width) => {
		await page.viewport(width, 800);
		await render(MobileBottomNav, { props: { pathname: "/feeds" } });
		await render(Toast, { props: { items, onDismiss: vi.fn() } });

		const toast = page.getByRole("alert").element().getBoundingClientRect();
		const nav = page
			.getByRole("navigation", { name: "Main navigation" })
			.element()
			.getBoundingClientRect();
		expect(toast.bottom).toBeLessThanOrEqual(nav.top);
	});

	it("keeps to the bottom corner where there is no bottom nav", async () => {
		await page.viewport(1280, 800);
		await render(Toast, { props: { items, onDismiss: vi.fn() } });

		const toast = page.getByRole("alert").element().getBoundingClientRect();
		expect(800 - toast.bottom).toBeLessThanOrEqual(24);
	});
});
