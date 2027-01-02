/** Every date, time and count on screen. The reader sees one form for each, whatever the device. */

type When = Date | string | null | undefined;

const DAY_MS = 86_400_000;
const HOUR_MS = 3_600_000;

const monthDay = new Intl.DateTimeFormat("en-US", {
	month: "short",
	day: "numeric",
});
const monthDayYear = new Intl.DateTimeFormat("en-US", {
	month: "short",
	day: "numeric",
	year: "numeric",
});
const weekdayMonthDay = new Intl.DateTimeFormat("en-US", {
	weekday: "short",
	month: "short",
	day: "numeric",
});
const clock = new Intl.DateTimeFormat("en-US", {
	hour: "2-digit",
	minute: "2-digit",
	hourCycle: "h23",
});
const count = new Intl.NumberFormat("en-US");

function toDate(when: When): Date | undefined {
	if (!when) return undefined;
	const date = new Date(when);
	return Number.isNaN(date.getTime()) ? undefined : date;
}

/** Stands before the number of a source: a gap that keeps it on the line of the words it belongs to. */
export const CITE_GAP = "\u00a0\u2060";

/** `Jan 5`, or `Dec 20, 2025` in another year. */
export function formatDate(when: When, now = new Date()): string {
	const date = toDate(when);
	if (!date) return "";
	return date.getFullYear() === now.getFullYear()
		? monthDay.format(date)
		: monthDayYear.format(date);
}

/** `Tue, Jan 5`, beside a screen's name and above a day's rows. */
export function formatScreenDate(when: When = new Date()): string {
	const date = toDate(when);
	return date ? weekdayMonthDay.format(date) : "";
}

/** `14:05` */
export function formatTime(when: When): string {
	const date = toDate(when);
	return date ? clock.format(date) : "";
}

/** `saved 9 days ago`, or the date once thirty days have passed. */
export function formatSaved(when: When, now = new Date()): string {
	const date = toDate(when);
	if (!date) return "";
	const midnight = (d: Date) =>
		Date.UTC(d.getFullYear(), d.getMonth(), d.getDate());
	const days = Math.round((midnight(now) - midnight(date)) / DAY_MS);
	if (days <= 0) return "saved today";
	if (days === 1) return "saved yesterday";
	if (days <= 30) return `saved ${days} days ago`;
	return `saved ${formatDate(date, now)}`;
}

/** `19h left` */
export function formatTimeLeft(until: When, now = new Date()): string {
	const date = toDate(until);
	if (!date) return "";
	const left = date.getTime() - now.getTime();
	if (left <= 0) return "expired";
	return left < HOUR_MS
		? "under 1h left"
		: `${Math.floor(left / HOUR_MS)}h left`;
}

/** `48,302` */
export function formatCount(n: number): string {
	return count.format(n);
}

/** `1 article`, `2 queries` */
export function pluralize(n: number, one: string, many = `${one}s`): string {
	return `${formatCount(n)} ${n === 1 ? one : many}`;
}

export function formatArticles(n: number): string {
	return pluralize(n, "article");
}

/** `11 min` */
export function formatMinutes(minutes: number): string {
	return `${formatCount(Math.max(1, Math.round(minutes)))} min`;
}

/** The `lang` of a title or a note. The page is English, so only Japanese has to say so. */
export function langOf(text: string | null | undefined): "ja" | undefined {
	return text && /[\u3040-\u30ff]/.test(text) ? "ja" : undefined;
}
