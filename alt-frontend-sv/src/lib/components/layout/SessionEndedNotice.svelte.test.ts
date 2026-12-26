import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { session } from "#lib/stores/session.svelte.js";

const { state } = vi.hoisted(() => ({
	state: {
		page: {
			url: new URL("http://localhost/today"),
			shallow: null as { url: URL } | null,
		},
	},
}));

vi.mock("$app/state", () => state);

import SessionEndedNotice from "./SessionEndedNotice.svelte";

describe("SessionEndedNotice", () => {
	beforeEach(() => {
		session.ended = false;
	});

	it("shows nothing while the session is alive", async () => {
		await render(SessionEndedNotice);

		await expect.element(page.getByRole("alert")).not.toBeInTheDocument();
	});

	it.each([
		["the screen that is open", null, "%2Ftoday"],
		[
			"the article that is open over it",
			{ url: new URL("http://localhost/articles/1") },
			"%2Farticles%2F1",
		],
	])("says what happened and leads back to %s", async (_, shallow, path) => {
		state.page.shallow = shallow;
		await render(SessionEndedNotice);

		session.ended = true;

		await expect
			.element(page.getByRole("alert").getByText("Your session has ended."))
			.toBeVisible();
		await expect
			.element(page.getByRole("link", { name: "Sign in" }))
			.toHaveAttribute("href", `/login?return_to=${path}`);
	});
});
