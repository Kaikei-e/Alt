import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("$app/env", () => ({
	building: false,
	browser: false,
	dev: false,
	version: "test",
}));

// Expose only BFF routing env vars; the frontend must no longer read
// SOVEREIGN_METRICS_URL or SOVEREIGN_ADMIN_* variables or token files.
vi.mock("$app/env/private", () => ({
	BACKEND_REST_URL: "http://bff.test:9250",
	BACKEND_CONNECT_URL: "http://bff-connect.test:9250",
	AUTH_HUB_INTERNAL_URL: "http://auth-hub:8888",
}));

import * as sovereignAdminModule from "#lib/server/sovereign-admin.js";
import { variables } from "../../../../../env";
import { GET, POST } from "./+server";

const SNAPSHOT_WIRE = {
	snapshot_id: "550e8400-e29b-41d4-a716-446655440000",
	snapshot_type: "full",
	projection_version: 3,
	projector_build_ref: "sha-9f2c1ab",
	schema_version: "00042",
	snapshot_at: "2026-08-11T02:15:00Z",
	event_seq_boundary: 918442,
	snapshot_data_path:
		"/var/lib/knowledge-sovereign/snapshots/snapshot_20260811_021500",
	items_row_count: 15234,
	items_checksum: "sha256:6f1d0c9a5b2e4d7f8a3c1b0e9d2f4a6c",
	digest_row_count: 30,
	digest_checksum: "sha256:1a2b3c4d5e6f708192a3b4c5d6e7f809",
	recall_row_count: 512,
	recall_checksum: "sha256:9e8d7c6b5a4f3e2d1c0b9a8f7e6d5c4b",
	created_at: "2026-08-11T02:15:07Z",
	status: "valid",
};

const BFF_GET_BODIES: Record<string, unknown> = {
	"/v1/dashboard/sovereign/storage/stats": {
		tables: [
			{
				name: "knowledge_events",
				row_count: 918442,
				total_size: "760 MB",
				total_bytes: 796917760,
				is_partitioned: true,
			},
		],
	},
	"/v1/dashboard/sovereign/snapshots/list": { snapshots: [SNAPSHOT_WIRE] },
	"/v1/dashboard/sovereign/snapshots/latest": SNAPSHOT_WIRE,
	"/v1/dashboard/sovereign/retention/status": { logs: [] },
	"/v1/dashboard/sovereign/retention/eligible": { partitions: [] },
};

function makeGetEvent(
	opts: { role?: string; backendToken?: string | null } = {},
) {
	const role = opts.role ?? "admin";
	const backendToken =
		"backendToken" in opts ? opts.backendToken : "admin-jwt-token";
	return {
		request: new Request(
			"http://localhost/api/admin/knowledge-home/sovereign",
			{ method: "GET" },
		),
		locals: {
			user: { traits: { role } },
			backendToken,
		},
	} as unknown as Parameters<typeof GET>[0];
}

function makePostEvent(
	body: unknown,
	opts: { role?: string; backendToken?: string | null; csrf?: string } = {},
) {
	const role = opts.role ?? "admin";
	const backendToken =
		"backendToken" in opts ? opts.backendToken : "admin-jwt-token";
	const csrf = opts.csrf ?? "expected-csrf";
	return {
		request: new Request(
			"http://localhost/api/admin/knowledge-home/sovereign",
			{
				method: "POST",
				headers: {
					"Content-Type": "application/json",
					"X-CSRF-Token": csrf,
				},
				body: JSON.stringify(body),
			},
		),
		locals: {
			user: { traits: { role } },
			backendToken,
		},
		cookies: {
			get: (name: string) => (name === "csrf_token" ? csrf : undefined),
		},
	} as unknown as Parameters<typeof POST>[0];
}

function headerOf(init: RequestInit | undefined, name: string): string | null {
	if (!init?.headers) return null;
	return new Headers(init.headers).get(name);
}

