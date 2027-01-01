import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { goto } from "$app/navigation";

const { pageState } = vi.hoisted(() => {
	const value: { data: { userRole?: string } } = {
		data: { userRole: "user" },
	};
	return {
		pageState: {
			get data() {
				return value.data;
			},
			set data(next: { userRole?: string }) {
				value.data = next;
			},
		},
	};
});

vi.mock("$app/state", () => ({ page: pageState }));

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
}));

import Page from "./+page.svelte";

// An iPad Air is 820x1180 upright; rotated it is 1180 wide, past the 64rem
// breakpoint. Both orientations are the same tablet, so a rotation must not
// leave the reader anywhere they cannot get out of.
const PORTRAIT = { width: 820, height: 1180 };
const LANDSCAPE = { width: 1180, height: 820 };

/** The media query listener fires off a browser event, so yield a frame. */
async function settle() {
	await new Promise((resolve) => setTimeout(resolve, 50));
}

describe("Menu page", () => {
	beforeEach(() => {
		pageState.data = { userRole: "user" };
		vi.mocked(goto).mockReset();
		vi.mocked(goto).mockImplementation(async () => {});
	});

	it("hands a desktop arrival over to /feeds, where the sidebar carries the same links", async () => {
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await settle();

		expect(goto).toHaveBeenCalledWith("/feeds", { replace: true });
	});

	it("keeps the menu readable when the tablet is rotated into landscape", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await expect
			.element(page.getByRole("heading", { name: "Menu" }))
			.toBeInTheDocument();

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle();

		// The desktop branch used to be an empty `<div>` whose only escape was
		// the `onMount` redirect — and `onMount` does not run again for a
		// rotation, so the reader was left staring at a white screen.
		await expect
			.element(page.getByRole("heading", { name: "Menu" }))
			.toBeInTheDocument();
	});

	it("does not navigate just because the tablet was rotated", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle();
		expect(goto).not.toHaveBeenCalled();

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle();

		// Turning a phone is not an arrival. A `goto` in an `$effect` would fire
		// here, and would also yank a desktop reader away every time a window
		// was dragged across 64rem.
		expect(goto).not.toHaveBeenCalled();
	});

	it("hides the Admin section when userRole is not admin", async () => {
		pageState.data = { userRole: "user" };
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);

		await expect
			.element(page.getByRole("heading", { name: "Menu" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("heading", { name: "Admin" }))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Knowledge Home Admin" }))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "System Monitor" }))
			.not.toBeInTheDocument();
	});

	it("renders the Admin section when userRole is admin", async () => {
		pageState.data = { userRole: "admin" };
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);

		await expect
			.element(page.getByRole("heading", { name: "Admin" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Knowledge Home Admin" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "System Monitor" }))
			.toBeInTheDocument();
	});
});
