import fs from "node:fs";
import path from "node:path";

const PARAMETER_VALUE = "e2e";
const REQUEST_TIMEOUT_MS = 30_000;

/** URL path of every page under a SvelteKit routes directory. */
export function pagePaths(routesDir: string): string[] {
	return fs
		.readdirSync(routesDir, { recursive: true, encoding: "utf8" })
		.filter((file) => /^\+page(@.*)?\.svelte$/.test(path.basename(file)))
		.map((file) => {
			const segments = path
				.dirname(file)
				.split(path.sep)
				.filter((segment) => segment !== "." && !/^\(.*\)$/.test(segment))
				.map((segment) => segment.replace(/\[+[^\]]*\]+/g, PARAMETER_VALUE));
			return `/${segments.join("/")}`;
		})
		.sort();
}

/** A module that fails to load breaks only the first request that reaches it, so a retried test hides it. */
export async function assertFirstRequestsSucceed(
	origin: string,
	paths: readonly string[],
	headers: Record<string, string>,
): Promise<void> {
	const failures: string[] = [];
	for (const pagePath of paths) {
		const response = await fetch(new URL(pagePath, origin), {
			headers,
			redirect: "manual",
			signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
		});
		await response.arrayBuffer();
		if (response.status >= 500) {
			failures.push(`${response.status} ${pagePath}`);
		}
	}
	if (failures.length > 0) {
		throw new Error(
			`The first request to these pages failed on a freshly started server:\n${failures.join("\n")}`,
		);
	}
}
