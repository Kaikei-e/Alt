import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("$app/env/private", () => ({
	AUTH_HUB_INTERNAL_URL: "http://auth-hub.test",
	BACKEND_REST_URL: "http://backend.test",
	BACKEND_CONNECT_URL: "http://backend.test",
}));

import { POST as markRead } from "./feeds/read/+server";
import { POST as generateRecap } from "./generate/recaps/3days/+server";
import { POST as generateCards } from "./generate/topic-cards/+server";
import { DELETE as deleteLink } from "./rss-feed-link/[id]/+server";
import { POST as importOpml } from "./rss-feed-link/import/opml/+server";
import { POST as registerLink } from "./rss-feed-link/register/+server";

const READER_CSRF = "issued-by-auth-hub";
const BACKEND_CSRF = "issued-by-alt-backend";

/** Behaves as alt-backend's CSRF middleware does: it accepts only a token it issued. */
function fakeBackend(issue: () => Response) {
	const writes: { path: string; token: string | null }[] = [];
	const backend = async (input: string | URL | Request, init?: RequestInit) => {
		const url = new URL(String(input));
		const headers = new Headers(init?.headers);
		if (headers.get("X-Alt-Backend-Token") !== "reader-jwt") {
			return new Response("", { status: 401 });
		}
		if (url.pathname === "/v1/csrf-token") return issue();
		writes.push({ path: url.pathname, token: headers.get("X-CSRF-Token") });
		return headers.get("X-CSRF-Token") === BACKEND_CSRF
			? Response.json({ imported: 1, job_id: "job-1" })
			: Response.json({ error: "csrf_token_missing" }, { status: 403 });
	};
	return { backend, writes };
}

function opmlForm() {
	const form = new FormData();
	form.append("file", new File(["<opml version='2.0'/>"], "feeds.opml"));
	return form;
}

function event(method: string, body: BodyInit | undefined, csrf: string) {
	return {
		request: new Request("http://localhost/", {
			method,
			headers: { "X-CSRF-Token": csrf },
			body,
		}),
		cookies: {
			get: (name: string) => (name === "csrf_token" ? READER_CSRF : undefined),
		},
		params: { id: "link-1" },
		locals: {
			session: { id: "session-1" },
			user: { id: "admin-1", traits: { role: "admin" } },
			backendToken: "reader-jwt",
		},
	} as never;
}

type Route = [
	name: string,
	path: string,
	call: (csrf: string) => Response | Promise<Response>,
];

const ROUTES: Route[] = [
	[
		"importing OPML",
		"/v1/rss-feed-link/import/opml",
		(csrf) => importOpml(event("POST", opmlForm(), csrf)),
	],
	[
		"generating the 3-day recap",
		"/v1/dashboard/generate/recaps/3days",
		(csrf) => generateRecap(event("POST", "{}", csrf)),
	],
	[
		"generating topic cards",
		"/v1/dashboard/generate/topic-cards",
		(csrf) => generateCards(event("POST", "{}", csrf)),
	],
	[
		"marking a feed read",
		"/v1/feeds/read",
		(csrf) =>
			markRead(
				event(
					"POST",
					JSON.stringify({ feed_url: "https://example.com/a" }),
					csrf,
				),
			),
	],
	[
		"registering a feed",
		"/v1/rss-feed-link/register",
		(csrf) =>
			registerLink(
				event(
					"POST",
					JSON.stringify({ url: "https://example.com/feed" }),
					csrf,
				),
			),
	],
	[
		"deleting a feed link",
		"/v1/rss-feed-link/link-1",
		(csrf) => deleteLink(event("DELETE", undefined, csrf)),
	],
];

describe("REST writes to alt-backend", () => {
	beforeEach(() => {
		vi.spyOn(console, "error").mockImplementation(() => {});
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		vi.restoreAllMocks();
	});

	it.each(ROUTES)(
		"%s carries a token alt-backend issued",
		async (_name, path, call) => {
			const { backend, writes } = fakeBackend(() =>
				Response.json({ csrf_token: BACKEND_CSRF }),
			);
			vi.stubGlobal("fetch", backend);

			const res = await call(READER_CSRF);

			expect(res.status).toBe(200);
			expect(writes).toEqual([{ path, token: BACKEND_CSRF }]);
		},
	);

	it.each(ROUTES)(
		"%s refuses another reader's token",
		async (_name, _path, call) => {
			const issue = vi.fn(() => Response.json({ csrf_token: BACKEND_CSRF }));
			const { backend, writes } = fakeBackend(issue);
			vi.stubGlobal("fetch", backend);

			const res = await call("issued-to-another-reader");

			expect(res.status).toBe(403);
			expect(issue).not.toHaveBeenCalled();
			expect(writes).toEqual([]);
		},
	);

	it.each(ROUTES)(
		"%s is not sent when no token can be had",
		async (_name, _path, call) => {
			const { backend, writes } = fakeBackend(
				() => new Response("", { status: 503 }),
			);
			vi.stubGlobal("fetch", backend);

			const res = await call(READER_CSRF);

			expect(res.status).toBeGreaterThanOrEqual(500);
			expect(writes).toEqual([]);
		},
	);
});
