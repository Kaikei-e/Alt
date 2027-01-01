import { expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../../../routes/layout.css";
import SystemLoader from "./SystemLoader.svelte";

it("waits with one dot and words, not with a turning wheel", async () => {
	const { container } = await render(SystemLoader);
	await expect
		.element(page.getByRole("status"))
		.toHaveTextContent("Loading Alt…");
	expect(container.querySelector("svg, .animate-spin")).toBeNull();
	expect(
		getComputedStyle(page.getByRole("status").element()).animationDelay,
	).toBe("0.4s");
});
