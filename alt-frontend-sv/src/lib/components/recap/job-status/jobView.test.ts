import { describe, expect, it } from "vitest";
import type { ActiveJobInfo, RecentJobSummary } from "#lib/schema/dashboard.js";
import {
	JOB_PROGRESS_RESPONSE,
	JOB_PROGRESS_WITH_ACTIVE_JOB,
} from "../../../../../tests/e2e/fixtures/mockData";
import {
	activeDone,
	doneCount,
	genreName,
	kindOf,
	span,
	stageRows,
	stateOf,
	words,
} from "./jobView";

const recent = JOB_PROGRESS_RESPONSE.recent_jobs as [
	RecentJobSummary,
	RecentJobSummary,
];
const active = JOB_PROGRESS_WITH_ACTIVE_JOB.active_job as ActiveJobInfo;

describe("job status wording", () => {
	it("writes a duration with its units, and a dash for none", () => {
		expect([null, 18, 245, 3720].map(span)).toEqual([
			"–",
			"18 s",
			"4 m 05 s",
			"1 h 02 m",
		]);
	});

	it("says every state in words, with a shape", () => {
		expect(stateOf("completed")).toEqual({ tone: "ok", label: "Done" });
		expect(stateOf("failed")).toEqual({ tone: "bad", label: "Failed" });
		expect(stateOf("pending")).toEqual({ tone: "none", label: "Waiting" });
		expect(stateOf("morning_completed").label).toBe("Done");
	});

	it("reads an identifier as words", () => {
		expect(words("software_dev")).toBe("Software dev");
	});

	it("counts the stages written as finished, whether or not the job got further", () => {
		expect(recent.map(doneCount)).toEqual([8, 3]);
		expect(activeDone(active)).toBe(6);
	});

	it("tells a recap from the other jobs that share the list", () => {
		expect(kindOf(recent[0])).toBe("recap");
		expect(kindOf({ status: "morning_completed" })).toBe("morning");
		expect(kindOf({ status: "running", current_stage: "morning_fetch" })).toBe(
			"morning",
		);
		expect(kindOf({ status: "failed", last_stage: "cards_pipeline" })).toBe(
			"cards",
		);
	});

	it("names a sub-cluster of a genre with its number", () => {
		expect(genreName("ai_data_001")).toBe("AI data 001");
	});

	it("runs the first unfinished stage, timing each from the row before it", () => {
		const history = JOB_PROGRESS_WITH_ACTIVE_JOB.recent_jobs[0]
			?.status_history as RecentJobSummary["status_history"];
		const rows = stageRows(active, history);
		expect(rows.map((r) => [r.name, r.state, r.detail])).toEqual([
			["Fetch", "Done", "45 s"],
			["Preprocess", "Done", "45 s"],
			["Dedup", "Done", "30 s"],
			["Genre", "Done", "30 s"],
			["Select", "Done", "30 s"],
			["Evidence", "Done", "5 s"],
			["Dispatch", "Running", "1 of 30"],
			["Persist", "Waiting", "–"],
		]);
	});

	it("does not guess the kind of a job that has no stage yet", () => {
		expect(kindOf({ status: "pending", trigger_source: "system" })).toBe(
			"unknown",
		);
		expect(kindOf({ status: "failed", trigger_source: "user" })).toBe("recap");
		expect(kindOf({ status: "completed", trigger_source: "system" })).toBe(
			"recap",
		);
	});
});
