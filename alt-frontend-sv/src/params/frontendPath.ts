/**
 * Non-frontend path prefixes routed away from alt-frontend-sv by the edge
 * proxy (plecto/manifest.toml). Excluding them from the root catch-all route
 * lets SvelteKit's client router fall back to native full-page navigation
 * instead of fetching a non-existent __data.json endpoint from another service.
 *
 * - "ory": Ory Kratos self-service authentication flows (upstream = "kratos")
 * - "api/v1/sse": legacy browser-direct SSE endpoint (upstream = "alt-backend")
 * - "v1/images/proxy": signed OGP image proxy (upstream = "alt-backend")
 */
export const EDGE_NON_FRONTEND_PREFIXES = [
	"ory",
	"api/v1/sse",
	"v1/images/proxy",
] as const;

export function isFrontendPath(param: string): boolean {
	return !EDGE_NON_FRONTEND_PREFIXES.some(
		(prefix) => param === prefix || param.startsWith(`${prefix}/`),
	);
}

export function matchFrontendPath(param: string): string | undefined {
	return isFrontendPath(param) ? param : undefined;
}
