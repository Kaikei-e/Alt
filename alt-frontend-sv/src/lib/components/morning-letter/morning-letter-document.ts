/**
 * Pure presentation logic for Morning Letter document.
 * No Svelte imports — testable with vitest server project.
 *
 * Uses structural typing compatible with generated proto types
 * (MorningLetterSection, Timestamp).
 */

import { genreLabel } from "#lib/reading/recap-summary.js";

interface Section {
	key: string;
	title: string;
	bullets: string[];
	genre?: string;
	// Allow additional proto fields via index signature
	[key: string]: unknown;
}

const SECTION_ORDER: Record<string, number> = {
	top3: 0,
	what_changed: 1,
};

const SECTION_DISPLAY_TITLES: Record<string, string> = {
	top3: "Top Stories",
	what_changed: "What Changed",
};

/**
 * Titles the LLM frequently emits that are too generic to display —
 * we shadow them with a better derived title (mapped / genre / theme).
 */
const GENERIC_TITLE_BLOCKLIST = new Set(
	[
		"Need to Know",
		"Today's Headlines",
		"Top Stories",
		"What Changed",
		"Overview",
		"Summary",
	].map((t) => t.toLowerCase()),
);

export function orderSections<T extends Section>(sections: T[]): T[] {
	return [...sections].sort((a, b) => {
		const orderA = SECTION_ORDER[a.key] ?? 100;
		const orderB = SECTION_ORDER[b.key] ?? 100;
		return orderA - orderB;
	});
}

/** The edition's civil date, as that day in the reader's own zone. */
export function civilDate(targetDate: string | undefined): Date | undefined {
	const [year, month, day] = (targetDate ?? "").split("-").map(Number);
	return year && month && day ? new Date(year, month - 1, day) : undefined;
}

export function getSectionDisplayTitle(
	section: Pick<Section, "key" | "title">,
): string {
	const mapped = SECTION_DISPLAY_TITLES[section.key];

	// by_genre:<genre> and by_theme:<slug> → derive from key.
	let derived = "";
	if (section.key.startsWith("by_genre:")) {
		derived = genreLabel(section.key.slice("by_genre:".length));
	} else if (section.key.startsWith("by_theme:")) {
		const theme = section.key.slice("by_theme:".length);
		derived = theme
			.split(/[-_\s]+/)
			.filter(Boolean)
			.map((w) => w.charAt(0).toUpperCase() + w.slice(1))
			.join(" ");
	}

	// The LLM often writes generic titles like "Need to Know" across every
	// section. When we have a better derived/mapped title, prefer it.
	const trimmedTitle = section.title?.trim() ?? "";
	const titleIsGeneric =
		trimmedTitle === "" ||
		GENERIC_TITLE_BLOCKLIST.has(trimmedTitle.toLowerCase());

	if (titleIsGeneric) {
		return mapped || derived || section.key;
	}
	return trimmedTitle;
}

export function deriveWithinHours(targetDate: string | undefined): number {
	if (!targetDate) return 24;

	// Parse civil date by decomposition (no new Date() timezone issues)
	const parts = targetDate.split("-");
	if (parts.length !== 3) return 24;

	const [yearStr, monthStr, dayStr] = parts;
	if (yearStr === undefined || monthStr === undefined || dayStr === undefined) {
		return 24;
	}
	const year = parseInt(yearStr, 10);
	const month = parseInt(monthStr, 10) - 1; // JS months are 0-based
	const day = parseInt(dayStr, 10);

	// Create date at start of day in local timezone
	const targetStart = new Date(year, month, day, 6, 0, 0); // 6 AM
	const now = Date.now();

	const hoursSinceTarget = (now - targetStart.getTime()) / (1000 * 60 * 60);
	const clamped = Math.max(24, Math.min(168, Math.round(hoursSinceTarget)));

	return clamped;
}

// Nothing maps a number in the letter to a source; `x[1]`, `[9001]` and lists are the text's own.
export function stripMarkers(text: string): string {
	return text.replace(/\s*(?<![A-Za-z0-9_\]])(?:\[[1-9]\d?\])+(?!\()/g, "");
}

/** One entry per address; `numberOf[i]` is the entry the i-th citation stands in. */
export function groupCitations<T extends { url: string }>(
	citations: readonly T[],
): { cited: T[]; numberOf: number[] } {
	const cited: T[] = [];
	const numberOf = citations.map((citation) => {
		const found = cited.findIndex((c) => c.url && c.url === citation.url);
		return found >= 0 ? found + 1 : cited.push(citation);
	});
	return { cited, numberOf };
}

const VERBATIM = /(<pre[\s\S]*?<\/pre>|<code[\s\S]*?<\/code>|<[^>]*>)/;
const MARKER = /\[(\d+(?:\s*,\s*\d+)*)\]/g;
const REPEATED = /(<a [^>]*data-cite="\d+"[^>]*>\d+<\/a>)(?:\s*\1)+/g;

/** Runs on sanitised HTML and adds nothing but numbers and `prefix`, which the caller makes up. */
export function linkMarkers(
	html: string,
	numberOf: readonly number[],
	prefix: string,
): string {
	const anchor = (n: number) =>
		`<a class="a-cite" href="#${prefix}-${n}" data-cite="${n}" aria-label="Source ${n}">${n}</a>`;
	return html
		.split(VERBATIM)
		.map((part, index) =>
			index % 2
				? part
				: part.replace(MARKER, (marker, list: string) => {
						const found = list
							.split(",")
							.flatMap((n) => numberOf[Number(n) - 1] ?? []);
						return found.length > 0
							? [...new Set(found)].map(anchor).join(" ")
							: marker;
					}),
		)
		.join("")
		.replace(REPEATED, "$1");
}
