interface Position {
	chunk: number;
	offset: number;
}

const SPACE = /\s/;
const NAME = "yours";

/** Searches the texts with each run of white space read as `gap`. */
function find(
	chunks: readonly string[],
	excerpt: string,
	gap: "" | " ",
): { start: Position; end: Position } | null {
	const needle = excerpt.trim().replace(/\s+/g, gap);
	if (!needle) return null;
	let text = "";
	const positions: Position[] = [];
	chunks.forEach((value, chunk) => {
		for (let offset = 0; offset < value.length; offset++) {
			let char = value.charAt(offset);
			if (SPACE.test(char)) {
				if (!gap || text.endsWith(gap)) continue;
				char = gap;
			}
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

/** Where a passage sits across consecutive texts: as spaced first, then whatever their white space. */
export function locateExcerpt(
	chunks: readonly string[],
	excerpt: string,
): { start: Position; end: Position } | null {
	return find(chunks, excerpt, " ") ?? find(chunks, excerpt, "");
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
