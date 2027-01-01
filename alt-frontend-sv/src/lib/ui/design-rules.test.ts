import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { findUndeclared, findViolations } from "./design-rules";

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

const read = (file: string) => readFileSync(path.join(SRC, file), "utf8");

const declared = new Set(
	[...read("app.css").matchAll(/(--[\w-]+)\s*:/g)].map((m) => m[1] ?? ""),
);

function violations(file: string) {
	return findViolations(read(file));
}

describe("findViolations", () => {
	const rules = (source: string) => findViolations(source).map((v) => v.rule);

	it.each([
		["a hex color", "<style>.a { color: var(--alt-slate, #999); }</style>"],
		["a hex color in a class", '<p class="text-[#dc2626]">x</p>'],
		["a Tailwind palette color", '<p class="text-gray-900">x</p>'],
		["a hex color in a directive", '<p style:color="#333">x</p>'],
		[
			"a mixed color",
			"<style>.a { color: color-mix(in srgb, currentColor, transparent); }</style>",
		],
		["a named color", "<style>.a { background: white; }</style>"],
		["text under 12px", "<style>.a { font-size: 0.65rem; }</style>"],
		["text between two sizes", "<style>.a { font-size: 14px; }</style>"],
		["an arbitrary small class", '<p class="text-[10px]">x</p>'],
		["a size of the framework's own scale", '<p class="text-sm">x</p>'],
		["a small size in a directive", '<p style:font-size="11px">x</p>'],
		[
			"a small size in the shorthand",
			"<style>.a { font: 400 11px/1.4 var(--font-body); }</style>",
		],
		["a relative size", "<style>.a { font-size: 70%; }</style>"],
		["a typed arbitrary class", '<p class="text-[length:11px]">x</p>'],
		["slanted text", "<style>.a { font-style: italic; }</style>"],
		["a slanted class", '<p class="italic">x</p>'],
		["a round corner", "<style>.a { border-radius: 4px; }</style>"],
		["a round class", '<p class="p-2 rounded-lg">x</p>'],
		[
			"a round class in single quotes",
			"<p class={on ? 'p-2 rounded-lg' : ''}>x</p>",
		],
		["a pill", '<p class="rounded-full">x</p>'],
		[
			"a left band in rem",
			"<style>.a { border-left: solid 0.2rem var(--alt-error); }</style>",
		],
		[
			"a left band among widths",
			"<style>.a { border-width: 0 0 0 3px; }</style>",
		],
		[
			"a left band",
			"<style>.a { border-left: 3px solid var(--alt-error); }</style>",
		],
		["a left band class", '<p class="border-l-4">x</p>'],
		["capitals", "<style>.a { text-transform: uppercase; }</style>"],
		["a capitals class", '<p class="uppercase">x</p>'],
		["wide letters", "<style>.a { letter-spacing: 0.08em; }</style>"],
		["a shadow", "<style>.a { box-shadow: 0 1px 2px black; }</style>"],
		["a gradient class", '<p class="bg-gradient-to-br">x</p>'],
		[
			"a drop shadow",
			"<style>.a { filter: drop-shadow(0 1px 1px var(--alt-slate)); }</style>",
		],
		[
			"a spinner of its own",
			"<style>.a { animation: spin 1s linear infinite; }</style>",
		],
		[
			"a third layout",
			"<style>@media (width >= 40rem) { .a { margin: 0; } }</style>",
		],
		["a third layout class", '<p class="sm:p-4">x</p>'],
		["a spinner", '<i class="animate-spin"></i>'],
		["no focus ring", "<style>.a:focus { outline: none; }</style>"],
		["a retired token", "<style>.a { color: var(--text-muted); }</style>"],
		["a token nobody declares", "<style>.a { color: var(--alt-ink); }</style>"],
		["the old failure wording", "<p>Failed to load articles</p>"],
		["the spoken failure wording", "<p>Couldn't mark it as read.</p>"],
		["a date format of its own", "<p>{d.toLocaleDateString()}</p>"],
		["a date and time of its own", "<p>{d.toLocaleString()}</p>"],
		[
			"a hex color before an expression",
			'<p class="text-[#dc2626]" title={t}>x</p>',
		],
		["a hex color passed down", '<Icon color="#1a1a1a" size={20} />'],
		["a hex color in the script", '<script>draw("#1a1a1a", { on });</script>'],
		[
			"a class after a comparison",
			'<p class={n > 0 ? "rounded-lg" : ""}>x</p>',
		],
		[
			"a class joined after a comparison",
			'<p class={cn("p-2", n > 0 && "uppercase")}>x</p>',
		],
		[
			"a class in a child selector",
			'<p class="[&[data-state=open]>svg]:p-2 rounded-lg">x</p>',
		],
		[
			"a class kept in the script",
			'<script>const look = "p-2 rounded-lg";</script>',
		],
		["capitals in a directive", '<p style:text-transform="uppercase">x</p>'],
		["a drop shadow class", '<p class="drop-shadow-md">x</p>'],
	])("finds %s", (_, source) => {
		expect(rules(source)).toHaveLength(1);
	});

	it.each([
		[
			"tokens",
			"<style>.a { color: var(--alt-slate); font-size: 0.8125rem; }</style>",
		],
		[
			"the two round things",
			"<style>.a { border-radius: var(--radius-dot); }</style>",
		],
		[
			"the two widths",
			'<style>@media (width >= 64rem) { .a { margin: 0; } }</style><p class="md:p-4 lg:p-5">x</p>',
		],
		[
			"a thin rule",
			"<style>.a { border-left: 1px solid var(--surface-border); }</style>",
		],
		[
			"a block that starts with #",
			"{#each faces as face}{/each}{#if add}{/if}",
		],
		["an anchor", '<a href="#main">Skip</a><a href="#add">Add</a>'],
		[
			"an id that reads like a color",
			"<style>#face { margin: 0; }</style><p>Ticket #1234</p>",
		],
		["a character reference", "<p>&#8220;x&#8221;</p>"],
		[
			"a comment",
			"<!-- was #999999 and rounded --><style>/* 0 1px #fff */</style>",
		],
		[
			"prose",
			"<p>The rounded total has no shadow. It isn't italic, it's fine.</p>",
		],
		[
			"a name that reads like a class",
			'<button aria-label="Hide shadow">x</button>',
		],
		[
			"a replaced focus ring",
			"<style>.a { outline: none; } .a:focus-visible { outline: var(--rule-focus) solid var(--alt-pencil); }</style>",
		],
		["a log line", '<script>console.error("Failed to load", e);</script>'],
		[
			"a long log line",
			'<script>console.error(\n\t"Failed to load",\n\te,\n);</script>',
		],
		[
			"a link kept in the script",
			'<script>const link = { href: "#add" };</script>',
		],
		["a name of a type", '<script lang="ts">type Shape = "rounded";</script>'],
		["the dot", '<i class="p-2 rounded-dot"></i>'],
		["no drop shadow", '<p class="drop-shadow-none">x</p>'],
		[
			"a height",
			"<style>@media (width >= 64rem) and (height < 500px) { .a { margin: 0; } }</style>",
		],
		["prose about style", "<p>Write color: red and a drop-shadow.</p>"],
		[
			"a log line with a semicolon",
			'<script>console.error("x; Failed to load");</script>',
		],
	])("accepts %s", (_, source) => {
		expect(findViolations(source)).toEqual([]);
	});
});

