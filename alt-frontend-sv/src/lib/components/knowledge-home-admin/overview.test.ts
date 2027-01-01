import { describe, expect, it } from "vitest";
import { formatLag, headline, isOverdue, lagOf } from "./overview.js";

// The server's own shape: units are words, and only freshness is measured.
const slo = (currentValue: number, extra = {}) => ({
	overallHealth: "healthy",
	slis: [
		{
			name: "freshness",
			currentValue,
			targetValue: 300,
			unit: "seconds",
			status: "meeting",
			errorBudgetConsumedPct: 1,
		},
	],
	errorBudgetWindowDays: 30,
	activeAlerts: [],
	computedAt: "2026-11-27T12:34:56Z",
	...extra,
});

const service = (status: string) => ({
	serviceName: status,
	endpoint: "",
	status,
	latencyMs: 1,
	checkedAt: "",
	errorMessage: "",
});

const state = {
	sloStatus: slo(3),
	serviceHealth: [service("healthy")],
	staleSince: null as string | null,
};

describe("lagOf", () => {
	it("reads the freshness SLI, and -1 as not measured", () => {
		expect(lagOf(slo(3))).toEqual({ seconds: 3, limit: 300 });
		expect(lagOf(slo(-1))).toBe("unmeasured");
		expect(lagOf(null)).toBeNull();
	});
});

describe("formatLag", () => {
	it("writes a duration in the largest useful unit", () => {
		expect(formatLag(3.4)).toBe("3 s");
		expect(formatLag(372)).toBe("6 min");
		expect(formatLag(7_500)).toBe("2 h 5 min");
	});
});

describe("isOverdue", () => {
	it("calls a load old once three polls have gone by without one", () => {
		const loaded = new Date("2026-11-27T12:00:00Z");
		expect(isOverdue(loaded, loaded.getTime() + 30_000)).toBe(false);
		expect(isOverdue(loaded, loaded.getTime() + 30_001)).toBe(true);
		expect(isOverdue(null, loaded.getTime())).toBe(false);
	});
});

describe("headline", () => {
	it("says up to date only when the lag is known and nothing is wrong", () => {
		expect(headline(state)).toBe("The projection is up to date");
	});

	it("puts every known problem in the sentence", () => {
		expect(
			headline({
				...state,
				sloStatus: slo(372),
				serviceHealth: [service("unhealthy"), service("unknown")],
			}),
		).toBe("The projection is 6 min behind, 2 services are not answering");
	});

	it("keeps the one minute warning on the lag", () => {
		expect(headline({ ...state, sloStatus: slo(90) })).toBe(
			"The projection is 1 min behind",
		);
	});

	it("names an unmeasured lag, other missed SLOs and alerts", () => {
		const sloStatus = slo(-1);
		sloStatus.slis.push({
			name: "availability",
			currentValue: 90,
			targetValue: 99.9,
			unit: "percent",
			status: "burning",
			errorBudgetConsumedPct: 60,
		});
		expect(
			headline({
				...state,
				sloStatus: {
					...sloStatus,
					activeAlerts: [
						{
							alertName: "a",
							severity: "warning",
							status: "firing",
							firedAt: "",
							description: "",
						},
					],
				},
			}),
		).toBe(
			"The projection lag could not be measured, 1 SLO is not being met, 1 alert is firing",
		);
	});

	it("does not call it well when the lag was not read", () => {
		expect(headline({ ...state, sloStatus: null })).toBe(
			"The projection lag could not be read",
		);
		expect(
			headline({
				...state,
				sloStatus: null,
				serviceHealth: [service("unhealthy")],
			}),
		).toBe("1 service is not answering");
	});

	it("only says when it last knew, once a refresh has failed", () => {
		expect(headline({ ...state, staleSince: "14:07" })).toBe(
			"The projection was last checked at 14:07",
		);
	});

	it("says it could not check when nothing was ever read", () => {
		expect(
			headline({ sloStatus: null, serviceHealth: [], staleSince: "" }),
		).toBe("Could not check the projection");
	});
});
