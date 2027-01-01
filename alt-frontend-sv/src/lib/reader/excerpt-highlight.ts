interface Position {
	chunk: number;
	offset: number;
}

const SPACE = /\s/;
const NAME = "yours";

/** Where a passage sits across consecutive texts, whatever their white space. */
export function locateExcerpt(
	chunks: readonly string[],
	excerpt: string,
): { start: Position; end: Position } | null {
	const needle = excerpt.replace(/\s+/g, "");
	if (!needle) return null;
	let text = "";
	const positions: Position[] = [];
	chunks.forEach((value, chunk) => {
		for (let offset = 0; offset < value.length; offset++) {
			const char = value.charAt(offset);
			if (SPACE.test(char)) continue;
			text += char;
			positions.push({ chunk, offset });
		}
	});
	const at = text.indexOf(needle);
	const start = at < 0 ? undefined : positions[at];
	const last = positions[at + needle.length - 1];
	if (!start || !last) return null;
	return {
		start,
		end: { chunk: last.chunk, offset: last.offset + 1 },
	};
}

/** Underlines the passages without touching the DOM; returns how to take the lines away. */
export function markExcerpts(
	root: Element,
	excerpts: readonly string[],
): () => void {
	if (typeof Highlight === "undefined" || !CSS.highlights) return () => {};
	const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
	const nodes: Node[] = [];
	while (walker.nextNode()) nodes.push(walker.currentNode);
	const texts = nodes.map((node) => node.textContent ?? "");

	const highlight = CSS.highlights.get(NAME) ?? new Highlight();
	const ranges: Range[] = [];
	for (const excerpt of excerpts) {
		const found = locateExcerpt(texts, excerpt);
		const first = found && nodes[found.start.chunk];
		const last = found && nodes[found.end.chunk];
		if (!found || !first || !last) continue;
		const range = new Range();
		range.setStart(first, found.start.offset);
		range.setEnd(last, found.end.offset);
		highlight.add(range);
		ranges.push(range);
	}
	CSS.highlights.set(NAME, highlight);

	return () => {
		for (const range of ranges) highlight.delete(range);
		if (highlight.size === 0) CSS.highlights.delete(NAME);
	};
}
