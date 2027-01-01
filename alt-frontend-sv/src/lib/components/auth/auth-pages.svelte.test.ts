// The four screens before sign-in draw what Kratos hands them; node names and message shapes are Kratos's own.
import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

vi.mock("$app/paths", () => ({ resolve: (path: string) => `/${path}` }));

import AuthLogin from "../../../routes/auth/login/+page.svelte";
import ErrorPage from "../../../routes/error/+page.svelte";
import Register from "../../../routes/register/+page.svelte";

const node = (
	name: string,
	type: string,
	value = "",
	messages: { id: number; text: string; type: string }[] = [],
) => ({
	type: "input",
	group: name === "csrf_token" ? "default" : "password",
	attributes: { name, type, value, node_type: "input" },
	messages,
	meta: {},
});

const flow = (
	identifier: string,
	messages: { id: number; text: string; type: string }[] = [],
	passwordMessages: { id: number; text: string; type: string }[] = [],
) => ({
	ui: {
		action: "https://kratos.example/self-service/login?flow=f1",
		method: "POST",
		nodes: [
			node("csrf_token", "hidden", "token-1"),
			node(identifier, "email", "reader@example.com"),
			node("password", "password", "", passwordMessages),
		],
		messages,
	},
});

const field = (name: string) =>
	document.querySelector<HTMLInputElement>(`input[name="${name}"]`);

describe.each([
	[
		"Log in",
		AuthLogin,
		"identifier",
		"Log in",
		"Create an account",
		"/register",
	],
	[
		"Create your account",
		Register,
		"traits.email",
		"Create account",
		"Log in instead",
		"/login",
	],
] as const)("%s", (heading, Screen, identifier, submit, other, href) => {
	it("posts the fields of the flow it was given, as they were", async () => {
		await render(Screen, {
			props: { data: { flow: flow(identifier) } } as never,
		});

		await expect
			.element(page.getByRole("heading", { level: 1, name: heading }))
			.toBeInTheDocument();
		const form = document.querySelector("form");
		expect(form?.getAttribute("action")).toBe(
			"https://kratos.example/self-service/login?flow=f1",
		);
		expect(form?.getAttribute("method")).toBe("post");
		expect(field("csrf_token")?.value).toBe("token-1");
		expect(field("method")?.value).toBe("password");
		expect(field(identifier)?.value).toBe("reader@example.com");
		await expect
			.element(page.getByLabelText("Password"))
			.toHaveAttribute("name", "password");
		await expect
			.element(page.getByRole("button", { name: submit }))
			.toHaveAttribute("type", "submit");
		await expect
			.element(page.getByRole("link", { name: other }))
			.toHaveAttribute("href", href);
	});

	it("puts what is wrong with a field under it, and the rest in a notice", async () => {
		await render(Screen, {
			props: {
				data: {
					flow: flow(
						identifier,
						[
							{
								id: 4000006,
								text: "The provided credentials are invalid.",
								type: "error",
							},
						],
						[
							{
								id: 4000032,
								text: "The password must be at least 8 characters long.",
								type: "error",
							},
						],
					),
				},
			} as never,
		});

		await expect
			.element(page.getByLabelText("Password"))
			.toHaveAccessibleDescription(
				expect.stringContaining("at least 8 characters long."),
			);
		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("The provided credentials are invalid.");
	});
});

describe("the sign-in error screen", () => {
	it("says what could not be done and leads back", async () => {
		await render(ErrorPage, {
			props: { data: { errorId: "err-1", registrationClosed: false } } as never,
		});

		await expect
			.element(
				page.getByRole("heading", { level: 1, name: "Could not sign you in" }),
			)
			.toBeInTheDocument();
		await expect.element(page.getByText("err-1")).toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Log in" }))
			.toHaveAttribute("href", "/login");
		await expect
			.element(page.getByRole("link", { name: "Go to Home" }))
			.toBeInTheDocument();
	});

	it("says registration is closed, with no error to report", async () => {
		await render(ErrorPage, {
			props: { data: { errorId: "err-1", registrationClosed: true } } as never,
		});

		await expect
			.element(
				page.getByRole("heading", { level: 1, name: "Registration is closed" }),
			)
			.toBeInTheDocument();
		expect(page.getByText("err-1").elements()).toHaveLength(0);
	});
});
