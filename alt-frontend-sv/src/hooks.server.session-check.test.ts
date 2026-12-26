import { createConnectTransport } from "@connectrpc/connect-web";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ReadingSurface } from "#lib/gen/alt/reading/v1/reading_pb.js";
import { createReadingEventQueue } from "#lib/reading/reading-events.js";

vi.mock("$app/env/private", () => ({
	AUTH_HUB_INTERNAL_URL: "http://auth-hub:8888",
}));

const { toSession } = vi.hoisted(() => ({ toSession: vi.fn() }));
vi.mock("#lib/server/ory.js", () => ({ ory: { toSession } }));

import { handle } from "./hooks.server";

const SERVED = 200;
const FEEDS_RPC = "/api/v2/alt.feeds.v2.FeedService/GetAllFeeds";

function kratosAnswers(status: number) {
	toSession.mockRejectedValue(
		Object.assign(new Error(`Request failed with status code ${status}`), {
			isAxiosError: true,
			response: { status },
		}),
	);
}

function authHubAnswers(status: number) {
	vi.mocked(globalThis.fetch).mockResolvedValue(new Response("", { status }));
}

let reader = 0;
function open(input: string | Request) {
	const request =
		typeof input === "string"
			? new Request(new URL(input, "http://localhost:4173"))
			: input;
	request.headers.set("cookie", `ory_kratos_session=reader-${reader}`);
	return handle({
		event: {
			url: new URL(request.url),
			request,
			locals: {},
		} as unknown as Parameters<typeof handle>[0]["event"],
		// The /api/v2 route refuses a request without a backend token.
		resolve: async ({ url, locals }) =>
			new Response("{}", {
				status:
					url.pathname.startsWith("/api/") && !locals.backendToken
						? 401
						: SERVED,
			}),
	});
}

describe("a session check that got no verdict", () => {
	beforeEach(() => {
		reader += 1;
		vi.spyOn(console, "warn").mockImplementation(() => {});
		vi.spyOn(console, "error").mockImplementation(() => {});
		toSession.mockResolvedValue({ data: { identity: { id: "reader" } } });
		vi.stubGlobal("fetch", vi.fn());
	});

	it.each([429, 500, 502, 503])(
		"answers 503 when auth-hub answers %i for a valid session",
		async (status) => {
			authHubAnswers(status);

			expect((await open(FEEDS_RPC)).status).toBe(503);
			await expect(open("/today")).rejects.toMatchObject({ status: 503 });
		},
	);

	it("answers 503 when auth-hub does not answer", async () => {
		vi.mocked(globalThis.fetch).mockRejectedValue(
			new DOMException("aborted", "TimeoutError"),
		);

		expect((await open(FEEDS_RPC)).status).toBe(503);
		await expect(open("/today")).rejects.toMatchObject({ status: 503 });
	});

	it.each([429, 500, 503])(
		"answers 503 when Kratos answers %i",
		async (status) => {
			kratosAnswers(status);

			expect((await open(FEEDS_RPC)).status).toBe(503);
			await expect(open("/today")).rejects.toMatchObject({ status: 503 });
		},
	);

	it("answers 503 when Kratos does not answer", async () => {
		toSession.mockRejectedValue(
			Object.assign(new Error("connect ECONNREFUSED"), {
				isAxiosError: true,
				code: "ECONNREFUSED",
			}),
		);

		expect((await open(FEEDS_RPC)).status).toBe(503);
		await expect(open("/today")).rejects.toMatchObject({ status: 503 });
	});

	it("still answers 401 and asks for a login when Kratos refuses the session", async () => {
		kratosAnswers(401);

		expect((await open(FEEDS_RPC)).status).toBe(401);
		await expect(open("/today")).rejects.toMatchObject({
			status: 303,
			location: "/login?return_to=%2Ftoday",
		});
	});

	it("still serves public pages", async () => {
		authHubAnswers(429);
		expect((await open("/auth/login")).status).toBe(SERVED);

		kratosAnswers(503);
		expect((await open("/auth/login")).status).toBe(SERVED);
	});

	it("keeps the reader's reading events until the check succeeds again", async () => {
		const queue = createReadingEventQueue({
			getTransport: () =>
				createConnectTransport({
					baseUrl: "http://localhost:4173/api/v2",
					fetch: async (input, init) => {
						const response = await open(new Request(input, init));
						return new Response(await response.text(), {
							status: response.status,
							headers: { "content-type": "application/json" },
						});
					},
				}),
		});
		queue.enqueueSurfaceViewed(ReadingSurface.GALLERY);

		authHubAnswers(429);
		await queue.flush();
		expect(queue.size).toBe(1);

		vi.mocked(globalThis.fetch).mockResolvedValue(
			new Response("", { headers: { "X-Alt-Backend-Token": "token" } }),
		);
		await queue.flush();
		expect(queue.size).toBe(0);
	});
});
