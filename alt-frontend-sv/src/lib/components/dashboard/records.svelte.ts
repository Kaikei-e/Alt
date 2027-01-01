import type { SystemMetric } from "#lib/schema/dashboard.js";
import { formatDate, formatTime } from "#lib/ui/format.js";

export const RANGE_WORDS: Record<number, string> = {
	14400: "4 hours",
	86400: "24 hours",
	259200: "3 days",
	604800: "7 days",
};

// recap-worker and recap-subworker write a literal 0 for these; nothing computes them.
const ZERO_IS_UNMEASURED = new Set([
	"hamming_loss",
	"coverage_score",
	"mmr_diversity",
	"processing_time_ms",
]);

export function useRecords<T>(fetchRecords: () => Promise<T[]>) {
	let rows = $state<T[]>([]);
	let loading = $state(true);
	let busy = $state(false);
	let error = $state<string | null>(null);
	let latestRequest = 0;

	async function load(again = false) {
		const request = ++latestRequest;
		// A retry leaves the failure and its button in place, so the focus stays.
		busy = again;
		if (!again) {
			loading = true;
			error = null;
			rows = [];
		}
		try {
			const result = await fetchRecords();
			if (request !== latestRequest) return;
			rows = result;
			error = null;
		} catch (e) {
			if (request !== latestRequest) return;
			error = e instanceof Error ? e.message : String(e);
			console.error("Failed to load dashboard records:", e);
		}
		loading = false;
		busy = false;
	}

	$effect(() => {
		void load();
	});

	return {
		get rows() {
			return rows;
		},
		get loading() {
			return loading;
		},
		get busy() {
			return busy;
		},
		get error() {
			return error;
		},
		retry: () => load(true),
	};
}

export function metricValue(
	record: SystemMetric | undefined,
	key: string,
): number | undefined {
	const value = record?.metrics[key];
	if (typeof value !== "number") return undefined;
	return value === 0 && ZERO_IS_UNMEASURED.has(key) ? undefined : value;
}

/** The newest record that has the value: one run writes several records, not all with every key. */
export function newestWith(records: SystemMetric[], key: string) {
	return records.find((record) => metricValue(record, key) !== undefined);
}

/** A metric as text, or a dash when the record has none. */
export function show(
	record: SystemMetric | undefined,
	key: string,
	form: (value: number) => string,
): string {
	const value = metricValue(record, key);
	return value === undefined ? "—" : form(value);
}

/** `Jan 5 14:05:09`: the seconds stay, to match a record against the logs. */
export function formatAt(when: string | undefined): string {
	if (!when) return "";
	const seconds = String(new Date(when).getSeconds()).padStart(2, "0");
	return `${formatDate(when)} ${formatTime(when)}:${seconds}`;
}
