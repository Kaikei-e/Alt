import { beforeEach, describe, expect, it, vi } from "vitest";

const envMock = vi.hoisted(() => ({
	BACKEND_REST_URL: "http://backend-rest.test",
	BACKEND_CONNECT_URL: "http://backend-connect.test",
}));

vi.mock("$app/env/private", () => ({
	get BACKEND_REST_URL() {
		return envMock.BACKEND_REST_URL;
	},
	get BACKEND_CONNECT_URL() {
		return envMock.BACKEND_CONNECT_URL;
	},
}));

const { getBackendToken } = vi.hoisted(() => ({
	getBackendToken: vi.fn(),
}));

vi.mock("#lib/api.js", () => ({
	getBackendToken,
}));

import { proxyDashboardGet } from "./dashboard-proxy";

describe("proxyDashboardGet", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		envMock.BACKEND_REST_URL = "http://backend-rest.test";
		envMock.BACKEND_CONNECT_URL = "http://backend-connect.test";
	});

	it("returns 401 Unauthorized without calling fetch when backend token is missing", async () => {
		getBackendToken.mockResolvedValue(null);
		const fetchMock = vi.fn();
		vi.stubGlobal("fetch", fetchMock);

		const res = await proxyDashboardGet(
			"http://recap-worker:9005",
			"/v1/dashboard/job-progress",
			{
				request: new Request("http://localhost/api/v1/dashboard/job-progress"),
				url: new URL("http://localhost/api/v1/dashboard/job-progress"),
				locals: {
					user: {
						id: "admin-1",
						traits: { role: "admin" },
					} as unknown as App.Locals["user"],
				},
			},
		);

		expect(res.status).toBe(401);
		expect(await res.json()).toEqual({ error: "Unauthorized" });
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it("reuses event.locals.backendToken without calling getBackendToken", async () => {
		const fetchMock = vi.fn().mockResolvedValue(
			new Response(JSON.stringify({ ok: true }), {
				status: 200,
				headers: { "Content-Type": "application/json" },
			}),
		);
		vi.stubGlobal("fetch", fetchMock);

		const res = await proxyDashboardGet("", "/v1/dashboard/overview", {
			request: new Request("http://localhost/api/v1/dashboard/overview"),
			url: new URL("http://localhost/api/v1/dashboard/overview"),
			locals: {
				backendToken: "locals-jwt",
				user: {
					id: "admin-1",
					traits: { role: "admin" },
				} as unknown as App.Locals["user"],
			},
		});

		expect(res.status).toBe(200);
		expect(getBackendToken).not.toHaveBeenCalled();
		const [calledUrl, init] = fetchMock.mock.calls[0] ?? [];
		expect(calledUrl).toBe("http://backend-rest.test/v1/dashboard/overview");
		expect(
			(init?.headers as Record<string, string> | undefined)?.[
				"X-Alt-Backend-Token"
			],
		).toBe("locals-jwt");
	});

	it("forwards request with X-Alt-Backend-Token when token is fetched via getBackendToken", async () => {
		getBackendToken.mockResolvedValue("valid-jwt");
		const fetchMock = vi.fn().mockResolvedValue(
			new Response(JSON.stringify({ ok: true }), {
				status: 200,
				headers: { "Content-Type": "application/json" },
			}),
		);
		vi.stubGlobal("fetch", fetchMock);

		const res = await proxyDashboardGet(
			"http://recap-worker:9005",
			"/v1/dashboard/job-stats",
			{
				request: new Request("http://localhost/api/v1/dashboard/job-stats", {
					headers: { cookie: "ory_kratos_session=abc" },
				}),
				url: new URL(
					"http://localhost/api/v1/dashboard/job-stats?window=3600&ignored=1",
				),
				locals: {
					user: {
						id: "admin-1",
						traits: { role: "admin" },
					} as unknown as App.Locals["user"],
				},
			},
			{ allowedParams: ["window"] },
		);

		expect(res.status).toBe(200);
		expect(await res.json()).toEqual({ ok: true });
		expect(fetchMock).toHaveBeenCalledTimes(1);
		const [calledUrl, init] = fetchMock.mock.calls[0] ?? [];
		expect(calledUrl).toBe(
			"http://recap-worker:9005/v1/dashboard/job-stats?window=3600",
		);
		expect(
			(init?.headers as Record<string, string> | undefined)?.[
				"X-Alt-Backend-Token"
			],
		).toBe("valid-jwt");
	});

	it("returns 403 Forbidden without calling fetch when locals.user is missing", async () => {
		const fetchMock = vi.fn();
		vi.stubGlobal("fetch", fetchMock);

		const res = await proxyDashboardGet("", "/v1/dashboard/overview", {
			request: new Request("http://localhost/api/v1/dashboard/overview"),
			url: new URL("http://localhost/api/v1/dashboard/overview"),
			locals: { backendToken: "locals-jwt" },
		});

		expect(res.status).toBe(403);
		expect(await res.json()).toEqual({ error: "Forbidden" });
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it("returns 403 Forbidden without calling fetch when locals.user.traits is missing", async () => {
		const fetchMock = vi.fn();
		vi.stubGlobal("fetch", fetchMock);

		const res = await proxyDashboardGet("", "/v1/dashboard/overview", {
			request: new Request("http://localhost/api/v1/dashboard/overview"),
			url: new URL("http://localhost/api/v1/dashboard/overview"),
			locals: {
				backendToken: "locals-jwt",
				user: { id: "user-1" } as unknown as App.Locals["user"],
			},
		});

		expect(res.status).toBe(403);
		expect(await res.json()).toEqual({ error: "Forbidden" });
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it("returns 403 Forbidden without calling fetch when role is not admin", async () => {
		const fetchMock = vi.fn();
		vi.stubGlobal("fetch", fetchMock);

		const res = await proxyDashboardGet("", "/v1/dashboard/overview", {
			request: new Request("http://localhost/api/v1/dashboard/overview"),
			url: new URL("http://localhost/api/v1/dashboard/overview"),
			locals: {
				backendToken: "locals-jwt",
				user: {
					id: "user-1",
					traits: { role: "user" },
				} as unknown as App.Locals["user"],
			},
		});

		expect(res.status).toBe(403);
		expect(await res.json()).toEqual({ error: "Forbidden" });
		expect(fetchMock).not.toHaveBeenCalled();
	});
});
