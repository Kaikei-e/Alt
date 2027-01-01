import type { PipelineStage, SubStageProgress } from "#lib/schema/dashboard.js";

/**
 * Determines if a pipeline stage should show sub-stage progress (n/m format).
 * Currently supports evidence and dispatch stages.
 */
export function shouldShowSubStageProgress(
	stage: PipelineStage,
	status: "completed" | "running" | "pending",
	subStageProgress: SubStageProgress | null | undefined,
): boolean {
	if (status !== "running" || !subStageProgress) {
		return false;
	}

	// Evidence stage shows progress during evidence_building phase
	if (stage === "evidence" && subStageProgress.phase === "evidence_building") {
		return true;
	}

	// Dispatch stage shows progress during clustering or summarization phases
	if (
		stage === "dispatch" &&
		(subStageProgress.phase === "clustering" ||
			subStageProgress.phase === "summarization")
	) {
		return true;
	}

	return false;
}

/**
 * Formats the sub-stage progress as "n/m" string.
 */
export function formatSubStageProgress(
	subStageProgress: SubStageProgress,
): string {
	return `${subStageProgress.completed_genres}/${subStageProgress.total_genres}`;
}