describe("sovereign admin server route — BFF routing and secret removal", () => {
	beforeEach(() => {
		vi.unstubAllGlobals();
		vi.restoreAllMocks();
	});

	it("GET routes all 5 admin reads through BFF with X-Alt-Backend-Token and no sovereign Bearer token", async () => {
		const fetchMock = vi.fn((url: string, _init?: RequestInit) => {
			const parsed = new URL(url);
			const body = BFF_GET_BODIES[parsed.pathname];
			if (parsed.origin !== "http://bff.test:9250" || body === undefined) {
				return Promise.resolve(
					new Response(JSON.stringify({ error: "unexpected target" }), {
						status: 404,
					}),
				);
			}
			return Promise.resolve(
				new Response(JSON.stringify(body), {
					status: 200,
					headers: { "Content-Type": "application/json" },
				}),
			);
		});
		vi.stubGlobal("fetch", fetchMock);

		const res = await GET(makeGetEvent());

		expect(res.status).toBe(200);
		expect(fetchMock).toHaveBeenCalledTimes(5);
		const calledUrls = fetchMock.mock.calls.map(([u]) => String(u)).sort();
		expect(calledUrls).toEqual([
			"http://bff.test:9250/v1/dashboard/sovereign/retention/eligible",
			"http://bff.test:9250/v1/dashboard/sovereign/retention/status",
			"http://bff.test:9250/v1/dashboard/sovereign/snapshots/latest",
			"http://bff.test:9250/v1/dashboard/sovereign/snapshots/list",
			"http://bff.test:9250/v1/dashboard/sovereign/storage/stats",
		]);
		for (const [, init] of fetchMock.mock.calls) {
			expect(
				headerOf(init as RequestInit | undefined, "X-Alt-Backend-Token"),
			).toBe("admin-jwt-token");
			expect(
				headerOf(init as RequestInit | undefined, "Authorization"),
			).toBeNull();
		}
	});

	it("GET returns 401 when locals.backendToken is absent without calling fetch", async () => {
		const fetchMock = vi.fn();
		vi.stubGlobal("fetch", fetchMock);

		const res = await GET(makeGetEvent({ backendToken: null }));

		expect(res.status).toBe(401);
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it("POST create_snapshot calls BFF /v1/dashboard/sovereign/snapshots/create with X-Alt-Backend-Token", async () => {
		const fetchMock = vi.fn((_url: string, _init?: RequestInit) =>
			Promise.resolve(
				new Response(JSON.stringify(SNAPSHOT_WIRE), {
					status: 200,
					headers: { "Content-Type": "application/json" },
				}),
			),
		);
		vi.stubGlobal("fetch", fetchMock);

		const res = await POST(makePostEvent({ action: "create_snapshot" }));

		expect(res.status).toBe(200);
		expect(fetchMock).toHaveBeenCalledTimes(1);
		const [calledUrl, init] = fetchMock.mock.calls[0] ?? [];
		expect(calledUrl).toBe(
			"http://bff.test:9250/v1/dashboard/sovereign/snapshots/create",
		);
		expect((init as RequestInit | undefined)?.method).toBe("POST");
		expect(
			headerOf(init as RequestInit | undefined, "X-Alt-Backend-Token"),
		).toBe("admin-jwt-token");
		expect(
			headerOf(init as RequestInit | undefined, "Authorization"),
		).toBeNull();
	});

	it("POST run_retention calls BFF /v1/dashboard/sovereign/retention/run with dry_run body and X-Alt-Backend-Token", async () => {
		const fetchMock = vi.fn((_url: string, _init?: RequestInit) =>
			Promise.resolve(
				new Response(JSON.stringify({ dry_run: true, actions: [] }), {
					status: 200,
					headers: { "Content-Type": "application/json" },
				}),
			),
		);
		vi.stubGlobal("fetch", fetchMock);

		const res = await POST(
			makePostEvent({ action: "run_retention", dry_run: true }),
		);

		expect(res.status).toBe(200);
		expect(fetchMock).toHaveBeenCalledTimes(1);
		const [calledUrl, init] = fetchMock.mock.calls[0] ?? [];
		expect(calledUrl).toBe(
			"http://bff.test:9250/v1/dashboard/sovereign/retention/run",
		);
		expect((init as RequestInit | undefined)?.method).toBe("POST");
		expect(JSON.parse(String((init as RequestInit | undefined)?.body))).toEqual(
			{ dry_run: true },
		);
		expect(
			headerOf(init as RequestInit | undefined, "X-Alt-Backend-Token"),
		).toBe("admin-jwt-token");
		expect(
			headerOf(init as RequestInit | undefined, "Authorization"),
		).toBeNull();
	});

	it("POST returns 401 when locals.backendToken is absent without calling fetch", async () => {
		const fetchMock = vi.fn();
		vi.stubGlobal("fetch", fetchMock);

		const res = await POST(
			makePostEvent({ action: "create_snapshot" }, { backendToken: null }),
		);

		expect(res.status).toBe(401);
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it("removes sovereign env vars and startup token verification from alt-frontend-sv", () => {
		expect("verifySovereignAdminAuth" in sovereignAdminModule).toBe(false);
		expect("SOVEREIGN_METRICS_URL" in variables).toBe(false);
		expect("SOVEREIGN_ADMIN_AUTH" in variables).toBe(false);
		expect("SOVEREIGN_ADMIN_TOKEN_FILE" in variables).toBe(false);
		expect("SOVEREIGN_ADMIN_TOKEN" in variables).toBe(false);
	});
});
