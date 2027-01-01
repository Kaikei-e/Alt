/**
 * The mechanical half of docs/DESIGN_LANGUAGE.md: what a screen must not contain.
 * `design-rules.test.ts` runs this over every `.svelte` file.
 */

export interface Violation {
	line: number;
	rule: string;
	found: string;
}

/** Every size the type scale and its two documented exceptions (19px tile, 20px desktop row) allow. */
const SIZES_PX = new Set([12, 13, 15, 16, 17, 18, 19, 20, 22, 26, 28, 34, 60]);

const RETIRED_TOKENS =
	/var\(\s*(--(?:alt-ash|alt-secondary|alt-tertiary|alt-terracotta|alt-sage|alt-sand|alt-pink|alt-purple|alt-blue|alt-glass[\w-]*|text-(?:primary|secondary|muted|tertiary)|interactive-text[\w-]*|nav-[\w-]+|surface-hover|surface-blur|action-surface[\w-]*|chip-[\w-]+|skeleton-[\w-]+|recall-[\w-]+|accent-[\w-]+|obs-[\w-]+|badge-[\w-]+|chart-[\w-]+|sidebar[\w-]*|shadow-[\w-]+|card-hover-shadow|toast-[\w-]+|divider-rule|app-bg|destructive|muted|border-color|alt-ink|alt-paper|alt-vermillion|alt-primary-rgb|alt-text-secondary|font-serif|font-sans))\b/g;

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

function blank(text: string): string {
	return text.replace(/[^\n]/g, " ");
}

export function findViolations(source: string): Violation[] {
	const text = source
		.replace(/<!--[\s\S]*?-->/g, blank)
		.replace(/\/\*[\s\S]*?\*\//g, blank)
		.replace(/(^|[\s;{}])\/\/[^\n]*/g, blank);
	const violations: Violation[] = [];
	const classes = classRanges(text);
	const isClass = (match: RegExpMatchArray) =>
		classes.some(
			([from, to]) => from <= (match.index ?? 0) && (match.index ?? 0) < to,
		);

	function report(
		rule: string,
		pattern: RegExp,
		broken: (match: RegExpMatchArray) => boolean = () => true,
	) {
		for (const match of text.matchAll(pattern)) {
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
		/(?<![&\w])#(?:[0-9a-f]{8}|[0-9a-f]{6}|[0-9a-f]{3,4})(?![\w-])|\b(?:rgba?|hsla?|oklch)\(/gi,
	);
	report(
		"take the color from the palette",
		/\b(?:bg|text|border|ring|fill|stroke|from|to)-(?:white|black|(?:gray|slate|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)-\d+)\b/g,
	);
	report("take the size from the type scale", /font-size:\s*([^;}]+)/g, (m) =>
		[...(m[1] ?? "").matchAll(/\d*\.?\d+(?:px|rem|em)/g)].some((s) =>
			offScale(s[0]),
		),
	);
	report("take the size from the type scale", /\btext-\[([^\]]+)\]/g, (m) =>
		offScale(m[1] ?? ""),
	);
	report(
		"take the size from the type scale",
		/(?<![\w-])text-(?:xs|sm|base|lg|xl|\dxl)(?![\w-])/g,
		isClass,
	);
	report(
		"keep corners square",
		/border(?:-[a-z]+){0,2}-radius:\s*([^;}]+)/g,
		(m) =>
			!/^(?:0(?:px)?|50%|var\(--radius-(?:none|dot)\))$/.test(
				m[1]?.trim() ?? "",
			),
	);
	report(
		"keep corners square",
		/(?<![\w-])rounded(?:-(?!none\b|full\b)[\w[\]./-]+)?(?![\w-])/g,
		isClass,
	);
	report(
		"do not mark a side with a thick band",
		/border-(?:left|inline-start)(?:-width)?:\s*([\d.]+)px/g,
		(m) => Number(m[1]) >= 2,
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
	report("leave letter spacing alone", /letter-spacing:\s*([^;}]+)/g, (m) =>
		/[1-9]/.test(m[1] ?? ""),
	);
	report("leave letter spacing alone", /(?<![\w-])tracking-[\w[\]./-]+/g);
	report(
		"float nothing on a shadow",
		/(?:box|text)-shadow:\s*([^;}]+)/g,
		(m) => !/^none$/.test(m[1]?.trim() ?? ""),
	);
	report(
		"float nothing on a shadow",
		/(?<![\w-])shadow(?:-(?!none\b)[\w[\]()./-]+)?(?![\w-])/g,
		isClass,
	);
	report(
		"paint flat",
		/(?:linear|radial|conic)-gradient\(|backdrop-filter|backdrop-blur/g,
	);
	report(
		"wait with one dot and words",
		/animate-(?:spin|pulse|bounce|shimmer[\w-]*)|\bLoader2\b/g,
	);
	report(
		"replace the focus ring when removing it",
		/outline:\s*(?:none|0)\b|(?<![\w-])outline-(?:none|hidden)(?![\w-])/g,
		() => !text.includes("var(--rule-focus)"),
	);
	report("use the current token names", RETIRED_TOKENS);
	report(
		"say what could not be done with “Could not”",
		/\b(?:Failed to|Unable to|Error loading|Try again)\b/g,
		(m) => !/console\.|new \w*Error\(/.test(lineAt(text, m.index ?? 0)),
	);
	report(
		"write dates through #lib/ui/format",
		/\.toLocale(?:Date|Time)String\(|Intl\.DateTimeFormat\(/g,
	);

	return violations.sort((a, b) => a.line - b.line);
}

function lineAt(text: string, index: number): string {
	const start = text.lastIndexOf("\n", index) + 1;
	const end = text.indexOf("\n", index);
	return text.slice(start, end === -1 ? undefined : end);
}

/** Class names live in quotes, outside the style block; prose that reads the same does not count. */
function classRanges(text: string): [number, number][] {
	const markup = text.replace(/<style[\s\S]*?<\/style>/g, blank);
	return [...markup.matchAll(/"[^"<]*"|`[^`]*`|(?<=\sclass:)[\w-]+/g)].map(
		(m) => [m.index, m.index + m[0].length],
	);
}
