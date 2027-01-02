import { describe, expect, it } from "vitest";
import type { SubStageProgress } from "#lib/schema/dashboard.js";
import {
	formatSubStageProgress,
	shouldShowSubStageProgress,
} from "./pipelineProgress";

describe("shouldShowSubStageProgress", () => {
	const createProgress = (
		phase: "evidence_building" | "clustering" | "summarization",
		completed: number = 5,
		total: number = 20,
	): SubStageProgress => ({
		phase,
		completed_genres: completed,
		total_genres: total,
	});

	describe("evidence stage", () => {
		it("shows progress when evidence_building phase is active", () => {
			const result = shouldShowSubStageProgress(
				"evidence",
				"running",
				createProgress("evidence_building"),
			);
			expect(result).toBe(true);
		});

		it("does not show progress when clustering phase is active", () => {
			const result = shouldShowSubStageProgress(
				"evidence",
				"running",
				createProgress("clustering"),
			);
			expect(result).toBe(false);
		});

		it("does not show progress when stage is not running", () => {
			const result = shouldShowSubStageProgress(
				"evidence",
				"completed",
				createProgress("evidence_building"),
			);
			expect(result).toBe(false);
		});
	});

	describe("dispatch stage", () => {
		it("shows progress when clustering phase is active", () => {
			const result = shouldShowSubStageProgress(
				"dispatch",
				"running",
				createProgress("clustering"),
			);
			expect(result).toBe(true);
		});

		it("shows progress when summarization phase is active", () => {
			const result = shouldShowSubStageProgress(
				"dispatch",
				"running",
				createProgress("summarization"),
			);
			expect(result).toBe(true);
		});

		it("does not show progress when evidence_building phase is active", () => {
			const result = shouldShowSubStageProgress(
				"dispatch",
				"running",
				createProgress("evidence_building"),
			);
			expect(result).toBe(false);
		});

		it("does not show progress when stage is not running", () => {
			const result = shouldShowSubStageProgress(
				"dispatch",
				"pending",
				createProgress("clustering"),
			);
			expect(result).toBe(false);
		});
	});

	describe("other stages", () => {
		it("does not show progress for fetch stage", () => {
			const result = shouldShowSubStageProgress(
				"fetch",
				"running",
				createProgress("clustering"),
			);
			expect(result).toBe(false);
		});

		it("does not show progress for persist stage", () => {
			const result = shouldShowSubStageProgress(
				"persist",
				"running",
				createProgress("summarization"),
			);
			expect(result).toBe(false);
		});
	});

	describe("edge cases", () => {
		it("returns false when subStageProgress is null", () => {
			const result = shouldShowSubStageProgress("dispatch", "running", null);
			expect(result).toBe(false);
		});

		it("returns false when subStageProgress is undefined", () => {
			const result = shouldShowSubStageProgress(
				"evidence",
				"running",
				undefined,
			);
			expect(result).toBe(false);
		});
	});
});

describe("formatSubStageProgress", () => {
	it("formats progress as n/m string", () => {
		const progress: SubStageProgress = {
			phase: "clustering",
			completed_genres: 5,
			total_genres: 20,
		};
		expect(formatSubStageProgress(progress)).toBe("5/20");
	});

	it("handles zero completed", () => {
		const progress: SubStageProgress = {
			phase: "evidence_building",
			completed_genres: 0,
			total_genres: 15,
		};
		expect(formatSubStageProgress(progress)).toBe("0/15");
	});

	it("handles all completed", () => {
		const progress: SubStageProgress = {
			phase: "summarization",
			completed_genres: 10,
			total_genres: 10,
		};
		expect(formatSubStageProgress(progress)).toBe("10/10");
	});
});
