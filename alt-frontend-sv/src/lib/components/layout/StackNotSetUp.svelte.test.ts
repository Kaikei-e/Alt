import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

vi.mock("$app/navigation", () => ({ refreshAll: vi.fn() }));

import StackNotSetUp from "./StackNotSetUp.svelte";

describe("StackNotSetUp", () => {
	it("points to screens that open without the stack", async () => {
		await render(StackNotSetUp, { props: { stack: "recap" } });

		await expect
			.element(page.getByRole("heading", { level: 2, name: "Meanwhile" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: /^Takeaways/ }))
			.toHaveAttribute("href", "/knowledge/takeaways");
		await expect
			.element(page.getByRole("link", { name: /^Today/ }))
			.toHaveAttribute("href", "/today");
	});
});
