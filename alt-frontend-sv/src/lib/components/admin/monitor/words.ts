import type { Tone } from "#lib/ui/Mark.svelte";
import type { AttentionItem, ServiceRow, Severity } from "./model";

const STATES: Record<Severity, [Tone, string]> = {
	ok: ["ok", "OK"],
	warn: ["warn", "Warning"],
	crit: ["bad", "Critical"],
	nodata: ["none", "No data"],
	stale: ["warn", "Stale"],
};

export function stateOf(severity: Severity) {
	const [tone, label] = STATES[severity];
	return { tone, label };
}

const down = (row: ServiceRow) => row.targetsTotal > 0 && row.targetsUp === 0;

const partly = (row: ServiceRow) =>
	row.targetsUp > 0 && row.targetsUp < row.targetsTotal;

const slow = (row: ServiceRow) =>
	!down(row) &&
	!partly(row) &&
	row.reasons.length > 0 &&
	row.reasons.every((reason) => reason.startsWith("p95"));

export function serviceState(row: ServiceRow) {
	const state = stateOf(row.severity);
	if (down(row)) return { ...state, label: "Failed" };
	if (partly(row)) return { ...state, label: "Partly down" };
	return slow(row) ? { ...state, label: "Slow" } : state;
}

interface Reading {
	rows: ServiceRow[];
	items: AttentionItem[];
	alertsAvailable: boolean;
	/** The time of the reading when it is no longer the current one. */
	asOf: string | null;
	received: boolean;
	paused?: boolean;
}

// These say the reading is old, which the sentence already does.
const ABOUT_THE_READING =
	/^(No snapshot received|Snapshot is stale|Stream error|Telemetry stream is degraded)/;

/** The one sentence the screen opens on. It claims nothing the counts do not show. */
export function headline(reading: Reading): string {
	const { rows, asOf, paused } = reading;
	if (!reading.received) {
		return paused
			? "Paused before the first reading"
			: "Waiting for the first reading";
	}
	const past = asOf !== null;
	const is = (n: number) =>
		n === 1 ? (past ? "was" : "is") : past ? "were" : "are";
	const needs = (n: number) => (past ? "needed" : n === 1 ? "needs" : "need");
	const known = rows.filter((r) => r.targetsTotal > 0).length;
	const unknown = rows.length - known;

	const named = rows.filter(
		(r) =>
			(r.severity === "crit" || r.severity === "warn") &&
			(down(r) || partly(r) || slow(r)),
	);
	// A service counted by name is not counted again among the other things.
	const others = reading.items.filter(
		(item) =>
			!ABOUT_THE_READING.test(item.text) &&
			!(
				item.section === "services" &&
				named.some((r) => item.text.startsWith(`${r.service}:`))
			),
	);

	const services: string[] = [];
	const say = (count: number, state: string) => {
		if (!count) return;
		const who = services.length ? String(count) : plural(count, "service");
		services.push(`${who} ${is(count)} ${state}`);
	};
	const failed = named.filter(down).length;
	say(failed, "down");
	say(named.filter(partly).length, "partly down");
	say(named.filter(slow).length, "slow");

	const unjudged = `${past ? "there was " : ""}not enough data to judge the system`;

	const parts = [...services];
	if (others.length) {
		const n = others.length;
		// Something critical is not left behind a service that is merely slow.
		const lost = named.some((r) => down(r) || partly(r));
		const critical = others.filter((i) => i.severity === "crit").length;
		const first = critical > 0 && !lost && parts.length > 0;
		const more = parts.length && !first ? "more " : "";
		const kind = n === 1 && critical ? "critical " : "";
		const some = n > 1 && critical && parts.length ? ", some critical" : "";
		const rest = `${n} ${more}${kind}${n === 1 ? "thing" : "things"} ${needs(n)} attention${some}`;
		if (first) parts.unshift(rest);
		else parts.push(rest);
	}

	if (known === 0) {
		parts.unshift(unjudged);
	} else {
		if (!parts.length) {
			const who = unknown
				? `the ${plural(known, "service")} reporting`
				: known === 1
					? "the 1 service"
					: `all ${known} services`;
			parts.push(reading.alertsAvailable ? `${who} ${is(known)} up` : unjudged);
		}
		if (unknown)
			parts.push(`${unknown} ${unknown === 1 ? "has" : "have"} no data`);
	}

	const said = parts.join(", ");
	if (past)
		return paused ? `Paused at ${asOf}, when ${said}` : `At ${asOf}, ${said}`;
	return said.charAt(0).toUpperCase() + said.slice(1);
}

function plural(n: number, word: string): string {
	return `${n} ${word}${n === 1 ? "" : "s"}`;
}
