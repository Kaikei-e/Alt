import { describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import Page from "./+page.svelte";

describe("Error page", () => {
	it("says that the sign-in page expired and leads back to it", async () => {
		await render(Page, {
			data: { errorId: null, registrationClosed: false, expired: true },
		} as never);

		await expect
			.element(page.getByText("This page has expired. Please start again."))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Go to Login Page" }))
			.toBeInTheDocument();
	});
});
