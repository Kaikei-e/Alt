import { describe, expect, it } from "vitest";
import { getStageLabel } from "./format";
import type { PipelineStage } from "./types";

describe("getStageLabel", () => {
	it("names a stage that this build does not know by its own name", () => {
		expect(getStageLabel("dedup")).toBe("Dedup");
		expect(getStageLabel("cards_persist" as PipelineStage)).toBe(
			"cards_persist",
		);
	});
});
