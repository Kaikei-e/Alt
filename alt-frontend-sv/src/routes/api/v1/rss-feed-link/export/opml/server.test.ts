import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("$app/env/private", () => ({
	BACKEND_REST_URL: "http://backend.test",
	BACKEND_CONNECT_URL: "http://backend.test",
}));

vi.mock("#lib/server/auth.js", () => ({
	getBackendToken: vi.fn(),
}));

import { getBackendToken } from "#lib/server/auth.js";
import { GET } from "./+server";

const makeRequestEvent = () =>
	({
		request: new Request("http://localhost/api/v1/rss-feed-link/export/opml"),
	}) as Parameters<typeof GET>[0];

describe("GET /api/v1/rss-feed-link/export/opml", () => {
	beforeEach(() => {
		vi.restoreAllMocks();
		vi.mocked(getBackendToken).mockResolvedValue("token");
	});

	it("does not leak error messages to the client when fetch throws", async () => {
		const consoleError = vi
			.spyOn(console, "error")
			.mockImplementation(() => {});
		const secret = "internal stack trace with /var/www/app.js:42";
		vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new Error(secret)));

		const res = await GET(makeRequestEvent());

		expect(res.status).toBe(500);
		const body = await res.json();
		expect(body).toEqual({ error: "Export failed" });
		expect(JSON.stringify(body)).not.toContain(secret);
		expect(consoleError).toHaveBeenCalled();
	});

	it("puts a time limit on the backend call and keeps the list out of shared caches", async () => {
		const fetchMock = vi.fn(
			async (_url: string, _init?: RequestInit) => new Response("<opml/>"),
		);
		vi.stubGlobal("fetch", fetchMock);

		const res = await GET(makeRequestEvent());

		expect(res.headers.get("cache-control")).toBe("private, no-store");
		expect(fetchMock.mock.calls[0]?.[1]?.signal).toBeInstanceOf(AbortSignal);
	});

	it("does not leak upstream error body on non-OK responses", async () => {
		vi.stubGlobal(
			"fetch",
			vi.fn().mockResolvedValue(
				new Response("stack: /internal/path/handler.go:128", {
					status: 503,
				}),
			),
		);

		const res = await GET(makeRequestEvent());

		expect(res.status).toBe(503);
		const body = await res.json();
		expect(body).toEqual({ error: "Export failed" });
	});
});
