import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { findViolations } from "./design-rules";

const SRC = path.resolve(import.meta.dirname, "../..");
const PENDING_DIR = path.resolve(import.meta.dirname, "design-rules.pending");

const files = (readdirSync(SRC, { recursive: true }) as string[])
	.map((file) => file.split(path.sep).join("/"))
	.filter((file) => file.endsWith(".svelte") && !file.startsWith("lib/gen/"));

const pending = readdirSync(PENDING_DIR)
	.filter((file) => file.endsWith(".txt"))
	.flatMap((file) =>
		readFileSync(path.join(PENDING_DIR, file), "utf8").split("\n"),
	)
	.filter((line) => line && !line.startsWith("#"));

function violations(file: string) {
	return findViolations(readFileSync(path.join(SRC, file), "utf8"));
}

describe("findViolations", () => {
	const rules = (source: string) => findViolations(source).map((v) => v.rule);

	it.each([
		["a hex color", "<style>.a { color: var(--alt-slate, #999); }</style>"],
		["a hex color in a class", '<p class="text-[#dc2626]">x</p>'],
		["a Tailwind palette color", '<p class="text-gray-900">x</p>'],
		["text under 12px", "<style>.a { font-size: 0.65rem; }</style>"],
		["text between two sizes", "<style>.a { font-size: 14px; }</style>"],
		["an arbitrary small class", '<p class="text-[10px]">x</p>'],
		["a size of the framework's own scale", '<p class="text-sm">x</p>'],
		["a round corner", "<style>.a { border-radius: 4px; }</style>"],
		["a round class", '<p class="p-2 rounded-lg">x</p>'],
		["a left band", "<style>.a { border-left: 3px solid red; }</style>"],
		["a left band class", '<p class="border-l-4">x</p>'],
		["capitals", "<style>.a { text-transform: uppercase; }</style>"],
		["a capitals class", '<p class="uppercase">x</p>'],
		["wide letters", "<style>.a { letter-spacing: 0.08em; }</style>"],
		["a shadow", "<style>.a { box-shadow: 0 1px 2px black; }</style>"],
		["a spinner", '<i class="animate-spin"></i>'],
		["no focus ring", "<style>.a:focus { outline: none; }</style>"],
		["a retired token", "<style>.a { color: var(--text-muted); }</style>"],
		["a token nobody declares", "<style>.a { color: var(--alt-ink); }</style>"],
		["the old failure wording", "<p>Failed to load articles</p>"],
		["a date format of its own", "<p>{d.toLocaleDateString()}</p>"],
	])("finds %s", (_, source) => {
		expect(rules(source)).toHaveLength(1);
	});

	it.each([
		[
			"tokens",
			"<style>.a { color: var(--alt-slate); font-size: 0.8125rem; }</style>",
		],
		["the two round things", "<style>.a { border-radius: 50%; }</style>"],
		[
			"a thin rule",
			"<style>.a { border-left: 1px solid var(--surface-border); }</style>",
		],
		[
			"a block that starts with #",
			"{#each faces as face}{/each}{#if add}{/if}",
		],
		["an anchor", '<a href="#main">Skip</a>'],
		["a character reference", "<p>&#8220;x&#8221;</p>"],
		[
			"a comment",
			"<!-- was #999999 and rounded --><style>/* 0 1px #fff */</style>",
		],
		["prose", "<p>The rounded total has no shadow.</p>"],
		[
			"a replaced focus ring",
			"<style>.a { outline: none; } .a:focus-visible { outline: var(--rule-focus) solid var(--alt-pencil); }</style>",
		],
		["a log line", '<script>console.error("Failed to load", e);</script>'],
	])("accepts %s", (_, source) => {
		expect(findViolations(source)).toEqual([]);
	});
});

describe("screens", () => {
	it.each(files.filter((file) => !pending.includes(file)))(
		"%s follows the design system",
		(file) => {
			expect(violations(file)).toEqual([]);
		},
	);

	it("lists a file as pending only while it breaks a rule", () => {
		const done = pending.filter(
			(file) => !files.includes(file) || violations(file).length === 0,
		);
		expect(done, "remove these lines from design-rules.pending/").toEqual([]);
	});
});
