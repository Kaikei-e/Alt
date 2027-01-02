/** recap-worker writes a summary as its headline and then one point per line. */
export const linesOf = (summary: string) =>
	summary
		.split("\n")
		.map((line) => line.trim())
		.filter(Boolean);

export interface RecapText {
	headline: string;
	point: string;
}

/** Null when there is a single line, which is then the summary itself. */
export function readRecapSummary(summary: string): RecapText | null {
	const [headline, point] = linesOf(summary);
	return headline && point ? { headline, point } : null;
}

export function recapHeadline(summary: string): string {
	return linesOf(summary)[0] ?? "";
}

const INITIALS = new Set(["ai", "tv"]);

/** `software_dev_001` is a sub-cluster of `software_dev`, which reads as `Software dev`. */
export function genreLabel(genre: string): string {
	const words = genre
		.replace(/_\d+$/, "")
		.split("_")
		.map((word) => (INITIALS.has(word) ? word.toUpperCase() : word))
		.join(" ");
	return words.charAt(0).toUpperCase() + words.slice(1);
}
