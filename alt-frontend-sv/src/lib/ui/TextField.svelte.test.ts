import { describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../routes/layout.css";
import TextField from "./TextField.svelte";

describe("TextField", () => {
	it("is named by its label, not by a placeholder", async () => {
		await render(TextField, {
			props: { label: "Feed URL", type: "url", name: "url" },
		});
		const field = page.getByRole("textbox", { name: "Feed URL" });
		await expect.element(field).toHaveAttribute("type", "url");
		await expect.element(field).toHaveAttribute("name", "url");
		const style = getComputedStyle(field.element());
		expect(style.fontSize).toBe("16px");
		expect(style.borderTopColor).toBe("rgb(26, 26, 26)");
		expect(field.element().getBoundingClientRect().height).toBeGreaterThan(47);
	});

	it("keeps its name when the screen's heading already shows it", async () => {
		await render(TextField, {
			props: { label: "Words to search for", hideLabel: true },
		});
		await expect
			.element(page.getByRole("textbox", { name: "Words to search for" }))
			.toBeVisible();
		const label = page.getByText("Words to search for").element();
		expect(label.getBoundingClientRect().width).toBeLessThanOrEqual(1);
		// Beside a button it has to start where the button does.
		const input = page.getByRole("textbox").element();
		const field = input.parentElement as HTMLElement;
		field.style.display = "flow-root";
		expect(input.getBoundingClientRect().top).toBe(
			field.getBoundingClientRect().top,
		);
	});

	it("explains above the field, and says what fixes it below", async () => {
		const view = await render(TextField, {
			props: { label: "Title", hint: "Up to 200 characters." },
		});
		const field = page.getByRole("textbox", { name: "Title" });
		await expect
			.element(field)
			.toHaveAccessibleDescription("Up to 200 characters.");
		await view.rerender({ error: "Give the report a title." });
		await expect
			.element(field)
			.toHaveAccessibleDescription(
				"Up to 200 characters. Give the report a title.",
			);
		const top = (text: string) =>
			page.getByText(text).element().getBoundingClientRect().top;
		const input = field.element().getBoundingClientRect().top;
		expect(top("Up to 200 characters.")).toBeLessThan(input);
		expect(top("Give the report a title.")).toBeGreaterThan(input);
		await expect.element(field).toHaveAttribute("aria-invalid", "true");
	});

	it("takes several lines when asked", async () => {
		await render(TextField, {
			props: {
				label: "Your question",
				multiline: true,
				rows: 3,
				value: "Why?",
			},
		});
		const field = page.getByRole("textbox", { name: "Your question" });
		expect(field.element().tagName).toBe("TEXTAREA");
		await expect.element(field).toHaveValue("Why?");
	});
});
