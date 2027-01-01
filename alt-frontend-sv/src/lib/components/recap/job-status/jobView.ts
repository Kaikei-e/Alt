import {
	type ActiveJobInfo,
	type GenreStatusType,
	getStageLabel,
	type JobStatus,
	PIPELINE_STAGES,
	type PipelineStage,
	type RecentJobSummary,
	type StatusTransition,
	type TriggerSource,
} from "#lib/schema/dashboard.js";
import type { Tone } from "#lib/ui/Mark.svelte";
import {
	formatSubStageProgress,
	inferStageCompletion,
	shouldShowSubStageProgress,
} from "#lib/utils/pipelineProgress.js";
import { calculateStageDurations } from "#lib/utils/stageMetrics.js";

const STATES: Record<JobStatus | GenreStatusType, [Tone, string]> = {
	pending: ["none", "Waiting"],
	running: ["none", "Running"],
	completed: ["ok", "Done"],
	succeeded: ["ok", "Done"],
	morning_completed: ["ok", "Morning update"],
	failed: ["bad", "Failed"],
};

export function stateOf(status: JobStatus | GenreStatusType) {
	const [tone, label] = STATES[status] ?? ["none", words(status)];
	return { tone, label };
}

/** `18 s`, `4 m 05 s`, `1 h 02 m` */
export function span(secs: number | null): string {
	if (secs === null) return "–";
	const two = (n: number) => String(n).padStart(2, "0");
	if (secs < 60) return `${secs} s`;
	if (secs < 3600) return `${Math.floor(secs / 60)} m ${two(secs % 60)} s`;
	return `${Math.floor(secs / 3600)} h ${two(Math.floor((secs % 3600) / 60))} m`;
}

export function words(identifier: string): string {
	const spaced = identifier.replaceAll("_", " ");
	return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}

/** The server may name a stage this build does not know. */
export function stageName(stage: string): string {
	return getStageLabel(stage as PipelineStage) ?? words(stage);
}

export function startedBy(source: TriggerSource): string {
	if (source === "user") return "you";
	return source === "morning" ? "Morning update" : "System";
}

export function stagesDone(job: RecentJobSummary): number {
	return calculateStageDurations(
		job.status_history,
		job.kicked_at,
		job.status,
	).filter((s) => s.status === "completed" && !failedAt(job, s.stage)).length;
}

function failedAt(job: RecentJobSummary, stage: string): boolean {
	return job.status === "failed" && job.last_stage === stage;
}

export function stageRows(job: ActiveJobInfo, history: StatusTransition[]) {
	const timed = calculateStageDurations(history, job.kicked_at, job.status);
	return PIPELINE_STAGES.map((stage, index) => {
		const status = inferStageCompletion(
			stage,
			index,
			job.stages_completed,
			job.current_stage,
			job.stage_index,
		);
		const sub = job.sub_stage_progress;
		const secs = timed[index]?.durationSecs ?? 0;
		const count = shouldShowSubStageProgress(stage, status, sub)
			? formatSubStageProgress(sub as NonNullable<typeof sub>).replace(
					"/",
					" of ",
				)
			: undefined;
		const took = status === "completed" && secs > 0 ? span(secs) : "–";
		const { tone, label } = stateOf(status);
		return {
			stage,
			status,
			tone,
			name: stageName(stage),
			state: label,
			detail: count ?? took,
		};
	});
}
