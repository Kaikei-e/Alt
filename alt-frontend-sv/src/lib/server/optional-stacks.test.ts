import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const { env, lookup } = vi.hoisted(() => ({
	env: { OPTIONAL_STACKS: "detect" },
	lookup: vi.fn(),
}));

vi.mock("$app/env/private", () => ({
	get OPTIONAL_STACKS() {
		return env.OPTIONAL_STACKS;
	},
}));
vi.mock("node:dns/promises", () => ({ lookup }));

const NOT_FOUND = Object.assign(new Error("not found"), { code: "ENOTFOUND" });

/** Which peers the network knows. Docker forgets a container that is stopped. */
let running: string[] = [];

async function load() {
	vi.resetModules();
	return import("./optional-stacks");
}

function logged(): { event: string; stack: string; mode: string }[] {
	return vi
		.mocked(console.info)
		.mock.calls.map(([line]) => JSON.parse(String(line)));
}

describe("optional stacks", () => {
	beforeEach(() => {
		vi.useFakeTimers();
		vi.spyOn(console, "info").mockImplementation(() => {});
		env.OPTIONAL_STACKS = "detect";
		running = [];
		lookup.mockReset().mockImplementation(async (host: string) => {
			if (!running.includes(host)) throw NOT_FOUND;
			return { address: "192.0.2.10", family: 4 };
		});
	});

	afterEach(() => {
		vi.useRealTimers();
		vi.restoreAllMocks();
	});

	it("never calls a stack absent, nor looks for one, when all belong here", async () => {
		env.OPTIONAL_STACKS = "all";
		const { getAbsentStacks, logOptionalStacks } = await load();

		expect(await getAbsentStacks()).toEqual([]);
		await logOptionalStacks();

		expect(lookup).not.toHaveBeenCalled();
		expect(logged().map((l) => [l.event, l.stack, l.mode])).toEqual([
			["optional_stack_enabled", "rag", "all"],
			["optional_stack_enabled", "recap", "all"],
			["optional_stack_enabled", "acolyte", "all"],
			["optional_stack_enabled", "tts", "all"],
		]);
	});

	it("reports the stacks whose peer the network does not know", async () => {
		running = ["recap-worker"];
		const { getAbsentStacks } = await load();

		expect(await getAbsentStacks()).toEqual(["rag", "acolyte", "tts"]);
	});

	it("says at startup which stacks it found and which it did not", async () => {
		running = ["recap-worker"];
		const { logOptionalStacks } = await load();
		await logOptionalStacks();

		expect(
			logged()
				.map((l) => `${l.event} ${l.stack} ${l.mode}`)
				.sort(),
		).toEqual([
			"optional_stack_disabled acolyte detect",
			"optional_stack_disabled rag detect",
			"optional_stack_disabled tts detect",
			"optional_stack_enabled recap detect",
		]);
	});

	it("does not call a stack absent that stops after it was seen", async () => {
		running = [
			"rag-orchestrator",
			"recap-worker",
			"acolyte-orchestrator",
			"tts-speaker",
		];
		const { getAbsentStacks } = await load();
		expect(await getAbsentStacks()).toEqual([]);

		running = [];
		vi.advanceTimersByTime(60_000);

		expect(await getAbsentStacks()).toEqual([]);
	});

	it("notices a stack that is added later, asking at most every ten seconds", async () => {
		const { getAbsentStacks } = await load();
		await getAbsentStacks();
		running = ["rag-orchestrator"];

		vi.advanceTimersByTime(9_000);
		expect(await getAbsentStacks()).toEqual(["rag", "recap", "acolyte", "tts"]);
		expect(lookup).toHaveBeenCalledTimes(4);

		vi.advanceTimersByTime(1_000);
		expect(await getAbsentStacks()).toEqual(["recap", "acolyte", "tts"]);
		expect(logged()).toEqual([
			expect.objectContaining({
				event: "optional_stack_enabled",
				stack: "rag",
			}),
		]);
	});

	it("does not hold a page for a name server that does not answer", async () => {
		lookup.mockImplementation(() => new Promise(() => {}));
		const { getAbsentStacks } = await load();

		const absent = getAbsentStacks();
		await vi.advanceTimersByTimeAsync(500);

		expect(await absent).toEqual(["rag", "recap", "acolyte", "tts"]);
	});
});
