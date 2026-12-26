import { beforeEach, describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { session } from "#lib/stores/session.svelte.js";
import SessionEndedNotice from "./SessionEndedNotice.svelte";

describe("SessionEndedNotice", () => {
	beforeEach(() => {
		session.ended = false;
	});

	it("shows nothing while the session is alive", async () => {
		await render(SessionEndedNotice);

		await expect.element(page.getByRole("alert")).not.toBeInTheDocument();
	});

	it("says what happened and leads back to the screen that is open", async () => {
		await render(SessionEndedNotice);

		session.ended = true;

		await expect
			.element(page.getByRole("alert"))
			.toHaveTextContent("Your session has ended.");
		await expect
			.element(page.getByRole("link", { name: "Sign in" }))
			.toHaveAttribute(
				"href",
				`/login?return_to=${encodeURIComponent(location.pathname)}`,
			);
	});
});
