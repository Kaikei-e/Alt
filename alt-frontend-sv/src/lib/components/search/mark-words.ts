export type MarkedPart = { text: string; hit: boolean };

/** Splits `text` where it holds a word of the query, so that word can be set in bold. */
export function markWords(text: string, query: string): MarkedPart[] {
	const words = query
		.split(/\s+/)
		.filter(Boolean)
		.sort((a, b) => b.length - a.length)
		.map((word) => word.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
	if (words.length === 0) return [{ text, hit: false }];
	return text
		.split(new RegExp(`(${words.join("|")})`, "giu"))
		.map((part, i) => ({ text: part, hit: i % 2 === 1 }))
		.filter((part) => part.text !== "");
}
