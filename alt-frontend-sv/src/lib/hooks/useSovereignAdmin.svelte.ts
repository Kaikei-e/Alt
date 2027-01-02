import { getClientCSRFToken } from "#lib/api/client/core.js";
import type {
	EligiblePartitionsResult,
	RetentionLogEntry,
	RetentionRunResponse,
	SnapshotMetadata,
	SovereignAdminSnapshot,
	TableStorageInfo,
} from "#lib/types/sovereign-admin.js";
import type { ActionFailure } from "./actionFailure.js";

export type SovereignAdminActionRequest =
	{ action: "create_snapshot" } | { action: "run_retention"; dry_run: boolean };

export function useSovereignAdmin(
	fetcher: () => Promise<SovereignAdminSnapshot>,
	actionRunner?: (action: SovereignAdminActionRequest) => Promise<unknown>,
) {
	let storageStats = $state.raw<TableStorageInfo[]>([]);
	let snapshots = $state.raw<SnapshotMetadata[]>([]);
	let latestSnapshot = $state.raw<SnapshotMetadata | null>(null);
	let retentionLogs = $state.raw<RetentionLogEntry[]>([]);
	let eligiblePartitions = $state.raw<EligiblePartitionsResult[]>([]);
	let retentionResult = $state<RetentionRunResponse | null>(null);
	let error = $state<Error | null>(null);
	let refreshing = $state(false);
	let running = $state<string | null>(null);
	let actionError = $state<ActionFailure | null>(null);
	// Empty lists mean "none" only once a snapshot has arrived.
	let loaded = $state(false);

	let pollTimer: ReturnType<typeof setInterval> | null = null;
	let inFlight: Promise<void> | null = null;

	const fetchData = async () => {
		if (inFlight !== null) return inFlight;

		inFlight = (async () => {
			try {
				refreshing = true;
				const snapshot = await fetcher();
				storageStats = snapshot.storageStats;
				snapshots = snapshot.snapshots;
				latestSnapshot = snapshot.latestSnapshot;
				retentionLogs = snapshot.retentionLogs;
				eligiblePartitions = snapshot.eligiblePartitions;
				loaded = true;
				error = null;
			} catch (err) {
				error = err instanceof Error ? err : new Error("Unknown error");
			} finally {
				refreshing = false;
				inFlight = null;
			}
		})();

		return inFlight;
	};

	const startPolling = (intervalMs = 30000) => {
		stopPolling();
		void fetchData();
		pollTimer = setInterval(() => {
			void fetchData();
		}, intervalMs);
	};

	const stopPolling = () => {
		if (pollTimer) {
			clearInterval(pollTimer);
			pollTimer = null;
		}
	};

	const seed = (
		snapshot: SovereignAdminSnapshot,
		seedError: Error | null = null,
	) => {
		storageStats = snapshot.storageStats;
		snapshots = snapshot.snapshots;
		latestSnapshot = snapshot.latestSnapshot;
		retentionLogs = snapshot.retentionLogs;
		eligiblePartitions = snapshot.eligiblePartitions;
		error = seedError;
	};

	const perform = async (
		kind: string,
		what: string,
		work: () => Promise<void>,
	) => {
		if (!actionRunner) throw new Error("Actions unavailable.");
		actionError = null;
		running = kind;
		try {
			await work();
			await fetchData();
		} catch (err) {
			const reason = err instanceof Error ? err.message : "Unknown error";
			actionError = { kind, what, reason };
		} finally {
			running = null;
		}
	};

	const createSnapshot = async () =>
		perform("snapshot", "create the snapshot", async () => {
			await actionRunner?.({ action: "create_snapshot" });
		});

	const runRetention = async (dryRun: boolean) =>
		perform(
			dryRun ? "retention-dry" : "retention-live",
			dryRun ? "run the retention dry run" : "run live retention",
			async () => {
				// The last run's answer must not stand beside this one's failure.
				retentionResult = null;
				const csrfToken = await getClientCSRFToken();
				const response = await fetch("/api/admin/knowledge-home/sovereign", {
					method: "POST",
					credentials: "include",
					headers: {
						"Content-Type": "application/json",
						...(csrfToken ? { "X-CSRF-Token": csrfToken } : {}),
					},
					body: JSON.stringify({ action: "run_retention", dry_run: dryRun }),
				});
				if (!response.ok) {
					const body = await response.json().catch(() => null);
					throw new Error(body?.error ?? "Could not run retention.");
				}
				const result = await response.json();
				retentionResult = result.result ?? null;
			},
		);

	return {
		seed,
		get storageStats() {
			return storageStats;
		},
		get snapshots() {
			return snapshots;
		},
		get latestSnapshot() {
			return latestSnapshot;
		},
		get retentionLogs() {
			return retentionLogs;
		},
		get eligiblePartitions() {
			return eligiblePartitions;
		},
		get retentionResult() {
			return retentionResult;
		},
		get error() {
			return error;
		},
		get refreshing() {
			return refreshing;
		},
		get loaded() {
			return loaded;
		},
		get acting() {
			return running !== null;
		},
		get running() {
			return running;
		},
		get actionError() {
			return actionError;
		},
		dismissActionError: () => {
			actionError = null;
		},
		createSnapshot,
		runRetention,
		fetchData,
		startPolling,
		stopPolling,
	};
}
