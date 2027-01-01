import { formatDate, formatScreenDate } from "#lib/ui/format.js";

/** The heading over a day's rows: `Today`, `Mon, Jan 4`, or `Dec 20, 2025` in another year. */
export function dayLabel(
	when: string | null | undefined,
	now = new Date(),
): string {
	const date = new Date(when || Number.NaN);
	if (Number.isNaN(date.getTime())) return "";
	if (date.toDateString() === now.toDateString()) return "Today";
	return date.getFullYear() === now.getFullYear()
		? formatScreenDate(date)
		: formatDate(date, now);
}

/** A list item names no feed, so the host of its link is what says where it came from. */
export function sourceHost(link: string): string {
	try {
		return new URL(link).hostname.replace(/^www\./, "");
	} catch {
		return "";
	}
}
