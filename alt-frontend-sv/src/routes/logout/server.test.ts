import { beforeEach, describe, expect, it, vi } from "vitest";

const { invalidateSessionCache, createBrowserLogoutFlow } = vi.hoisted(() => ({
	invalidateSessionCache: vi.fn(),
	createBrowserLogoutFlow: vi.fn(),
}));

vi.mock("#lib/server/auth-middleware.js", () => ({
	invalidateSessionCache,
}));

vi.mock("#lib/ory.js", () => ({
	ory: { createBrowserLogoutFlow },
}));

import { POST } from "./+server";

function makeRequestEvent(
	cookieHeader: string | null,
	session: { id: string } | null = { id: "session-1" },
) {
	const headers = new Headers();
	if (cookieHeader) headers.set("cookie", cookieHeader);
	return {
		request: new Request("http://localhost/logout", {
			method: "POST",
			headers,
		}),
		locals: { session },
	} as unknown as Parameters<typeof POST>[0];
}

describe("POST /logout", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		createBrowserLogoutFlow.mockResolvedValue({
			data: { logout_url: "http://kratos.test/logout" },
		});
	});

	it("invalidates the session cache for the presented cookie before redirecting to the logout flow", async () => {
		const cookieHeader = "ory_kratos_session=to-be-logged-out";

		await expect(POST(makeRequestEvent(cookieHeader))).rejects.toMatchObject({
			status: 303,
		});

		expect(invalidateSessionCache).toHaveBeenCalledWith(cookieHeader);
		expect(invalidateSessionCache).toHaveBeenCalledTimes(1);
	});

	it("does not attempt to invalidate the cache when there is no cookie header", async () => {
		await expect(POST(makeRequestEvent(null))).rejects.toMatchObject({
			status: 303,
		});

		expect(invalidateSessionCache).not.toHaveBeenCalled();
	});

	it("still revokes flow if auth-hub invalidateSessionCache throws 500", async () => {
		const cookieHeader = "ory_kratos_session=to-be-logged-out";
		invalidateSessionCache.mockRejectedValueOnce(
			new Error("auth-hub 500 error"),
		);

		await expect(POST(makeRequestEvent(cookieHeader))).rejects.toMatchObject({
			status: 303,
		});

		expect(invalidateSessionCache).toHaveBeenCalledWith(cookieHeader);
		expect(createBrowserLogoutFlow).toHaveBeenCalled();
	});

	it("logs the reader out even when their session could not be checked", async () => {
		await expect(
			POST(makeRequestEvent("ory_kratos_session=to-be-logged-out", null)),
		).rejects.toMatchObject({
			status: 303,
			location: "http://kratos.test/logout",
		});
	});

	it("sends a reader whose session is already over to the login page", async () => {
		createBrowserLogoutFlow.mockRejectedValueOnce(
			Object.assign(new Error("Request failed with status code 401"), {
				response: { status: 401 },
			}),
		);

		await expect(
			POST(makeRequestEvent("ory_kratos_session=expired", null)),
		).rejects.toMatchObject({ status: 303, location: "/login" });
	});

	it("does not spend auth-hub's shared limit on a cookie Kratos refuses", async () => {
		createBrowserLogoutFlow.mockRejectedValueOnce(
			Object.assign(new Error("Request failed with status code 401"), {
				response: { status: 401 },
			}),
		);

		await expect(
			POST(makeRequestEvent("ory_kratos_session=made-up", null)),
		).rejects.toMatchObject({ status: 303, location: "/login" });

		expect(invalidateSessionCache).not.toHaveBeenCalled();
	});

	it("returns 500 if flow creation fails (no false OK)", async () => {
		const cookieHeader = "ory_kratos_session=to-be-logged-out";
		createBrowserLogoutFlow.mockRejectedValueOnce(
			new Error("kratos 500 error"),
		);

		const response = await POST(makeRequestEvent(cookieHeader));

		expect(response).toBeInstanceOf(Response);
		expect(response.status).toBe(500);
	});
});
