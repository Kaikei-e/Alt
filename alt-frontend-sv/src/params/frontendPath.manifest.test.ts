import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { EDGE_NON_FRONTEND_PREFIXES, isFrontendPath } from "./frontendPath";

interface PlectoRoute {
	line: number;
	upstream: string;
	pathPrefix: string;
}

function stripTomlComment(rawLine: string): string {
	let inQuotes = false;
	let escaped = false;
	for (let i = 0; i < rawLine.length; i++) {
		const ch = rawLine[i];
		if (escaped) {
			escaped = false;
			continue;
		}
		if (ch === "\\" && inQuotes) {
			escaped = true;
			continue;
		}
		if (ch === '"') {
			inQuotes = !inQuotes;
			continue;
		}
		if (ch === "#" && !inQuotes) {
			return rawLine.slice(0, i);
		}
	}
	return rawLine;
}

function parsePlectoRoutes(tomlContent: string): PlectoRoute[] {
	const lines = tomlContent.split(/\r?\n/);
	const routes: Array<{
		line: number;
		upstream?: string;
		pathPrefix?: string;
	}> = [];
	let currentRoute: {
		line: number;
		upstream?: string;
		pathPrefix?: string;
	} | null = null;
	let currentSubtable: string | null = null;

	for (let idx = 0; idx < lines.length; idx++) {
		const lineNum = idx + 1;
		const line = stripTomlComment(lines[idx] ?? "").trim();
		if (!line) continue;

		if (line === "[[route]]") {
			currentRoute = { line: lineNum };
			routes.push(currentRoute);
			currentSubtable = "route";
			continue;
		}

		if (line.startsWith("[[")) {
			currentRoute = null;
			currentSubtable = null;
			continue;
		}

		const tableMatch = /^\[([^\]]+)\]$/.exec(line);
		if (tableMatch) {
			const tableName = tableMatch[1]?.trim() ?? "";
			if (currentRoute && tableName.startsWith("route.")) {
				currentSubtable = tableName;
			} else {
				currentRoute = null;
				currentSubtable = null;
			}
			continue;
		}

		if (!currentRoute) continue;

		if (currentSubtable === "route") {
			const upstreamMatch = /^upstream\s*=\s*"([^"]+)"$/.exec(line);
			if (upstreamMatch?.[1]) {
				currentRoute.upstream = upstreamMatch[1];
			}
		} else if (currentSubtable === "route.match") {
			const prefixMatch = /^path_prefix\s*=\s*"([^"]+)"$/.exec(line);
			if (prefixMatch?.[1]) {
				currentRoute.pathPrefix = prefixMatch[1];
			}
		}
	}

	if (routes.length === 0) {
		throw new Error("Expected at least one [[route]] table in manifest.toml");
	}

	return routes.map((route) => {
		if (!route.upstream) {
			throw new Error(
				`[[route]] at manifest.toml:${route.line} is missing an upstream field`,
			);
		}
		if (!route.pathPrefix) {
			throw new Error(
				`[[route]] at manifest.toml:${route.line} (upstream=${route.upstream}) is missing [route.match].path_prefix`,
			);
		}
		return {
			line: route.line,
			upstream: route.upstream,
			pathPrefix: route.pathPrefix,
		};
	});
}

function normalizeRoutePrefix(pathPrefix: string): string {
	return pathPrefix.replace(/^\/+|\/+$/g, "");
}

const manifestPath = resolve(process.cwd(), "../plecto/manifest.toml");

describe("frontendPath matcher <-> plecto/manifest.toml drift guard", () => {
	const routes = parsePlectoRoutes(readFileSync(manifestPath, "utf8"));
	const nonFrontendRoutes = routes.filter(
		(route) => route.upstream !== "alt-frontend-sv",
	);

	it("rejects every non-frontend route prefix declared in plecto/manifest.toml", () => {
		expect(nonFrontendRoutes.length).toBeGreaterThan(0);

		for (const route of nonFrontendRoutes) {
			const normalized = normalizeRoutePrefix(route.pathPrefix);
			expect(
				normalized.length,
				`route at plecto/manifest.toml:${route.line} (${route.upstream}) has empty normalized prefix`,
			).toBeGreaterThan(0);

			expect(
				isFrontendPath(normalized),
				`non-frontend route "${route.pathPrefix}" (upstream="${route.upstream}", plecto/manifest.toml:${route.line}) must be rejected by isFrontendPath`,
			).toBe(false);

			expect(
				isFrontendPath(`${normalized}/nested`),
				`nested path under non-frontend route "${route.pathPrefix}" (upstream="${route.upstream}", plecto/manifest.toml:${route.line}) must be rejected by isFrontendPath`,
			).toBe(false);
		}
	});

	it("ensures every EDGE_NON_FRONTEND_PREFIXES entry matches at least one non-frontend route in plecto/manifest.toml", () => {
		const normalizedNonFrontend = nonFrontendRoutes.map((route) =>
			normalizeRoutePrefix(route.pathPrefix),
		);

		for (const prefix of EDGE_NON_FRONTEND_PREFIXES) {
			const covered = normalizedNonFrontend.some(
				(routePrefix) =>
					routePrefix === prefix || routePrefix.startsWith(`${prefix}/`),
			);
			expect(
				covered,
				`EDGE_NON_FRONTEND_PREFIXES entry "${prefix}" does not match any non-frontend route in plecto/manifest.toml`,
			).toBe(true);
		}
	});
});
