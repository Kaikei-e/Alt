import { genreLabel } from "#lib/reading/recap-summary.js";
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
	shouldShowSubStageProgress,
} from "#lib/utils/pipelineProgress.js";
import { calculateStageDurations } from "#lib/utils/stageMetrics.js";

const STATES: Record<JobStatus | GenreStatusType, [Tone, string]> = {
	pending: ["none", "Waiting"],
	running: ["none", "Running"],
	completed: ["ok", "Done"],
	succeeded: ["ok", "Done"],
	morning_completed: ["ok", "Done"],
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
	return source === "morning" ? "morning update" : "system";
}

/** `ai_data_001` reads as `AI data 001`. */
export function genreName(genre: string): string {
	const number = /_(\d+)$/.exec(genre)?.[1];
	return number ? `${genreLabel(genre)} ${number}` : genreLabel(genre);
}

export type JobKind = "recap" | "morning" | "cards" | "unknown";

export const KINDS: Record<JobKind, string> = {
	recap: "Recap",
	morning: "Morning update",
	cards: "Topic cards",
	unknown: "Unknown",
};

/** Morning updates and topic cards share the job table with recaps. */
export function kindOf(job: {
	status: JobStatus;
	last_stage?: string | null;
	current_stage?: string | null;
	status_history?: StatusTransition[];
	trigger_source?: TriggerSource;
}): JobKind {
	const stages = [
		job.last_stage,
		job.current_stage,
		...(job.status_history ?? []).map((row) => row.stage),
	];
	const prefixed = (prefix: string) =>
		stages.some((stage) => stage?.startsWith(prefix));
	if (job.status === "morning_completed" || prefixed("morning_")) {
		return "morning";
	}
	if (prefixed("cards_")) return "cards";
	// Only the reader starts recaps alone: the worker reports both other kinds as the system's.
	const recap =
		stages.some(Boolean) ||
		job.status === "completed" ||
		job.trigger_source === "user";
	return recap ? "recap" : "unknown";
}

function stagesThrough(stages: (string | null | undefined)[]): number {
	return Math.max(
		0,
		...stages.map((s) => PIPELINE_STAGES.indexOf(s as PipelineStage) + 1),
	);
}

/** Every number of stages on the screen comes from here or from `activeDone`. */
export function doneCount(job: RecentJobSummary): number {
	if (job.status === "completed") return PIPELINE_STAGES.length;
	return stagesThrough([
		job.last_stage,
		...job.status_history.map((row) => row.stage),
	]);
}

export function activeDone(job: ActiveJobInfo): number {
	const logged = stagesThrough(job.stages_completed);
	// With sub-stage progress the server names the stage under way, without it the last one finished.
	const named = stagesThrough([job.current_stage]);
	return Math.max(logged, job.sub_stage_progress ? named - 1 : named);
}

export function stageRows(job: ActiveJobInfo, history: StatusTransition[]) {
	const timed = calculateStageDurations(history, job.kicked_at, job.status);
	const done = activeDone(job);
	return PIPELINE_STAGES.map((stage, index) => {
		const status =
			index < done ? "completed" : index === done ? "running" : "pending";
		const sub = job.sub_stage_progress;
		const secs = timed[index]?.durationSecs ?? 0;
		// Evidence building reports no progress: its count is always 0.
		const count =
			sub &&
			sub.phase !== "evidence_building" &&
			shouldShowSubStageProgress(stage, status, sub)
				? formatSubStageProgress(sub).replace("/", " of ")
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
