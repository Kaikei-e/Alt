import { describe, expect, it } from "vitest";
import {
	formatArticles,
	formatCount,
	formatDate,
	formatMinutes,
	formatSaved,
	formatScreenDate,
	formatTime,
	formatTimeLeft,
	langOf,
	pluralize,
} from "./format";

const now = new Date(2027, 0, 5, 14, 5);

describe("formatDate", () => {
	it("writes this year's date without the year", () => {
		expect(formatDate(new Date(2027, 0, 4), now)).toBe("Jan 4");
	});

	it("adds the year to another year's date", () => {
		expect(formatDate(new Date(2025, 11, 20), now)).toBe("Dec 20, 2025");
	});

	it("reads an ISO string and answers nothing for a broken one", () => {
		expect(formatDate(new Date(2027, 0, 2, 9).toISOString(), now)).toBe(
			"Jan 2",
		);
		expect(formatDate("not a date", now)).toBe("");
		expect(formatDate(undefined, now)).toBe("");
	});
});

it("writes the date beside a screen name with its weekday", () => {
	expect(formatScreenDate(now)).toBe("Tue, Jan 5");
});

it("writes a time on the 24-hour clock", () => {
	expect(formatTime(now)).toBe("14:05");
	expect(formatTime(new Date(2027, 0, 5, 0, 7))).toBe("00:07");
	expect(formatTime("")).toBe("");
});

describe("formatSaved", () => {
	const daysAgo = (days: number) => new Date(2027, 0, 5 - days, 9);

	it("counts calendar days up to thirty", () => {
		expect(formatSaved(daysAgo(0), now)).toBe("saved today");
		expect(formatSaved(new Date(2027, 0, 4, 23, 59), now)).toBe(
			"saved yesterday",
		);
		expect(formatSaved(daysAgo(9), now)).toBe("saved 9 days ago");
		expect(formatSaved(daysAgo(30), now)).toBe("saved 30 days ago");
		expect(formatSaved(daysAgo(-1), now)).toBe("saved today");
		expect(formatSaved(null, now)).toBe("");
	});

	it("turns into a date after thirty days", () => {
		expect(formatSaved(daysAgo(31), now)).toBe("saved Dec 5, 2026");
	});
});

describe("formatTimeLeft", () => {
	const inHours = (hours: number) =>
		new Date(now.getTime() + hours * 3_600_000);

	it("rounds down to whole hours", () => {
		expect(formatTimeLeft(inHours(19.9), now)).toBe("19h left");
		expect(formatTimeLeft(inHours(1), now)).toBe("1h left");
	});

	it("says so under an hour and when the time is up", () => {
		expect(formatTimeLeft(inHours(0.5), now)).toBe("under 1h left");
		expect(formatTimeLeft(inHours(0), now)).toBe("expired");
		expect(formatTimeLeft(inHours(-3), now)).toBe("expired");
	});
});

it("writes counts with separators and the right noun", () => {
	expect(formatCount(48302)).toBe("48,302");
	expect(formatArticles(5)).toBe("5 articles");
	expect(formatArticles(1)).toBe("1 article");
	expect(formatArticles(1906)).toBe("1,906 articles");
	expect(pluralize(0, "takeaway")).toBe("0 takeaways");
	expect(pluralize(2, "query", "queries")).toBe("2 queries");
	expect(formatMinutes(11)).toBe("11 min");
	expect(formatMinutes(0.4)).toBe("1 min");
});

describe("langOf", () => {
	it("calls text with kana Japanese", () => {
		expect(langOf("プラグインを、止める")).toBe("ja");
		expect(langOf("Wasmの隔離")).toBe("ja");
	});

	it("leaves everything else to the page", () => {
		expect(langOf("Compaction is a scheduling problem")).toBeUndefined();
		expect(langOf("量子化")).toBeUndefined();
		expect(langOf(undefined)).toBeUndefined();
	});
});
