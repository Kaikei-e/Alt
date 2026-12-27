import { lookup } from "node:dns/promises";
import { setTimeout } from "node:timers/promises";
import type { OptionalStack } from "#lib/config/optional-stacks.js";
import { OPTIONAL_STACKS } from "$app/env/private";

const PEERS: Record<OptionalStack, string> = {
	rag: "rag-orchestrator",
	recap: "recap-worker",
	acolyte: "acolyte-orchestrator",
	tts: "tts-speaker",
};
const STACKS = Object.keys(PEERS) as OptionalStack[];
const LOOKUP_LIMIT_MS = 500;
const PROBE_INTERVAL_MS = 10_000;

// Never forgotten: Docker cannot resolve a stopped container either, and an outage must not read as a stack that was never added.
const seen = new Set<OptionalStack>();
let probe: Promise<void> | undefined;
let probedAt = 0;

function log(
	event: "optional_stack_enabled" | "optional_stack_disabled",
	stack: OptionalStack,
) {
	console.info(
		JSON.stringify({
			level: "info",
			source: "optional-stacks",
			ts: new Date().toISOString(),
			event,
			stack,
			mode: OPTIONAL_STACKS,
		}),
	);
}

function hasPeer(stack: OptionalStack): Promise<boolean> {
	return Promise.race([
		lookup(PEERS[stack]).then(
			() => true,
			() => false,
		),
		setTimeout(LOOKUP_LIMIT_MS, false, { ref: false }),
	]);
}

async function probeUnseen() {
	await Promise.all(
		STACKS.filter((stack) => !seen.has(stack)).map(async (stack) => {
			if (!(await hasPeer(stack))) return;
			seen.add(stack);
			log("optional_stack_enabled", stack);
		}),
	);
}

/** The stacks this installation was never given. The only place that decides it. */
export async function getAbsentStacks(): Promise<OptionalStack[]> {
	if (OPTIONAL_STACKS === "all") return [];
	if (
		seen.size < STACKS.length &&
		(!probe || Date.now() - probedAt >= PROBE_INTERVAL_MS)
	) {
		probedAt = Date.now();
		probe = probeUnseen();
	}
	await probe;
	return STACKS.filter((stack) => !seen.has(stack));
}

/** States at startup, for every optional stack, whether its screens are offered. */
export async function logOptionalStacks(): Promise<void> {
	if (OPTIONAL_STACKS === "all") {
		for (const stack of STACKS) log("optional_stack_enabled", stack);
		return;
	}
	for (const stack of await getAbsentStacks()) {
		log("optional_stack_disabled", stack);
	}
}
