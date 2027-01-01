import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../routes/layout.css";
import Segmented from "./Segmented.svelte";

const options = [
	{ value: "connected", label: "Connected" },
	{ value: "apart", label: "Not connected" },
];

describe("Segmented", () => {
	it("names the group and marks the chosen one", async () => {
		await render(Segmented, {
			props: { label: "Is it connected?", options, value: "apart" },
		});
		await expect
			.element(page.getByRole("group", { name: "Is it connected?" }))
			.toBeVisible();
		await expect
			.element(page.getByRole("button", { name: "Not connected" }))
			.toHaveAttribute("aria-pressed", "true");
		await expect
			.element(page.getByRole("button", { name: "Connected", exact: true }))
			.toHaveAttribute("aria-pressed", "false");
	});

	it("gives a long word the width it needs when the row is narrow", async () => {
		const { container } = await render(Segmented, {
			props: {
				label: "Kind",
				value: "All",
				options: ["All", "Insight", "Question", "Counter", "Apply"].map(
					(label) => ({
						value: label,
						label,
					}),
				),
			},
		});
		// As narrow as the words allow, in whatever font this machine has.
		const group = page.getByRole("group").element() as HTMLElement;
		group.style.width = "min-content";
		const needed = Math.ceil(group.getBoundingClientRect().width);
		group.style.width = "";
		(container as HTMLElement).style.width = `${needed}px`;
		const buttons = page.getByRole("button").elements();
		for (const button of buttons) {
			expect(button.scrollWidth, button.textContent ?? "").toBeLessThanOrEqual(
				button.clientWidth,
			);
			expect(button.getBoundingClientRect().width).toBeGreaterThanOrEqual(44);
		}
		expect(container.scrollWidth).toBeLessThanOrEqual(needed);
	});

	it("reports the option that was pressed", async () => {
		const onchange = vi.fn();
		await render(Segmented, {
			props: { label: "View", options, value: undefined, onchange },
		});
		await page.getByRole("button", { name: "Not connected" }).click();
		expect(onchange).toHaveBeenCalledExactlyOnceWith("apart");
	});

	it("keeps the focus and ignores a press while it saves", async () => {
		const onchange = vi.fn();
		await render(Segmented, {
			props: { label: "View", options, value: "apart", busy: true, onchange },
		});
		const other = page.getByRole("button", { name: "Connected", exact: true });
		await expect.element(other).toHaveAttribute("aria-disabled", "true");
		const button = other.element() as HTMLButtonElement;
		button.focus();
		button.click();
		expect(document.activeElement).toBe(button);
		expect(onchange).not.toHaveBeenCalled();
	});

	it("does not answer the pointer while it is disabled", async () => {
		const view = await render(Segmented, {
			props: { label: "View", options, value: "connected" },
		});
		const other = page.getByRole("button", { name: "Not connected" });
		const color = () => getComputedStyle(other.element()).backgroundColor;
		await other.hover();
		await expect.poll(color).toBe("rgb(240, 237, 230)");
		await view.rerender({ disabled: true });
		await expect.poll(color).toBe("rgba(0, 0, 0, 0)");
	});

	it("paints your own judgement in pencil and a view in charcoal", async () => {
		const view = await render(Segmented, {
			props: { label: "View", options, value: "apart" },
		});
		const chosen = page.getByRole("button", { name: "Not connected" });
		expect(getComputedStyle(chosen.element()).backgroundColor).toBe(
			"rgb(26, 26, 26)",
		);
		await view.rerender({ yours: true });
		await expect
			.poll(() => getComputedStyle(chosen.element()).backgroundColor)
			.toBe("rgb(29, 79, 145)");
	});
});
