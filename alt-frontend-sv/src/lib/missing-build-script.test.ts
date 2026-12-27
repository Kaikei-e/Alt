import { describe, expect, it, vi } from "vitest";
import {
	forgetReloadAttempts,
	isBuildScript,
	missingBuildScriptResponse,
} from "./missing-build-script";

const KEY = "alt:chunk-reload-attempts";

/** One page load that finds `missing` of its scripts gone. */
async function load(options: {
	started?: boolean;
	attempts?: string;
	missing?: number;
	/** How the browser got to this page, on a device that refuses to store anything. */
	unstored?: "navigate" | "reload";
}) {
	const store = new Map<string, string>();
	if (options.attempts) store.set(KEY, options.attempts);
	const reload = vi.fn();
	const bodyClasses = new Set(options.started ? ["hydrated"] : []);
	const AsyncFunction = Object.getPrototypeOf(async () => {}).constructor;
	const script = new AsyncFunction(
		"document",
		"sessionStorage",
		"location",
		"performance",
		await missingBuildScriptResponse().text(),
	);
	const outcomes = await Promise.all(
		Array.from({ length: options.missing ?? 1 }, () =>
			Promise.race([
				script(
					{
						body: {
							classList: {
								contains: (name: string) => bodyClasses.has(name),
								add: (name: string) => bodyClasses.add(name),
							},
						},
					},
					{
						getItem: (key: string) => store.get(key) ?? null,
						setItem: (key: string, value: string) => {
							if (options.unstored) throw new Error("QuotaExceededError");
							store.set(key, value);
						},
					},
					{ reload },
					{ getEntriesByType: () => [{ type: options.unstored }] },
				).then(
					() => "loaded",
					(error: Error) => error.message,
				),
				new Promise((resolve) => setTimeout(resolve, 20, "waiting")),
			]),
		),
	);
	return { outcomes, reload, attempts: store.get(KEY) };
}

describe("isBuildScript", () => {
	it.each([
		["/_app/immutable/nodes/12.abc.js", true],
		["/_app/immutable/chunks/abc.mjs", true],
		["/_app/immutable/assets/layout.css", false],
		["/_app/version.json", false],
		["/today", false],
	])("%s is %s", (pathname, expected) => {
		expect(isBuildScript(pathname)).toBe(expected);
	});
});

describe("missingBuildScriptResponse", () => {
	it("answers with a script that no cache may keep", () => {
		const response = missingBuildScriptResponse();

		expect(response.status).toBe(200);
		expect(response.headers.get("content-type")).toMatch(/^text\/javascript/);
		expect(response.headers.get("cache-control")).toBe("no-store");
		expect(response.headers.get("x-stale-chunk-reload")).toBe("1");
	});

	it("fails the import while the app runs, so the router can open the tapped screen", async () => {
		const { outcomes, reload, attempts } = await load({ started: true });

		expect(outcomes).toEqual([
			expect.stringMatching(/Failed to load module script/),
		]);
		expect(reload).not.toHaveBeenCalled();
		expect(attempts).toBeUndefined();
	});

	it("starts the page over while the app has not started, and lets nothing run after that", async () => {
		const { outcomes, reload, attempts } = await load({});

		expect(reload).toHaveBeenCalledTimes(1);
		expect(attempts).toBe("1");
		expect(outcomes).toEqual(["waiting"]);
	});

	it.each([
		["the first", undefined, "1"],
		["the last", "2", "3"],
	])(
		"counts %s page load once, however many of its files are gone",
		async (_name, before, after) => {
			const { outcomes, reload, attempts } = await load({
				attempts: before,
				missing: 3,
			});

			expect(reload).toHaveBeenCalledTimes(1);
			expect(attempts).toBe(after);
			expect(outcomes).toEqual(["waiting", "waiting", "waiting"]);
		},
	);

	it("starts over once on a device that cannot store the count", async () => {
		const first = await load({ unstored: "navigate" });
		expect(first.reload).toHaveBeenCalledTimes(1);

		const second = await load({ unstored: "reload" });
		expect(second.reload).not.toHaveBeenCalled();
		expect(second.outcomes).toEqual([
			expect.stringMatching(/Failed to load module script/),
		]);
	});

	it("starts counting again from a value that is not a number", async () => {
		const { reload, attempts } = await load({ attempts: "corrupted" });

		expect(reload).toHaveBeenCalledTimes(1);
		expect(attempts).toBe("1");
	});

	it("gives up after three attempts", async () => {
		const { outcomes, reload } = await load({ attempts: "3" });

		expect(reload).not.toHaveBeenCalled();
		expect(outcomes).toEqual([
			expect.stringMatching(/Failed to load module script/),
		]);
	});
});

describe("forgetReloadAttempts", () => {
	it("starts the app on a device that refuses to store anything", () => {
		vi.stubGlobal("sessionStorage", {
			removeItem: () => {
				throw new DOMException("The operation is insecure.", "SecurityError");
			},
		});

		expect(forgetReloadAttempts).not.toThrow();
		vi.unstubAllGlobals();
	});
});
