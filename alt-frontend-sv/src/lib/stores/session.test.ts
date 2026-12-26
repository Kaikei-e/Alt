import { beforeEach, describe, expect, it, vi } from "vitest";
import { session, watchSession } from "./session.svelte";

const ORIGIN = "http://localhost";
const API = `${ORIGIN}/api/v2/x`;

function watched(fetch: () => Promise<Response>) {
	const target = { location: { origin: ORIGIN }, fetch };
	watchSession(target as unknown as Parameters<typeof watchSession>[0]);
	return target;
}

function answering(status: number, url = API) {
	const response = new Response("{}", { status });
	Object.defineProperty(response, "url", { value: url });
	return watched(async () => response);
}

describe("watchSession", () => {
	beforeEach(() => {
		session.ended = false;
	});

	it("notices that our own API no longer knows the reader", async () => {
		const response = await answering(401).fetch();

		expect(response.status).toBe(401);
		expect(session.ended).toBe(true);
	});

	it.each([
		["a server that asks to try again", 503, API],
		["a refused action", 403, API],
		["another site", 401, "http://other.example/api/v2/x"],
	])(
		"does not take %s for the end of the session",
		async (_name, status, url) => {
			await answering(status, url).fetch();

			expect(session.ended).toBe(false);
		},
	);

	it("notices that the reader signed in again, in another tab for example", async () => {
		session.ended = true;

		await answering(200).fetch();

		expect(session.ended).toBe(false);
	});

	it("does not take an answer that was on its way before the refusal for a new session", async () => {
		const answers: ((status: number) => void)[] = [];
		const target = watched(
			() =>
				new Promise((resolve) => {
					answers.push((status) => {
						const response = new Response("{}", { status });
						Object.defineProperty(response, "url", { value: API });
						resolve(response);
					});
				}),
		);
		const slow = target.fetch();
		const refused = target.fetch();
		answers[1]?.(401);
		await refused;

		answers[0]?.(200);
		await slow;
		expect(session.ended).toBe(true);

		const later = target.fetch();
		answers[2]?.(200);
		await later;
		expect(session.ended).toBe(false);
	});

	it("keeps the state when the API cannot be reached", async () => {
		session.ended = true;
		const target = watched(
			vi.fn().mockRejectedValue(new TypeError("Failed to fetch")),
		);

		await expect(target.fetch()).rejects.toThrow("Failed to fetch");

		expect(session.ended).toBe(true);
	});
});
