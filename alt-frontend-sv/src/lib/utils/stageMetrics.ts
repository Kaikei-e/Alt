import type {
	JobStatus,
	PipelineStage,
	StatusTransition,
} from "#lib/schema/dashboard.js";
import { PIPELINE_STAGES } from "#lib/schema/dashboard.js";

/**
 * Represents the duration metrics for a single pipeline stage
 */
export interface StageDuration {
	stage: PipelineStage;
	durationSecs: number;
	startedAt: string | null;
	completedAt: string | null;
	status: "completed" | "running" | "pending" | "skipped";
}

/**
 * Represents the complete metrics for a job
 */
export interface JobMetrics {
	totalDurationSecs: number;
	stageDurations: StageDuration[];
	avgDurationSecs: number | null;
	performanceRatio: number | null; // < 1 = faster than avg, > 1 = slower
}

/**
 * Calculate duration in seconds between two ISO timestamps
 */
export function calculateDurationSecs(
	startIso: string,
	endIso: string,
): number {
	const start = new Date(startIso).getTime();
	const end = new Date(endIso).getTime();
	return Math.max(0, Math.round((end - start) / 1000));
}

/** recap-worker writes a stage's row once it has finished, so it lasted since the row before. */
export function calculateStageDurations(
	statusHistory: StatusTransition[],
	jobKickedAt: string,
	jobStatus: JobStatus,
): StageDuration[] {
	const taken = new Map<string, { start: string; end: string; secs: number }>();
	let previous = jobKickedAt;
	for (const row of [...statusHistory].sort((a, b) => a.id - b.id)) {
		if (row.stage) {
			const end = row.transitioned_at;
			const secs = calculateDurationSecs(previous, end);
			taken.set(row.stage, { start: previous, end, secs });
		}
		previous = row.transitioned_at;
	}
	const reached = PIPELINE_STAGES.reduce(
		(last, stage, index) => (taken.has(stage) ? index : last),
		jobStatus === "completed" ? PIPELINE_STAGES.length - 1 : -1,
	);
	return PIPELINE_STAGES.map((stage, index) => {
		const timing = taken.get(stage);
		return {
			stage,
			durationSecs: timing?.secs ?? 0,
			startedAt: timing?.start ?? null,
			completedAt: timing?.end ?? null,
			status: index <= reached ? "completed" : "pending",
		};
	});
}

/**
 * Calculate complete job metrics including performance comparison
 */
export function calculateJobMetrics(
	statusHistory: StatusTransition[],
	jobKickedAt: string,
	jobStatus: JobStatus,
	totalDurationSecs: number | null,
	avgDurationSecs: number | null,
): JobMetrics {
	const stageDurations = calculateStageDurations(
		statusHistory,
		jobKickedAt,
		jobStatus,
	);

	const actualTotal =
		totalDurationSecs ??
		stageDurations.reduce((sum, s) => sum + s.durationSecs, 0);

	let performanceRatio: number | null = null;
	if (avgDurationSecs && avgDurationSecs > 0 && actualTotal > 0) {
		performanceRatio = actualTotal / avgDurationSecs;
	}

	return {
		totalDurationSecs: actualTotal,
		stageDurations,
		avgDurationSecs,
		performanceRatio,
	};
}

/**
 * Get performance label based on ratio
 */
export function getPerformanceLabel(ratio: number | null): {
	label: string;
	color: "green" | "amber" | "red" | "gray";
} {
	if (ratio === null) {
		return { label: "-", color: "gray" };
	}

	if (ratio <= 0.8) {
		return { label: "Fast", color: "green" };
	} else if (ratio <= 1.2) {
		return { label: "Normal", color: "amber" };
	} else {
		return { label: "Slow", color: "red" };
	}
}
