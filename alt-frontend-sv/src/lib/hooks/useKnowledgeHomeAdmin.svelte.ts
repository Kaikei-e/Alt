import { getClientCSRFToken } from "#lib/api/client/core.js";
import type {
	ArticleUrlBackfillResultData,
	FeatureFlagsConfigData,
	ProjectionAuditData,
	ProjectionHealthData,
	ReprojectDiffSummaryData,
	ReprojectRunData,
	SLOStatusData,
	SystemMetricsData,
} from "#lib/connect/knowledge_home_admin.js";
import type { ActionFailure } from "./actionFailure.js";

interface Snapshot {
	health: ProjectionHealthData | null;
	flags: FeatureFlagsConfigData | null;
	sloStatus: SLOStatusData | null;
	reprojectRuns: ReprojectRunData[] | null;
	systemMetrics: SystemMetricsData | null;
}

export interface SLIHistoryEntry {
	timestamp: number;
	values: Record<string, number>;
}

const SLI_HISTORY_MAX = 30;

export type KnowledgeHomeAdminSnapshot = Snapshot;
export type KnowledgeHomeAdminActionRequest =
	| {
			action: "trigger";
			projectionVersion: number;
	  }
	| {
			action: "pause" | "resume";
			jobId: string;
	  }
	| {
			action: "start_reproject";
			mode: string;
			fromVersion: string;
			toVersion: string;
			rangeStart?: string;
			rangeEnd?: string;
	  }
	| {
			action: "compare_reproject";
			reprojectRunId: string;
	  }
	| {
			action: "swap_reproject";
			reprojectRunId: string;
	  }
	| {
			action: "rollback_reproject";
			reprojectRunId: string;
	  }
	| {
			action: "run_audit";
			projectionName: string;
			projectionVersion: string;
			sampleSize: number;
	  };

