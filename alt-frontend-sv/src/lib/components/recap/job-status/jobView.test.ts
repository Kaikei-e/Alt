import { describe, expect, it } from "vitest";
import type { ActiveJobInfo, RecentJobSummary } from "#lib/schema/dashboard.js";
import {
	JOB_PROGRESS_RESPONSE,
	JOB_PROGRESS_WITH_ACTIVE_JOB,
} from "../../../../../tests/e2e/fixtures/mockData";
import { span, stageRows, stagesDone, stateOf, words } from "./jobView";

const recent = JOB_PROGRESS_RESPONSE.recent_jobs as [RecentJobSummary];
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
		expect(stateOf("morning_completed").label).toBe("Morning update");
	});

	it("reads an identifier as words", () => {
		expect(words("software_dev")).toBe("Software dev");
	});

	it("counts the stages a finished job went through", () => {
		expect(stagesDone(recent[0])).toBe(8);
	});

	it("puts the eight stages in order, with what is known about each", () => {
		const rows = stageRows(
			{
				...active,
				sub_stage_progress: {
					phase: "evidence_building",
					total_genres: 12,
					completed_genres: 7,
				},
			},
			recent[0].status_history,
		);
		expect(rows.map((r) => [r.name, r.state, r.detail])).toEqual([
			["Fetch", "Done", "45 s"],
			["Preprocess", "Done", "45 s"],
			["Dedup", "Done", "30 s"],
			["Genre", "Done", "30 s"],
			["Select", "Done", "30 s"],
			["Evidence", "Running", "7 of 12"],
			["Dispatch", "Waiting", "–"],
			["Persist", "Waiting", "–"],
		]);
	});
});
