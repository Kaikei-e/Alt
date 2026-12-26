import fs from "node:fs";
import http from "node:http";
import type { AddressInfo } from "node:net";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { assertFirstRequestsSucceed, pagePaths } from "./first-requests";

describe("pagePaths", () => {
	let routesDir: string | undefined;

	afterEach(() => {
		if (routesDir) fs.rmSync(routesDir, { recursive: true, force: true });
		routesDir = undefined;
	});

	it("lists every page once, without groups and with parameters filled in", () => {
		routesDir = fs.mkdtempSync(path.join(os.tmpdir(), "routes-"));
		for (const file of [
			"+page.svelte",
			"(app)/+layout.svelte",
			"(app)/today/+page.svelte",
			"(app)/today/+page.server.ts",
			"(app)/articles/[id]/+page.svelte",
			"(app)/print/+page@.svelte",
			"(app)/range/[from]-[to]/+page@(app).svelte",
			"[...path=frontendPath]/+page.svelte",
			"[[lang]]/about/+page.svelte",
			"health/+server.ts",
		]) {
			const target = path.join(routesDir, file);
			fs.mkdirSync(path.dirname(target), { recursive: true });
			fs.writeFileSync(target, "");
		}

		expect(pagePaths(routesDir)).toEqual([
			"/",
			"/articles/e2e",
			"/e2e",
			"/e2e/about",
			"/print",
			"/range/e2e-e2e",
			"/today",
		]);
	});

	it("covers the page that is rendered on the server", () => {
		const routes = path.resolve(import.meta.dirname, "../../../src/routes");

		expect(pagePaths(routes)).toContain("/feeds/swipe/visual-preview");
	});
});

describe("assertFirstRequestsSucceed", () => {
	let server: http.Server | undefined;

	afterEach(() => {
		server?.close();
		server = undefined;
	});

	async function serve(
		status: (request: http.IncomingMessage) => number,
	): Promise<string> {
		const listening = http.createServer((request, response) => {
			response.writeHead(status(request), { location: "/login" });
			response.end();
		});
		server = listening;
		await new Promise<void>((resolve) =>
			listening.listen(0, "127.0.0.1", resolve),
		);
		return `http://127.0.0.1:${(listening.address() as AddressInfo).port}`;
	}

	it("names every page whose first request fails", async () => {
		const origin = await serve((request) =>
			request.url === "/swipe" || request.url === "/recap" ? 500 : 200,
		);

		await expect(
			assertFirstRequestsSucceed(origin, ["/", "/swipe", "/recap"], {}),
		).rejects.toThrow(/500 \/swipe\n500 \/recap/);
	});

	it("requests each page once with the given headers and accepts redirects and 404", async () => {
		const seen: string[] = [];
		const origin = await serve((request) => {
			seen.push(`${request.url} ${request.headers.cookie}`);
			return request.url === "/old" ? 303 : 404;
		});

		await assertFirstRequestsSucceed(origin, ["/old", "/none"], {
			cookie: "session=1",
		});

		expect(seen).toEqual(["/old session=1", "/none session=1"]);
	});
});
