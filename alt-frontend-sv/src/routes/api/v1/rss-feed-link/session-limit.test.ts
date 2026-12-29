import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("$app/env/private", () => ({
	AUTH_HUB_INTERNAL_URL: "http://auth-hub.test",
	BACKEND_BASE_URL: "http://backend.test",
	BACKEND_REST_URL: "http://backend.test",
	BACKEND_CONNECT_URL: "http://backend.test",
}));

import { load } from "../../../(app)/settings/feeds/+page.server";
import { DELETE } from "./[id]/+server";
import { GET } from "./list/+server";
import { POST } from "./register/+server";

const CSRF = "csrf-value";

function readerRequest(method: string, body?: unknown) {
	return {
		request: new Request("http://localhost/", {
			method,
			headers: {
				cookie: "ory_kratos_session=reader",
				"X-CSRF-Token": CSRF,
			},
			...(body ? { body: JSON.stringify(body) } : {}),
		}),
		cookies: { get: () => CSRF },
		params: { id: "link-1" },
		locals: { backendToken: "token-from-the-hook" },
		fetch: globalThis.fetch,
	};
}

describe("managing feed links while auth-hub limits this session", () => {
	let backendTokens: (string | null)[] = [];

	beforeEach(() => {
		backendTokens = [];
		vi.spyOn(console, "warn").mockImplementation(() => {});
		vi.stubGlobal("fetch", async (input: string, init?: RequestInit) => {
			if (String(input).startsWith("http://auth-hub.test")) {
				return new Response("", { status: 429 });
			}
			if (String(input).endsWith("/v1/csrf-token")) {
				return Response.json({ csrf_token: "backend-csrf" });
			}
			backendTokens.push(new Headers(init?.headers).get("X-Alt-Backend-Token"));
			return Response.json([]);
		});
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		vi.restoreAllMocks();
	});

	it.each([
		["the settings page", () => load(readerRequest("GET") as never)],
		["the list", () => GET(readerRequest("GET") as never)],
		[
			"adding a link",
			() =>
				POST(
					readerRequest("POST", { url: "https://example.com/feed" }) as never,
				),
		],
		["deleting a link", () => DELETE(readerRequest("DELETE") as never)],
	])("%s uses the token of this request", async (_name, call) => {
		await call();

		expect(backendTokens).toEqual(["token-from-the-hook"]);
	});
});