export function useKnowledgeHomeAdmin(
	fetcher: () => Promise<Snapshot>,
	actionRunner?: (action: KnowledgeHomeAdminActionRequest) => Promise<void>,
) {
	let health = $state<ProjectionHealthData | null>(null);
	let flags = $state<FeatureFlagsConfigData | null>(null);
	let sloStatus = $state<SLOStatusData | null>(null);
	let reprojectRuns = $state<ReprojectRunData[] | null>([]);
	let reprojectDiff = $state<
		| (ReprojectDiffSummaryData & { fromVersion?: string; toVersion?: string })
		| null
	>(null);
	let auditResult = $state<ProjectionAuditData | null>(null);
	let urlBackfillResult = $state<ArticleUrlBackfillResultData | null>(null);
	let systemMetrics = $state<SystemMetricsData | null>(null);
	let sliHistory = $state<SLIHistoryEntry[]>([]);
	let error = $state<Error | null>(null);
	let refreshing = $state(false);
	let lastUpdatedAt = $state<Date | null>(null);
	let stale = $state(false);
	let running = $state<string | null>(null);
	let activeJobId = $state<string | null>(null);
	// Kept apart from `error`: the next poll must not take a refusal away.
	let actionError = $state<ActionFailure | null>(null);

	let pollTimer: ReturnType<typeof setInterval> | null = null;
	let inFlight: Promise<void> | null = null;

	const fetchData = async () => {
		if (inFlight !== null) {
			return inFlight;
		}

		inFlight = (async () => {
			try {
				refreshing = true;
				const snapshot = await fetcher();
				health = snapshot.health;
				flags = snapshot.flags;
				sloStatus = snapshot.sloStatus;
				reprojectRuns = snapshot.reprojectRuns;
				systemMetrics = snapshot.systemMetrics ?? null;

				// Track SLI history for sparklines
				if (snapshot.sloStatus?.slis) {
					const entry: SLIHistoryEntry = {
						timestamp: Date.now(),
						values: {},
					};
					for (const sli of snapshot.sloStatus.slis) {
						entry.values[sli.name] = sli.currentValue;
					}
					const next = [...sliHistory, entry];
					sliHistory =
						next.length > SLI_HISTORY_MAX ? next.slice(-SLI_HISTORY_MAX) : next;
				}

				error = null;
				stale = false;
				lastUpdatedAt = new Date();
			} catch (err) {
				error = err instanceof Error ? err : new Error("Unknown error");
				stale = true;
			} finally {
				refreshing = false;
				inFlight = null;
			}
		})();

		return inFlight;
	};

	const startPolling = (intervalMs = 10000) => {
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

	const seed = (snapshot: Snapshot, seedError: Error | null = null) => {
		health = snapshot.health;
		flags = snapshot.flags;
		sloStatus = snapshot.sloStatus;
		reprojectRuns = snapshot.reprojectRuns;
		systemMetrics = snapshot.systemMetrics ?? null;
		error = seedError;
		stale = seedError !== null;
		if (!seedError) lastUpdatedAt = new Date();
	};

	const perform = async (
		kind: string,
		what: string,
		work: () => Promise<void>,
		jobId: string | null = null,
	) => {
		if (!actionRunner) {
			throw new Error("Admin actions are unavailable.");
		}

		actionError = null;
		running = kind;
		activeJobId = jobId;
		try {
			await work();
		} catch (err) {
			const reason = err instanceof Error ? err.message : "Unknown error";
			actionError = { kind, what, reason };
		} finally {
			running = null;
			activeJobId = null;
		}
	};

	const runAction = async (
		kind: string,
		what: string,
		action: KnowledgeHomeAdminActionRequest,
	) =>
		perform(
			kind,
			what,
			async () => {
				await actionRunner?.(action);
				await fetchData();
			},
			"jobId" in action
				? action.jobId
				: "reprojectRunId" in action
					? action.reprojectRunId
					: null,
		);

	/** For the actions whose answer is shown, which the runner does not return. */
	const ask = async (body: object) => {
		const csrfToken = await getClientCSRFToken();
		const response = await fetch("/api/admin/knowledge-home", {
			method: "POST",
			credentials: "include",
			headers: {
				"Content-Type": "application/json",
				...(csrfToken ? { "X-CSRF-Token": csrfToken } : {}),
			},
			body: JSON.stringify(body),
		});
		if (!response.ok) {
			const answer = await response.json().catch(() => null);
			throw new Error(
				answer?.error ?? `The server answered ${response.status}.`,
			);
		}
		return await response.json();
	};

	const versionsOf = (reprojectRunId: string) =>
		reprojectRuns?.find((run) => run.reprojectRunId === reprojectRunId);

	const startReprojectAction = async (
		mode: string,
		fromVersion: string,
		toVersion: string,
		rangeStart?: string,
		rangeEnd?: string,
	) =>
		runAction("start", "start the reprojection", {
			action: "start_reproject",
			mode,
			fromVersion,
			toVersion,
			rangeStart,
			rangeEnd,
		});

	const compareReprojectAction = async (reprojectRunId: string) => {
		const run = versionsOf(reprojectRunId);
		return perform(
			"compare",
			run
				? `compare ${run.fromVersion} and ${run.toVersion}`
				: "compare that run",
			async () => {
				const result = await ask({
					action: "compare_reproject",
					reprojectRunId,
				});
				reprojectDiff = result.diff
					? {
							...result.diff,
							fromVersion: run?.fromVersion,
							toVersion: run?.toVersion,
						}
					: null;
			},
			reprojectRunId,
		);
	};

	const swapReprojectAction = async (reprojectRunId: string) =>
		runAction(
			"swap",
			`swap to ${versionsOf(reprojectRunId)?.toVersion ?? "that version"}`,
			{
				action: "swap_reproject",
				reprojectRunId,
			},
		);

	const rollbackReprojectAction = async (reprojectRunId: string) =>
		runAction(
			"rollback",
			`roll back to ${versionsOf(reprojectRunId)?.fromVersion ?? "the earlier version"}`,
			{ action: "rollback_reproject", reprojectRunId },
		);

	const emitArticleUrlBackfillAction = async (
		maxArticles: number,
		dryRun: boolean,
	) =>
		perform("links", "fix the empty links", async () => {
			const result = await ask({
				action: "emit_article_url_backfill",
				maxArticles,
				dryRun,
			});
			urlBackfillResult = (result.result ??
				null) as ArticleUrlBackfillResultData | null;
		});

	const runAuditAction = async (
		projectionName: string,
		projectionVersion: string,
		sampleSize: number,
	) =>
		perform("audit", "run the audit", async () => {
			const result = await ask({
				action: "run_audit",
				projectionName,
				projectionVersion,
				sampleSize,
			});
			auditResult = result.audit ?? null;
		});

	return {
		seed,
		get health() {
			return health;
		},
		get flags() {
			return flags;
		},
		get sloStatus() {
			return sloStatus;
		},
		get reprojectRuns() {
			return reprojectRuns;
		},
		get reprojectDiff() {
			return reprojectDiff;
		},
		get auditResult() {
			return auditResult;
		},
		get urlBackfillResult() {
			return urlBackfillResult;
		},
		get systemMetrics() {
			return systemMetrics;
		},
		get sliHistory() {
			return sliHistory;
		},
		get error() {
			return error;
		},
		get refreshing() {
			return refreshing;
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
		get activeJobId() {
			return activeJobId;
		},
		get lastUpdatedAt() {
			return lastUpdatedAt;
		},
		get stale() {
			return stale;
		},
		triggerBackfill: async (projectionVersion: number) =>
			runAction("backfill", "start the backfill", {
				action: "trigger",
				projectionVersion,
			}),
		emitArticleUrlBackfill: emitArticleUrlBackfillAction,
		pauseBackfill: async (jobId: string) =>
			runAction("pause", "pause that backfill", { action: "pause", jobId }),
		resumeBackfill: async (jobId: string) =>
			runAction("resume", "resume that backfill", { action: "resume", jobId }),
		startReproject: startReprojectAction,
		compareReproject: compareReprojectAction,
		swapReproject: swapReprojectAction,
		rollbackReproject: rollbackReprojectAction,
		runAudit: runAuditAction,
		fetchData,
		startPolling,
		stopPolling,
	};
}
