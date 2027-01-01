/** A preview is the first 140 characters of a Markdown answer, so a mark can be cut in half. */
export function previewText(markdown: string): string {
	return markdown
		.replace(/\[([^\]]*)\]\([^)]*(?:\)|$)/g, "$1")
		.replace(/\s*\[\d+(?:\s*,\s*\d+)*\]/g, "")
		.replace(/\s*\[\d*$/, "")
		.replace(/^[ \t]*(?:#{1,6}|>|[-*+])[ \t]+/gm, "")
		.replace(/\*\*|~~|`/g, "");
}
