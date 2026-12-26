import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("$app/env/private", () => ({
	AUTH_HUB_INTERNAL_URL: "http://auth-hub:8888",
}));

const toSession = vi.fn();
vi.mock("#lib/server/ory.js", () => ({
	ory: { toSession },
}));

function identityFor(id: string) {
	return { data: { identity: { id } } };
}

describe("validateSession cache key derivation", () => {
	beforeEach(() => {
		vi.resetModules();
		vi.clearAllMocks();
		vi.stubGlobal(
			"fetch",
			vi.fn().mockResolvedValue({
				ok: true,
				headers: new Headers({ "X-Alt-Backend-Token": "token" }),
			}),
		);
	});

	it("does not collide when the session cookie is pushed past a fixed prefix by another cookie (regression guard)", async () => {
		const { validateSession } = await import("./auth-middleware");

		// Both headers share an identical 80+ char prefix (an unrelated cookie),
		// so a "first 64 chars" cache key would be indistinguishable between
		// the two even though the actual session cookie values differ.
		const sharedPrefix = `unrelated=${"x".repeat(80)}`;
		const cookieA = `${sharedPrefix}; ory_kratos_session=userA-token`;
		const cookieB = `${sharedPrefix}; ory_kratos_session=userB-token`;

		toSession.mockImplementation(({ cookie }: { cookie: string }) => {
			if (cookie.includes("userA-token")) {
				return Promise.resolve(identityFor("userA"));
			}
			if (cookie.includes("userB-token")) {
				return Promise.resolve(identityFor("userB"));
			}
			throw new Error("unexpected cookie in test double");
		});

		const resultA = await validateSession(cookieA);
		const resultB = await validateSession(cookieB);

		expect(resultA.user?.id).toBe("userA");
		expect(resultB.user?.id).toBe("userB");
		// Two distinct sessions must hit Kratos twice, never share a cache slot.
		expect(toSession).toHaveBeenCalledTimes(2);
	});

	it("reuses the cached result for repeated requests with the same session cookie", async () => {
		const { validateSession } = await import("./auth-middleware");

		const cookie = "other=1; ory_kratos_session=same-user-token";
		toSession.mockResolvedValue(identityFor("sameUser"));

		const first = await validateSession(cookie);
		const second = await validateSession(cookie);

		expect(first.user?.id).toBe("sameUser");
		expect(second.user?.id).toBe("sameUser");
		expect(toSession).toHaveBeenCalledTimes(1);
	});

	it("still resolves the session when the session cookie is not the first cookie in the header", async () => {
		const { validateSession } = await import("./auth-middleware");

		const cookie =
			"tracking=abc; theme=dark; ory_kratos_session=late-cookie-token";
		toSession.mockResolvedValue(identityFor("lateCookieUser"));

		const result = await validateSession(cookie);

		expect(result.user?.id).toBe("lateCookieUser");
		expect(toSession).toHaveBeenCalledWith({ cookie });
	});

	it("returns a null session without caching when no cookie header is present", async () => {
		const { validateSession } = await import("./auth-middleware");

		const result = await validateSession(null);

		expect(result).toEqual({ session: null, user: null, backendToken: null });
		expect(toSession).not.toHaveBeenCalled();
	});

	it("does not cache a result whose backend token is missing, so an auth-hub blip is not held for the full TTL", async () => {
		const { validateSession } = await import("./auth-middleware");

		const cookie = "ory_kratos_session=flaky-auth-hub-token";
		toSession.mockResolvedValue(identityFor("flakyUser"));
		vi.stubGlobal(
			"fetch",
			vi
				.fn()
				.mockRejectedValueOnce(new DOMException("aborted", "AbortError"))
				.mockResolvedValue({
					ok: true,
					headers: new Headers({ "X-Alt-Backend-Token": "recovered-token" }),
				}),
		);

		const first = await validateSession(cookie);
		expect(first.backendToken).toBeNull();

		// auth-hub recovered immediately; the very next request must see it
		// instead of a cached tokenless session that 401s every /api/v2 call.
		const second = await validateSession(cookie);
		expect(second.backendToken).toBe("recovered-token");
	});

	it("logs when the auth-hub token fetch fails instead of swallowing the error", async () => {
		const consoleError = vi
			.spyOn(console, "error")
			.mockImplementation(() => {});
		const { validateSession } = await import("./auth-middleware");

		toSession.mockResolvedValue(identityFor("loggingUser"));
		vi.stubGlobal(
			"fetch",
			vi.fn().mockRejectedValue(new DOMException("aborted", "AbortError")),
		);

		await validateSession("ory_kratos_session=logging-user-token");

		expect(consoleError).toHaveBeenCalled();
		consoleError.mockRestore();
	});

	it("re-fetches from Kratos after invalidateSessionCache is called for that cookie (logout must bust the cache)", async () => {
		const { validateSession, invalidateSessionCache } = await import(
			"./auth-middleware"
		);

		const cookie = "other=1; ory_kratos_session=logged-out-user-token";
		toSession.mockResolvedValue(identityFor("loggedOutUser"));

		const first = await validateSession(cookie);
		expect(first.user?.id).toBe("loggedOutUser");
		expect(toSession).toHaveBeenCalledTimes(1);

		invalidateSessionCache(cookie);

		// Same cookie presented again after logout must not hit the stale
		// 30s cache — Kratos must be consulted again.
		const second = await validateSession(cookie);
		expect(toSession).toHaveBeenCalledTimes(2);
		void second;
	});

	it("joins parallel checks of one session", async () => {
		const { validateSession } = await import("./auth-middleware");
		toSession.mockResolvedValue(identityFor("reader"));

		const results = await Promise.all(
			["a=1", "b=2", "c=3", "d=4"].map((other) =>
				validateSession(`${other}; ory_kratos_session=opening-a-page`),
			),
		);

		expect(results.map((result) => result.backendToken)).toEqual(
			Array(4).fill("token"),
		);
		expect(toSession).toHaveBeenCalledTimes(1);
		expect(globalThis.fetch).toHaveBeenCalledTimes(1);
	});

	it("checks different sessions separately", async () => {
		const { validateSession } = await import("./auth-middleware");
		toSession.mockImplementation(async ({ cookie }: { cookie: string }) =>
			identityFor(cookie.split("=")[1] ?? ""),
		);

		const results = await Promise.all([
			validateSession("ory_kratos_session=reader-a"),
			validateSession("ory_kratos_session=reader-b"),
		]);

		expect(results.map((result) => result.user?.id)).toEqual([
			"reader-a",
			"reader-b",
		]);
	});

	it("does not remember a check that failed", async () => {
		const { validateSession } = await import("./auth-middleware");
		const cookie = "ory_kratos_session=kratos-restarting";
		toSession.mockRejectedValueOnce(new Error("socket hang up"));
		toSession.mockResolvedValue(identityFor("reader"));

		await expect(validateSession(cookie)).rejects.toThrow("socket hang up");

		expect((await validateSession(cookie)).user?.id).toBe("reader");
	});

	it("does not ask auth-hub about a cookie Kratos refuses", async () => {
		const { validateSession } = await import("./auth-middleware");
		toSession.mockRejectedValue(new Error("no active session"));

		await expect(validateSession("ory_kratos_session=guess")).rejects.toThrow(
			"no active session",
		);

		expect(globalThis.fetch).not.toHaveBeenCalled();
	});

	it("does not cache a check that was still running when the reader logged out", async () => {
		const { validateSession, invalidateSessionCache } = await import(
			"./auth-middleware"
		);
		const cookie = "ory_kratos_session=leaving-reader";
		const kratos = Promise.withResolvers<ReturnType<typeof identityFor>>();
		toSession.mockReturnValueOnce(kratos.promise);
		toSession.mockRejectedValue(new Error("no active session"));

		const running = validateSession(cookie);
		await invalidateSessionCache(cookie);
		kratos.resolve(identityFor("leaving-reader"));
		await running;

		await expect(validateSession(cookie)).rejects.toThrow("no active session");
	});

	it("notifies auth-hub to invalidate remote session cache on logout", async () => {
		const { invalidateSessionCache } = await import("./auth-middleware");
		const cookie = "ory_kratos_session=logout-user-token";
		await invalidateSessionCache(cookie);

		expect(globalThis.fetch).toHaveBeenCalledWith(
			"http://auth-hub:8888/session/invalidate",
			expect.objectContaining({
				method: "POST",
				headers: expect.objectContaining({ cookie }),
			}),
		);
	});
});
