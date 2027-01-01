/** The mechanical half of docs/DESIGN_LANGUAGE.md: what a screen must not contain. */

export interface Violation {
	line: number;
	rule: string;
	found: string;
}

/** Every size the type scale and its two documented exceptions (19px tile, 20px desktop row) allow. */
const SIZES_PX = new Set([12, 13, 15, 16, 17, 18, 19, 20, 22, 26, 28, 34, 60]);

const RETIRED_TOKENS =
	/var\(\s*(--(?:alt-ash|alt-secondary|alt-tertiary|alt-terracotta|alt-sage|alt-sand|alt-pink|alt-purple|alt-blue|alt-glass[\w-]*|text-(?:primary|secondary|muted|tertiary)|interactive-text[\w-]*|nav-[\w-]+|surface-hover|surface-blur|action-surface[\w-]*|chip-[\w-]+|skeleton-[\w-]+|recall-[\w-]+|accent-[\w-]+|obs-[\w-]+|badge-[\w-]+|chart-[\w-]+|sidebar[\w-]*|shadow-[\w-]+|card-hover-shadow|toast-[\w-]+|divider-rule|app-bg|destructive|muted|border-color|alt-ink|alt-paper|alt-vermillion|alt-primary-rgb|alt-text-secondary|font-serif|font-sans))\b/g;

const COLOR_NAMES =
	"white|black|red|green|blue|gray|grey|silver|yellow|gold|orange|tomato|crimson|maroon|purple|violet|indigo|navy|teal|cyan|pink|brown|beige|ivory";

function px(size: string): number | undefined {
	const match = size.trim().match(/^(\d*\.?\d+)(px|rem|em)$/);
	if (!match) return undefined;
	const number = Number(match[1]);
	return match[2] === "px" ? number : number * 16;
}

function offScale(size: string): boolean {
	const found = px(size);
	return found !== undefined && !SIZES_PX.has(Math.round(found * 1000) / 1000);
}

/** In a `font` shorthand what follows the slash is the line height. */
function offScaleValue(value: string): boolean {
	const size = value.replace(/\/\s*[\w.()-]+/, "");
	return (
		/\b(?:x{0,2}-(?:small|large)|small(?:er)?|large[r]?)\b/.test(size) ||
		[...size.matchAll(/(\d*\.?\d+)%/g)].some((m) => m[1] !== "100") ||
		[...size.matchAll(/\d*\.?\d+(?:px|rem|em)\b/g)].some((m) => offScale(m[0]))
	);
}

function isThick(widths: string): boolean {
	return widths.split(/\s+/).some((width) => (px(width) ?? 0) >= 2);
}

function blank(text: string): string {
	return text.replace(/[^\n]/g, " ");
}

export function findViolations(source: string): Violation[] {
	const text = withoutComments(source);
	const violations: Violation[] = [];
	const markup = withoutProse(text);
	const classes = classRanges(markup);
	const isClass = (match: RegExpMatchArray) =>
		classes.some(
			([from, to]) => from <= (match.index ?? 0) && (match.index ?? 0) < to,
		);

	function report(
		rule: string,
		pattern: RegExp,
		broken: (match: RegExpMatchArray) => boolean = () => true,
		within = text,
	) {
		for (const match of within.matchAll(pattern)) {
			if (!broken(match)) continue;
			violations.push({
				line: text.slice(0, match.index).split("\n").length,
				rule,
				found: match[0].trim(),
			});
		}
	}

	report(
		"write a color as a token, not as a value",
		/(?<![&\w]|href=["'{`]{0,2}|url\(["']?)#(?:[0-9a-f]{8}|[0-9a-f]{6}|[0-9a-f]{3,4})(?![\w-]|[^;{}<>]*\{)|\b(?:rgba?|hsla?|hwb|ok(?:lch|lab)|color-mix)\(/gi,
		undefined,
		markup,
	);
	report(
		"write a color as a token, not as a value",
		new RegExp(
			`(?:color|background|border(?:-[a-z]+)*|outline|fill|stroke)(?::\\s*|=["'{]+)(?:[^;{}"']*\\s)?(?:${COLOR_NAMES})(?![\\w-])`,
			"g",
		),
	);
	report(
		"take the color from the palette",
		/\b(?:bg|text|border|ring|fill|stroke|from|to)-(?:white|black|(?:gray|slate|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)-\d+)\b/g,
	);
	report(
		"take the size from the type scale",
		/(?<![\w-])font(?:-size)?(?::\s*|=["'{]+)([^;{}"']+)/g,
		(m) => offScaleValue(m[1] ?? ""),
	);
	report(
		"take the size from the type scale",
		/\btext-\[(?:length:)?([^\]]+)\]/g,
		(m) => offScale(m[1] ?? ""),
	);
	report(
		"take the size from the type scale",
		/(?<![\w-])text-(?:xs|sm|base|lg|xl|\dxl)(?![\w-])/g,
		isClass,
	);
	report(
		"stand every letter upright",
		/font-style(?::\s*|=["'{]+)(?:italic|oblique)/g,
	);
	report("stand every letter upright", /(?<![\w-])italic(?![\w-])/g, isClass);
	report(
		"keep corners square",
		/border(?:-[a-z]+){0,2}-radius(?::\s*|=["'{]+)([^;}"']+)/g,
		(m) =>
			!/^(?:0(?:px)?|50%|var\(--radius-(?:none|dot)\))$/.test(
				m[1]?.trim() ?? "",
			),
	);
	report(
		"keep corners square",
		/(?<![\w-])rounded(?:-(?!none\b)[\w[\]./-]+)?(?![\w-])/g,
		isClass,
	);
	report(
		"do not mark a side with a thick band",
		/border-(?:left|inline-start)(?:-width)?:\s*([^;}]+)/g,
		(m) => isThick(m[1] ?? ""),
	);
	report(
		"do not mark a side with a thick band",
		/border-width:\s*\S+\s+(\S+)\s+\S+\s+([^\s;}]+)/g,
		(m) => isThick(m[2] ?? "") && m[1] !== m[2],
	);
	report(
		"do not mark a side with a thick band",
		/(?<![\w-])border-[ls]-(?:[2-9]|\[)/g,
	);
	report("write capitals only at the start", /text-transform:\s*uppercase/g);
	report(
		"write capitals only at the start",
		/(?<![\w-])uppercase(?![\w-])/g,
		isClass,
	);
	report(
		"leave letter spacing alone",
		/letter-spacing(?::\s*|=["'{]+)([^;}"']+)/g,
		(m) => /[1-9]/.test(m[1] ?? ""),
	);
	report("leave letter spacing alone", /(?<![\w-])tracking-[\w[\]./-]+/g);
	report(
		"float nothing on a shadow",
		/(?:box|text)-shadow(?::\s*|=["'{]+)([^;}"']+)/g,
		(m) => !/^none$/.test(m[1]?.trim() ?? ""),
	);
	report(
		"float nothing on a shadow",
		/(?<![\w-])shadow(?:-(?!none\b)[\w[\]()./-]+)?(?![\w-])/g,
		isClass,
	);
	report("float nothing on a shadow", /(?<![\w-])drop-shadow(?![\w])/g);
	report(
		"paint flat",
		/(?:linear|radial|conic)-gradient\(|backdrop-filter|backdrop-blur|(?<![\w-])bg-(?:gradient-to|linear|radial|conic)-[\w[\]-]+/g,
	);
	report(
		"wait with one dot and words",
		/animate-(?:spin|pulse|bounce|shimmer[\w-]*)|\bLoader(?:2|Circle)\b|animation(?:-name)?:[^;}]*\bspin\b/g,
	);
	report(
		"change the layout at 48rem and 64rem only",
		/@media[^{]*?width[^{]*/g,
		(m) =>
			[...m[0].matchAll(/[\d.]+(?:px|r?em)/g)].some(
				([width]) => !/^(?:48|64)rem$/.test(width),
			),
	);
	report(
		"change the layout at 48rem and 64rem only",
		/(?<![\w-])(?:max-)?(?:sm|2xl):|(?<![\w-])(?:min|max)-\[[^\]]+\]:/g,
		isClass,
	);
	report(
		"replace the focus ring when removing it",
		/outline:\s*(?:none|0)\b|(?<![\w-])outline-(?:none|hidden)(?![\w-])/g,
		() => !text.includes("var(--rule-focus)"),
	);
	report("use the current token names", RETIRED_TOKENS);
	report(
		"say what could not be done with “Could not”",
		/\b(?:Failed to|Unable to|Error loading|Try again|Couldn['’]t)\b/g,
		(m) =>
			!/(?:console\.\w+|new \w*Error)\([^;]*$/.test(text.slice(0, m.index)),
	);
	report(
		"write dates and counts through #lib/ui/format",
		/\.toLocale(?:Date|Time)?String\(|Intl\.(?:DateTime|Number)Format\(/g,
	);

	return violations.sort((a, b) => a.line - b.line);
}

/** A token that no stylesheet declares paints nothing at all. */
export function findUndeclared(
	source: string,
	declared: ReadonlySet<string>,
): Violation[] {
	const text = withoutComments(source);
	const own = new Set(
		[...text.matchAll(/(--[\w-]+)["'`]?\s*(?::|=\{|=")/g)].map((m) => m[1]),
	);
	return [...text.matchAll(/var\(\s*(--[\w-]+)\s*\)|-\((--[\w-]+)\)/g)]
		.map((m) => ({ found: m[1] ?? m[2] ?? "", index: m.index }))
		.filter(({ found }) => !declared.has(found) && !own.has(found))
		.map(({ found, index }) => ({
			line: text.slice(0, index).split("\n").length,
			rule: "name a token that is declared",
			found,
		}));
}

function withoutComments(source: string): string {
	return source
		.replace(/<!--[\s\S]*?-->/g, blank)
		.replace(/\/\*[\s\S]*?\*\//g, blank)
		.replace(/(^|[\s;{}])\/\/[^\n]*/g, blank);
}

/** What a reader reads, blanked out; a `>` after `=` opens a function body, not a text. */
function withoutProse(text: string): string {
	return text.replace(
		/<(style|script)[\s\S]*?<\/\1>|(?<!=)>[^<{]*/g,
		(found, block) => (block ? found : blank(found)),
	);
}

/** Class names live in quotes, outside the style block and the other attributes. */
function classRanges(text: string): [number, number][] {
	const markup = text.replace(/<style[\s\S]*?<\/style>/g, blank);
	return [
		...markup.matchAll(
			/([\w:-]+=)?("[^"<]*"|'[^'<\n]*')|`[^`]*`|(?<=\sclass:)[\w-]+/g,
		),
	]
		.filter((m) => !m[1] || /class/i.test(m[1]))
		.filter((m) => !/^["'`][A-Z][a-z]* /.test(m[2] ?? m[0]))
		.map((m) => [m.index, m.index + m[0].length]);
}
