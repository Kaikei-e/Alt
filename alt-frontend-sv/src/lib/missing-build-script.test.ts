import { describe, expect, it, vi } from "vitest";
import {
	isBuildScript,
	missingBuildScriptResponse,
} from "./missing-build-script";

const KEY = "alt:chunk-reload-attempts";

async function run(options: { started: boolean; attempts?: string }) {
	const store = new Map<string, string>();
	if (options.attempts) store.set(KEY, options.attempts);
	const reload = vi.fn();
	const AsyncFunction = Object.getPrototypeOf(async () => {}).constructor;
	const script = new AsyncFunction(
		"document",
		"sessionStorage",
		"location",
		await missingBuildScriptResponse().text(),
	);
	const outcome = await Promise.race([
		script(
			{ body: { classList: { contains: () => options.started } } },
			{
				getItem: (key: string) => store.get(key) ?? null,
				setItem: (key: string, value: string) => store.set(key, value),
			},
			{ reload },
		).then(
			() => "loaded",
			(error: Error) => error.message,
		),
		new Promise((resolve) => setTimeout(resolve, 20, "waiting")),
	]);
	return { outcome, reload, attempts: store.get(KEY) };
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
		const { outcome, reload, attempts } = await run({ started: true });

		expect(outcome).toMatch(/Failed to load module script/);
		expect(reload).not.toHaveBeenCalled();
		expect(attempts).toBeUndefined();
	});

	it("starts the page over while the app has not started, and lets nothing run after that", async () => {
		const { outcome, reload, attempts } = await run({ started: false });

		expect(reload).toHaveBeenCalledTimes(1);
		expect(attempts).toBe("1");
		expect(outcome).toBe("waiting");
	});

	it("gives up after three attempts", async () => {
		const { outcome, reload } = await run({ started: false, attempts: "3" });

		expect(reload).not.toHaveBeenCalled();
		expect(outcome).toMatch(/Failed to load module script/);
	});
});
