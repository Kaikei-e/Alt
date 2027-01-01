import { describe, expect, it } from "vitest";
import type { StatusTransition } from "#lib/schema/dashboard.js";
import {
	calculateBarWidth,
	calculateDurationSecs,
	calculateJobMetrics,
	calculateStageDurations,
	formatDurationWithUnits,
	getPerformanceLabel,
} from "./stageMetrics";

describe("stageMetrics", () => {
	describe("calculateDurationSecs", () => {
		it("calculates duration between two timestamps correctly", () => {
			const start = "2025-01-20T10:00:00Z";
			const end = "2025-01-20T10:05:30Z";
			expect(calculateDurationSecs(start, end)).toBe(330); // 5 min 30 sec
		});

		it("returns 0 for same timestamps", () => {
			const time = "2025-01-20T10:00:00Z";
			expect(calculateDurationSecs(time, time)).toBe(0);
		});

		it("returns 0 for negative duration", () => {
			const start = "2025-01-20T10:05:00Z";
			const end = "2025-01-20T10:00:00Z";
			expect(calculateDurationSecs(start, end)).toBe(0);
		});
	});

	// recap-worker writes one `running` row per stage, when that stage has finished.
	describe("calculateStageDurations", () => {
		const kicked = "2025-01-20T10:00:00Z";
		const row = (id: number, stage: string | null, at: string) => ({
			id,
			status: stage ? ("running" as const) : ("failed" as const),
			stage,
			transitioned_at: `2025-01-20T${at}Z`,
			reason: null,
			actor: "system" as const,
		});

		it("returns pending stages for empty history", () => {
			const result = calculateStageDurations([], kicked, "pending");
			expect(result).toHaveLength(8);
			expect(result.every((s) => s.status === "pending")).toBe(true);
		});

		it("times each stage from the row before it, the first from the kick", () => {
			const result = calculateStageDurations(
				[
					row(1, "fetch", "10:01:00"),
					row(2, "preprocess", "10:03:00"),
					row(3, null, "10:09:00"),
				],
				kicked,
				"failed",
			);

			expect(result.map((s) => [s.status, s.durationSecs]).slice(0, 3)).toEqual(
				[
					["completed", 60],
					["completed", 120],
					["pending", 0],
				],
			);
		});

		it("counts a stage without a row as done when a later one has finished", () => {
			const result = calculateStageDurations(
				[row(1, "dispatch", "10:05:00")],
				kicked,
				"running",
			);

			expect(result.filter((s) => s.status === "completed")).toHaveLength(7);
		});
	});

	describe("calculateJobMetrics", () => {
		it("calculates performance ratio correctly", () => {
			const history: StatusTransition[] = [
				{
					id: 1,
					status: "running",
					stage: "fetch",
					transitioned_at: "2025-01-20T10:00:00Z",
					reason: null,
					actor: "system",
				},
				{
					id: 2,
					status: "completed",
					stage: "fetch",
					transitioned_at: "2025-01-20T10:05:00Z",
					reason: null,
					actor: "system",
				},
			];

			const result = calculateJobMetrics(
				history,
				"2025-01-20T10:00:00Z",
				"completed",
				300, // 5 minutes total
				250, // 4:10 average
			);

			expect(result.totalDurationSecs).toBe(300);
			expect(result.performanceRatio).toBeCloseTo(1.2); // slower than average
		});

		it("returns null ratio when average is not available", () => {
			const result = calculateJobMetrics(
				[],
				"2025-01-20T10:00:00Z",
				"completed",
				300,
				null,
			);

			expect(result.performanceRatio).toBeNull();
		});
	});

	describe("formatDurationWithUnits", () => {
		it("formats seconds only", () => {
			expect(formatDurationWithUnits(45)).toBe("45s");
		});

		it("formats minutes and seconds", () => {
			expect(formatDurationWithUnits(125)).toBe("2m 5s");
		});

		it("formats minutes only when no remainder", () => {
			expect(formatDurationWithUnits(120)).toBe("2m");
		});

		it("formats hours and minutes", () => {
			expect(formatDurationWithUnits(3725)).toBe("1h 2m");
		});

		it("returns dash for zero", () => {
			expect(formatDurationWithUnits(0)).toBe("-");
		});
	});

	describe("getPerformanceLabel", () => {
		it("returns green for fast performance", () => {
			expect(getPerformanceLabel(0.5)).toEqual({
				label: "Fast",
				color: "green",
			});
			expect(getPerformanceLabel(0.8)).toEqual({
				label: "Fast",
				color: "green",
			});
		});

		it("returns amber for normal performance", () => {
			expect(getPerformanceLabel(0.9)).toEqual({
				label: "Normal",
				color: "amber",
			});
			expect(getPerformanceLabel(1.0)).toEqual({
				label: "Normal",
				color: "amber",
			});
			expect(getPerformanceLabel(1.2)).toEqual({
				label: "Normal",
				color: "amber",
			});
		});

		it("returns red for slow performance", () => {
			expect(getPerformanceLabel(1.3)).toEqual({ label: "Slow", color: "red" });
			expect(getPerformanceLabel(2.0)).toEqual({ label: "Slow", color: "red" });
		});

		it("returns gray for null ratio", () => {
			expect(getPerformanceLabel(null)).toEqual({ label: "-", color: "gray" });
		});
	});

	describe("calculateBarWidth", () => {
		it("calculates percentage correctly", () => {
			expect(calculateBarWidth(50, 100)).toBe(50);
			expect(calculateBarWidth(75, 100)).toBe(75);
		});

		it("returns 0 for zero values", () => {
			expect(calculateBarWidth(0, 100)).toBe(0);
			expect(calculateBarWidth(50, 0)).toBe(0);
		});

		it("returns 100 for max value", () => {
			expect(calculateBarWidth(100, 100)).toBe(100);
		});
	});
});
