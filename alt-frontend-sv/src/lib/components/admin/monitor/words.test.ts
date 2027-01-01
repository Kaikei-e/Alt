import { describe, expect, it } from "vitest";
import type { AttentionItem, ServiceRow } from "./model";
import { headline, serviceState, stateOf } from "./words";

const row = (patch: Partial<ServiceRow>) =>
	({
		service: "alt-backend",
		targetsUp: 1,
		targetsTotal: 1,
		severity: "ok",
		reasons: [],
		...patch,
	}) as ServiceRow;
const down = row({
	targetsUp: 0,
	severity: "crit",
	reasons: ["1/1 targets down"],
});
const slow = row({ severity: "warn", reasons: ["p95 1.38s ≥ 1s"] });
const item = { severity: "warn", section: "edge", anchor: "#edge", text: "x" };

describe("system monitor wording", () => {
	it("keeps three states, and says what kind of trouble a service is in", () => {
		expect(stateOf("crit")).toEqual({ tone: "bad", label: "Critical" });
		expect(stateOf("nodata")).toEqual({ tone: "none", label: "No data" });
		expect(serviceState(down).label).toBe("Failed");
		expect(serviceState(slow)).toEqual({ tone: "warn", label: "Slow" });
	});

	it.each([
		[[down, slow, slow], [], "1 service is down, 2 are slow"],
		[[slow], [], "1 service is slow"],
		[[row({})], [item, item], "2 things need attention"],
		[[row({}), row({})], [], "All 2 services are up"],
		[[], [], "Not enough data to judge the system"],
	])("concludes from the counts (%#)", (rows, items, said) => {
		expect(
			headline({
				rows,
				items: items as AttentionItem[],
				alertsAvailable: true,
				asOf: null,
				received: true,
			}),
		).toBe(said);
	});

	it("never claims that everything is up when alerts cannot be read", () => {
		expect(
			headline({
				rows: [row({})],
				items: [],
				alertsAvailable: false,
				asOf: null,
				received: true,
			}),
		).toBe("Not enough data to judge the system");
	});

	it("speaks of the past once the reading is no longer current", () => {
		const input = { items: [], alertsAvailable: true, received: true };
		expect(headline({ ...input, rows: [down], asOf: "12:00:05" })).toBe(
			"At 12:00:05, 1 service was down",
		);
		expect(headline({ ...input, rows: [row({})], asOf: "12:00:05" })).toBe(
			"At 12:00:05, the 1 service was up",
		);
	});

	it("says it is waiting before the first reading", () => {
		expect(
			headline({
				rows: [],
				items: [item as AttentionItem],
				alertsAvailable: false,
				asOf: null,
				received: false,
			}),
		).toBe("Waiting for the first reading");
	});
});
