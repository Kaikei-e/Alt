import { describe, expect, it } from "vitest";
import { formatDate, formatTime } from "#lib/ui/format.js";
import {
	buildMockDegradedRecapCardsResponse,
	buildMockEmptyRecapCardsResponse,
	buildMockRecapCardsResponse,
} from "../../../../../tests/e2e/fixtures/factories";
import * as cardsState from "./cards-state";
import {
	determineCardsPageState,
	formatJobWindow,
	getCardsEmptyMessage,
} from "./cards-state";

describe("Topic Cards Page State Machine", () => {
	it("returns 'loading' when isLoading is true", () => {
		const state = determineCardsPageState({
			isLoading: true,
			error: null,
			data: null,
		});
		expect(state).toBe("loading");
	});

	it("returns 'error' when error is present", () => {
		const state = determineCardsPageState({
			isLoading: false,
			error: new Error("Network failure"),
			data: null,
		});
		expect(state).toBe("error");
	});

	it("returns 'empty' when data has null job", () => {
		const emptyData = buildMockEmptyRecapCardsResponse();
		const state = determineCardsPageState({
			isLoading: false,
			error: null,
			data: emptyData,
		});
		expect(state).toBe("empty");
	});

	it("returns 'empty' when cards array is empty even if job exists", () => {
		const state = determineCardsPageState({
			isLoading: false,
			error: null,
			data: {
				job: {
					jobId: "123",
					kickedAt: "2026-09-22T00:00:00Z",
					from: "2026-09-19T00:00:00Z",
					to: "2026-09-22T00:00:00Z",
					paramsVersion: "cards-v0.2",
					cardsSelected: 0,
					degraded: false,
				},
				cards: [],
			},
		});
		expect(state).toBe("empty");
	});

	it("returns 'degraded' when job.degraded is true and cards are present", () => {
		const degradedData = buildMockDegradedRecapCardsResponse();
		const state = determineCardsPageState({
			isLoading: false,
			error: null,
			data: degradedData,
		});
		expect(state).toBe("degraded");
	});

	it("returns 'populated' when job is not degraded and cards are present", () => {
		const populatedData = buildMockRecapCardsResponse();
		const state = determineCardsPageState({
			isLoading: false,
			error: null,
			data: populatedData,
		});
		expect(state).toBe("populated");
	});
});

describe("formatJobWindow", () => {
	it("says from when to when, with the time", () => {
		const from = "2026-09-19T17:00:00Z";
		const to = "2026-09-22T17:00:00Z";

		expect(formatJobWindow(from, to)).toBe(
			`${formatDate(from)}, ${formatTime(from)} to ${formatDate(to)}, ${formatTime(to)}`,
		);
	});

	it("names the year of a day that is not in this one", () => {
		const formatted = formatJobWindow(
			"2001-06-10T12:00:00Z",
			"2001-06-11T12:00:00Z",
		);
		expect(formatted).toContain("Jun 10, 2001");
		expect(formatted).toContain("Jun 11, 2001");
	});

	it("returns empty string if invalid dates are passed", () => {
		expect(formatJobWindow("", "")).toBe("");
		expect(formatJobWindow("invalid", "dates")).toBe("");
	});
});

describe("getCardsEmptyMessage", () => {
	it("returns 'No topic cards were selected in the latest run.' when hasJob is true", () => {
		expect(getCardsEmptyMessage(true)).toBe(
			"No topic cards were selected in the latest run.",
		);
	});

	it("returns 'Topic cards will appear here after the first daily run.' when hasJob is false", () => {
		expect(getCardsEmptyMessage(false)).toBe(
			"Topic cards will appear here after the first daily run.",
		);
	});
});

describe("removed duplicate helpers", () => {
	it("does not export getTopicCardsNotice or formatCardTimestamp (unified in surface-status)", () => {
		expect("getTopicCardsNotice" in cardsState).toBe(false);
		expect("formatCardTimestamp" in cardsState).toBe(false);
	});
});
