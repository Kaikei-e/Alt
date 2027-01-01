import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

const css = readFileSync(new URL("./app.css", import.meta.url), "utf8");

function value(name: string): string {
	const all = [
		...css.matchAll(new RegExp(`^\\s*${name}:\\s*([^;]+);`, "gm")),
	].map((m) => m[1]?.replace(/\s+/g, " ").trim() ?? "");
	expect(all, `${name} is declared once`).toHaveLength(1);
	return all[0] ?? "";
}

function resolve(name: string): string {
	const raw = value(name);
	const alias = raw.match(/^var\((--[\w-]+)\)$/)?.[1];
	return alias ? resolve(alias) : raw;
}

function luminance(hex: string): number {
	const [r = 0, g = 0, b = 0] = [1, 3, 5]
		.map((i) => Number.parseInt(hex.slice(i, i + 2), 16) / 255)
		.map((c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
	return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
	const [hi = 0, lo = 0] = [luminance(a), luminance(b)].sort((x, y) => y - x);
	return (hi + 0.05) / (lo + 0.05);
}

describe("app.css design tokens", () => {
	it.each([
		["--surface-bg", "#faf9f7"],
		["--surface-2", "#f0ede6"],
		["--surface-border", "#c8c8c8"],
		["--alt-charcoal", "#1a1a1a"],
		["--alt-slate", "#5c5c58"],
		["--alt-primary", "#2f4f4f"],
		["--alt-primary-strong", "#223b3b"],
		["--alt-pencil", "#1d4f91"],
		["--alt-error", "#8c1d1d"],
		["--alt-warning", "#8a5a00"],
		["--alt-success", "#2f6b3a"],
	])("declares %s as %s", (name, hex) => {
		expect(value(name)).toBe(hex);
	});

	it.each([
		["--space-1", "4px"],
		["--space-2", "8px"],
		["--space-3", "12px"],
		["--space-4", "16px"],
		["--space-5", "20px"],
		["--space-7", "28px"],
		["--space-10", "40px"],
		["--space-16", "64px"],
		["--target", "48px"],
		["--target-min", "44px"],
		["--target-wide", "40px"],
		["--measure", "36rem"],
		["--rule-row", "1px"],
		["--rule-head", "1px"],
		["--rule-control", "1.5px"],
		["--rule-pencil", "2px"],
		["--rule-focus", "3px"],
	])("declares %s as %s", (name, size) => {
		expect(value(name)).toBe(size);
	});

	it.each([
		["lead", 34, 1.28],
		["lead-wide", 60, 1.24],
		["title", 26, 1.38],
		["row", 18, 1.45],
		["passage", 17, 1.75],
		["screen", 22, 1.25],
		["section", 15, 1.5],
		["reading", 17, 1.85],
		["body", 16, 1.65],
		["ui", 15, 1.4],
		["meta", 13, 1.5],
		["micro", 12, 1.35],
		["figure", 28, 1.15],
		["note", 17, 1.6],
		["code", 13, 1.55],
	])("sets the %s type to %dpx on a %d line", (name, px, line) => {
		expect(Number.parseFloat(value(`--text-${name}`)) * 16).toBe(px);
		expect(Number(value(`--text-${name}--line-height`))).toBe(line);
	});

	it.each([
		"--alt-charcoal",
		"--alt-slate",
		"--alt-primary",
		"--alt-primary-strong",
		"--alt-pencil",
		"--alt-error",
		"--alt-warning",
		"--alt-success",
	])("keeps %s readable on both papers", (name) => {
		expect(
			contrast(resolve(name), value("--surface-bg")),
		).toBeGreaterThanOrEqual(4.5);
		expect(
			contrast(resolve(name), value("--surface-2")),
		).toBeGreaterThanOrEqual(4.5);
	});

	it("puts a Japanese face in each reading stack", () => {
		expect(value("--font-display")).toContain('"Shippori Mincho"');
		expect(value("--font-body")).toContain('"Hiragino Sans"');
	});

	it("breaks Japanese headings between phrases", () => {
		expect(css).toMatch(/\[lang="ja"\]\s*\{\s*word-break:\s*auto-phrase;/);
	});

	it("keeps one paper theme, without shadows, glass or moving grey boxes", () => {
		for (const gone of [
			"vaporwave",
			"liquid-beige",
			"data-style",
			".dark",
			"--badge-",
			"--chart-",
			"--alt-glass",
			"shimmer",
			"backdrop-filter",
			"linear-gradient",
		]) {
			expect(css, gone).not.toContain(gone);
		}
		expect(css).not.toMatch(/box-shadow:\s*(?!none)/);
	});
});
