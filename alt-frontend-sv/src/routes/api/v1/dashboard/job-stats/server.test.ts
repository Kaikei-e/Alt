import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("$app/env/private", () => ({
	RECAP_WORKER_BASE_URL: "http://recap-worker.test",
	AUTH_HUB_INTERNAL_URL: "http://auth-hub:8888",
	BACKEND_REST_URL: "http://backend.test",
	BACKEND_CONNECT_URL: "http://backend.test",
}));

const { getBackendToken } = vi.hoisted(() => ({
	getBackendToken: vi.fn(),
}));

vi.mock("#lib/api.js", () => ({
	getBackendToken,
}));

import { GET } from "./+server";

function makeEvent(opts: { locals?: Partial<App.Locals> } = {}) {
	const fullUrl = "http://localhost/api/v1/dashboard/job-stats";
	return {
		request: new Request(fullUrl),
		url: new URL(fullUrl),
		locals: {
			backendToken: "backend-token",
			user: {
				id: "admin-1",
				traits: { role: "admin" },
			} as unknown as App.Locals["user"],
			...opts.locals,
		},
	} as unknown as Parameters<typeof GET>[0];
}

describe("GET /api/v1/dashboard/job-stats", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		getBackendToken.mockResolvedValue("backend-token");
		vi.stubGlobal(
			"fetch",
			vi.fn().mockResolvedValue(
				new Response(JSON.stringify({ total_jobs_24h: 1 }), {
					status: 200,
					headers: { "Content-Type": "application/json" },
				}),
			),
		);
	});

	it("returns 403 and does not call fetch when locals.user.traits is missing", async () => {
		const res = await GET(
			makeEvent({
				locals: {
					user: { id: "user-1" } as unknown as App.Locals["user"],
				},
			}),
		);

		expect(res.status).toBe(403);
		expect(fetch).not.toHaveBeenCalled();
	});

	it("returns 403 and does not call fetch for non-admin users", async () => {
		const res = await GET(
			makeEvent({
				locals: {
					user: {
						id: "user-1",
						traits: { role: "user" },
					} as unknown as App.Locals["user"],
				},
			}),
		);

		expect(res.status).toBe(403);
		expect(fetch).not.toHaveBeenCalled();
	});

	it("routes through the BFF without calling recap-worker", async () => {
		const res = await GET(makeEvent());

		expect(res.status).toBe(200);
		expect(fetch).toHaveBeenCalledTimes(1);
		const calledUrl = String(vi.mocked(fetch).mock.calls[0]?.[0] ?? "");
		expect(calledUrl).not.toContain("recap-worker");
		expect(calledUrl).toBe("http://backend.test/v1/dashboard/job-stats");
	});
});
