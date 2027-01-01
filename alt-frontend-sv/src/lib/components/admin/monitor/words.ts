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

const down = (row: ServiceRow) => row.targetsUp < row.targetsTotal;

const slow = (row: ServiceRow) =>
	!down(row) &&
	row.reasons.length > 0 &&
	row.reasons.every((reason) => reason.startsWith("p95"));

export function serviceState(row: ServiceRow) {
	const state = stateOf(row.severity);
	if (down(row)) return { ...state, label: "Failed" };
	return slow(row) ? { ...state, label: "Slow" } : state;
}

interface Reading {
	rows: ServiceRow[];
	items: AttentionItem[];
	alertsAvailable: boolean;
	/** The time of the reading when it is no longer the current one. */
	asOf: string | null;
	received: boolean;
}

/** The one sentence the screen opens on. It claims nothing the counts do not show. */
export function headline(reading: Reading): string {
	const { rows, items, asOf } = reading;
	if (!reading.received) return "Waiting for the first reading";
	const is = (n: number) =>
		n === 1 ? (asOf ? "was" : "is") : asOf ? "were" : "are";
	const troubled = rows.filter(
		(r) => r.severity === "crit" || r.severity === "warn",
	);
	const failed = troubled.filter(down).length;
	const slowed = troubled.filter(slow).length;

	const parts: string[] = [];
	if (failed) parts.push(`${plural(failed, "service")} ${is(failed)} down`);
	if (slowed) {
		const who = failed ? String(slowed) : plural(slowed, "service");
		parts.push(`${who} ${is(slowed)} slow`);
	}
	const count = parts.length ? 0 : items.length;
	if (count) {
		const need = asOf ? "needed" : count === 1 ? "needs" : "need";
		parts.push(`${plural(count, "thing")} ${need} attention`);
	}

	let said = parts.join(", ");
	if (!said) {
		const known = rows.length > 0 && reading.alertsAvailable;
		const all =
			rows.length === 1 ? "the 1 service" : `all ${rows.length} services`;
		said = known
			? `${all} ${is(rows.length)} up`
			: "not enough data to judge the system";
	}
	if (asOf) return `At ${asOf}, ${said}`;
	return said.charAt(0).toUpperCase() + said.slice(1);
}

function plural(n: number, word: string): string {
	return `${n} ${word}${n === 1 ? "" : "s"}`;
}