describe("findUndeclared", () => {
	const tokens = new Set(["--alt-slate"]);

	it("finds a token nobody declares", () => {
		expect(
			findUndeclared("<style>.a { color: var(--alt-slat); }</style>", tokens),
		).toMatchObject([{ found: "--alt-slat" }]);
	});

	it.each([
		["a declared token", "<style>.a { color: var(--alt-slate); }</style>"],
		["one of its own", "<style>.a { --n: 1; order: var(--n); }</style>"],
		[
			"one set on the element",
			"<p style:--n={i}></p><style>p { order: var(--n); }</style>",
		],
		[
			"one with a value to fall back on",
			"<style>.a { order: var(--bits-n, 1); }</style>",
		],
		[
			"one set by script",
			'<script>el.style.setProperty("--n", "1");</script><style>p { order: var(--n); }</style>',
		],
		[
			"one of the framework or of bits-ui",
			'<p class="min-w-(--bits-select-anchor-width)"></p><style>p { gap: var(--spacing); }</style>',
		],
	])("accepts %s", (_, source) => {
		expect(findUndeclared(source, tokens)).toEqual([]);
	});
});

describe("screens", () => {
	it.each([...files, "lib/ui/ui.css"])(
		"%s names only declared tokens",
		(file) => {
			const source = read(file);
			expect(
				findUndeclared(
					file.endsWith(".css") ? `<style>${source}</style>` : source,
					declared,
				),
			).toEqual([]);
		},
	);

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
